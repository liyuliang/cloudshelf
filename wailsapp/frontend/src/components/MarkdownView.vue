<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  annotateHeadings, assignHeadingIds, countStats, insertText, joinBlocks,
  prefixLines, renderBlockCached, renderMarkdown, splitBlocks, wrapSelection,
  type EditResult, type Heading, type MdBlock,
} from '../lib/markdown'
import { BrowserOpenURL } from '../../wailsjs/runtime/runtime'
import { api, errText } from '../lib/api'
import { useBrowser, type BrowserTab } from '../stores/browser'

const props = defineProps<{ tab: BrowserTab }>()
const browser = useBrowser()

type Mode = 'live' | 'split' | 'source'
const mode = ref<Mode>('live')
const outlineOpen = ref(true)
const focusMode = ref(false)
const typewriterMode = ref(false)
const activeHeadingId = ref('')
const activeBlockId = ref<number | null>(null)
const editingBlockId = ref<number | null>(null)

const sourceRef = ref<HTMLTextAreaElement | null>(null)
const liveScrollRef = ref<HTMLElement | null>(null)
const previewRef = ref<HTMLElement | null>(null)
const blockRefs = new Map<number, HTMLTextAreaElement>()
const syncingScroll = ref(false)
let saveTimer: number | undefined
let scrollTrackTimer: number | undefined

function setBlockRef(id: number, el: unknown) {
  if (el) blockRefs.set(id, el as HTMLTextAreaElement)
  else blockRefs.delete(id)
}

const fileName = computed(() => {
  const p = props.tab.account.LocalPath || props.tab.account.Name
  return p.split(/[\\/]/).pop() || props.tab.account.Name
})

// 按块缓存：编辑某块时只替换该块文本，保持块 id 稳定，避免文本光标丢失。
const blockCache = ref<{ source: string; blocks: MdBlock[] }>({ source: '\u0000', blocks: [] })
const blocks = computed<MdBlock[]>(() => {
  const src = props.tab.mdContent
  if (blockCache.value.source !== src) {
    blockCache.value = { source: src, blocks: splitBlocks(src) }
  }
  return blockCache.value.blocks
})

const renderedBlocks = computed(() => {
  let idx = 0
  return blocks.value.map((b) => {
    const a = assignHeadingIds(renderBlockCached(b.text), idx)
    idx = a.nextIndex
    return { id: b.id, html: a.html, headings: a.headings }
  })
})

const fullDoc = computed(() => annotateHeadings(renderMarkdown(props.tab.mdContent), 0))
const outline = computed<Heading[]>(() =>
  mode.value === 'live'
    ? renderedBlocks.value.flatMap((b) => b.headings)
    : fullDoc.value.headings,
)
const stats = computed(() => countStats(props.tab.mdContent))
const savedTime = computed(() =>
  props.tab.mdLastSaved
    ? ' ' + new Date(props.tab.mdLastSaved).toLocaleTimeString('zh-CN', { hour12: false })
    : '',
)

function markDirty() {
  props.tab.mdDirty = true
  props.tab.mdError = ''
  scheduleSave()
}

function scheduleSave() {
  if (saveTimer !== undefined) window.clearTimeout(saveTimer)
  saveTimer = window.setTimeout(() => {
    saveTimer = undefined
    void browser.saveMarkdown(props.tab)
  }, 900)
}

function saveNow() {
  if (saveTimer !== undefined) {
    window.clearTimeout(saveTimer)
    saveTimer = undefined
  }
  void browser.saveMarkdown(props.tab)
}

watch(
  () => props.tab.mdContent,
  () => {
    if (props.tab.mdDirty) scheduleSave()
  },
)

function autoSize(el: HTMLTextAreaElement) {
  el.style.height = 'auto'
  el.style.height = Math.max(24, el.scrollHeight) + 'px'
}

/** 编辑态按块类型匹配渲染后的字号字重，避免点击标题/代码块时版面跳动。 */
function blockEditClass(id: number): string {
  const text = blocks.value.find((b) => b.id === id)?.text || ''
  if (/^#\s/.test(text)) return 'md-input-h1'
  if (/^##\s/.test(text)) return 'md-input-h2'
  if (/^###\s/.test(text)) return 'md-input-h3'
  if (/^>\s/.test(text)) return 'md-input-quote'
  if (/^\s*```/.test(text)) return 'md-input-code'
  return ''
}

function centerCaret(el: HTMLTextAreaElement) {
  const container = liveScrollRef.value
  if (!container) return
  const lines = el.value.slice(0, el.selectionStart).split('\n').length
  const lineHeight = parseFloat(getComputedStyle(el).lineHeight) || 24
  const target = el.offsetTop + lines * lineHeight - container.clientHeight * 0.45
  container.scrollTop = Math.max(0, target)
}

function updateBlockText(id: number, text: string) {
  const bs = blockCache.value
  const b = bs.blocks.find((x) => x.id === id)
  if (!b || b.text === text) return
  b.text = text
  const next = joinBlocks(bs.blocks)
  // 同步 source，避免 computed 重新 split 导致块 id 变化
  blockCache.value = { source: next, blocks: bs.blocks }
  props.tab.mdContent = next
  markDirty()
}

function onBlockInput(id: number, e: Event) {
  const el = e.target as HTMLTextAreaElement
  updateBlockText(id, el.value)
  autoSize(el)
  if (typewriterMode.value) centerCaret(el)
}

function beginEdit(id: number, caretRatio = 1) {
  activeBlockId.value = id
  editingBlockId.value = id
  nextTick(() => {
    const el = blockRefs.get(id)
    if (!el) return
    autoSize(el)
    el.focus()
    const pos = Math.round(el.value.length * Math.min(1, Math.max(0, caretRatio)))
    el.setSelectionRange(pos, pos)
    if (typewriterMode.value) centerCaret(el)
  })
}

function commitBlock(id: number) {
  if (editingBlockId.value === id) editingBlockId.value = null
}

function onBlockClick(id: number, e: MouseEvent) {
  if (editingBlockId.value === id) return
  if ((e.target as HTMLElement | null)?.closest('a, input')) return
  const container = e.currentTarget as HTMLElement | null
  const rect = container?.getBoundingClientRect()
  const ratio = rect && rect.height > 0 ? (e.clientY - rect.top) / rect.height : 1
  beginEdit(id, ratio)
}

function focusAdjacentBlock(delta: number, atEnd: boolean) {
  const list = blocks.value
  const curIdx = list.findIndex((b) => b.id === editingBlockId.value)
  if (curIdx < 0) return
  const targetIdx = curIdx + delta
  if (targetIdx < 0 || targetIdx >= list.length) return
  commitBlock(list[curIdx].id)
  beginEdit(list[targetIdx].id, atEnd ? 1 : 0)
}

function findEditor(): HTMLTextAreaElement | null {
  if (mode.value === 'live') {
    if (editingBlockId.value === null && blocks.value.length) {
      const last = blocks.value[blocks.value.length - 1].id
      beginEdit(last, 1)
      return null
    }
    return editingBlockId.value === null ? null : blockRefs.get(editingBlockId.value) ?? null
  }
  return sourceRef.value
}

function applyToActive(
  fn: (src: string, start: number, end: number) => EditResult,
  retried = false,
) {
  const editor = findEditor()
  if (!editor) {
    if (!retried && mode.value === 'live') nextTick(() => applyToActive(fn, true))
    return
  }
  const inBlock = mode.value === 'live' && editingBlockId.value !== null
  const blockId = editingBlockId.value
  const src = editor.value
  const res = fn(src, editor.selectionStart, editor.selectionEnd)
  const target = inBlock && blockId !== null ? blockId : null

  if (target !== null) {
    updateBlockText(target, res.value)
  } else {
    props.tab.mdContent = res.value
    markDirty()
  }
  const el = target !== null ? blockRefs.get(target) : sourceRef.value
  nextTick(() => {
    if (!el) return
    autoSize(el)
    el.focus()
    el.setSelectionRange(res.start, res.end)
    if (typewriterMode.value && liveScrollRef.value) centerCaret(el)
  })
}

type FormatKind =
  | 'bold' | 'italic' | 'strike' | 'code' | 'link' | 'image'
  | 'h1' | 'h2' | 'h3' | 'quote' | 'ul' | 'ol' | 'task'
  | 'codeblock' | 'table' | 'hr'

function format(kind: FormatKind) {
  switch (kind) {
    case 'bold': return applyToActive((s, a, b) => wrapSelection(s, a, b, '**', '**', '粗体文字'))
    case 'italic': return applyToActive((s, a, b) => wrapSelection(s, a, b, '*', '*', '斜体文字'))
    case 'strike': return applyToActive((s, a, b) => wrapSelection(s, a, b, '~~', '~~', '删除线'))
    case 'code': return applyToActive((s, a, b) => wrapSelection(s, a, b, '`', '`', '代码'))
    case 'link': return applyToActive((s, a, b) => wrapSelection(s, a, b, '[', '](https://)', '链接文字'))
    case 'image': return applyToActive((s, a, b) => wrapSelection(s, a, b, '![', '](https://)', '图片描述'))
    case 'h1': return applyToActive((s, a, b) => prefixLines(s, a, b, '# '))
    case 'h2': return applyToActive((s, a, b) => prefixLines(s, a, b, '## '))
    case 'h3': return applyToActive((s, a, b) => prefixLines(s, a, b, '### '))
    case 'quote': return applyToActive((s, a, b) => prefixLines(s, a, b, '> '))
    case 'ul': return applyToActive((s, a, b) => prefixLines(s, a, b, '- '))
    case 'ol': return applyToActive((s, a, b) => prefixLines(s, a, b, '1. '))
    case 'task': return applyToActive((s, a, b) => prefixLines(s, a, b, '- [ ] '))
    case 'codeblock':
      return applyToActive((s, a, b) => insertText(s, a, b, '\n```\n\n```\n', 5))
    case 'table':
      return applyToActive((s, a, b) =>
        insertText(s, a, b, '\n| 列 1 | 列 2 |\n| --- | --- |\n| 内容 | 内容 |\n'))
    case 'hr': return applyToActive((s, a, b) => insertText(s, a, b, '\n---\n'))
  }
}

function onEditorKeydown(e: KeyboardEvent) {
  const mod = e.ctrlKey || e.metaKey
  if (!mod) return
  const key = e.key.toLowerCase()
  if (key === 'b') {
    e.preventDefault()
    format('bold')
  } else if (key === 'i') {
    e.preventDefault()
    format('italic')
  } else if (key === 'k') {
    e.preventDefault()
    format('link')
  }
}

function onBlockKeydown(id: number, e: KeyboardEvent) {
  if (e.key === 'Escape' || (e.key === 'Enter' && (e.ctrlKey || e.metaKey))) {
    e.preventDefault()
    commitBlock(id)
    return
  }
  if (e.key === 'Tab') {
    e.preventDefault()
    applyToActive((s, a, b) => insertText(s, a, b, '  '))
    return
  }
  const el = e.target as HTMLTextAreaElement
  if (e.key === 'ArrowUp' && el.selectionStart === 0 && el.selectionEnd === 0) {
    e.preventDefault()
    focusAdjacentBlock(-1, true)
  } else if (e.key === 'ArrowDown' && el.selectionStart === el.value.length && el.selectionEnd === el.value.length) {
    e.preventDefault()
    focusAdjacentBlock(1, false)
  }
  if ((e.ctrlKey || e.metaKey) && ['b', 'i', 'k', 's'].includes(e.key.toLowerCase())) {
    onEditorKeydown(e)
  }
}

function onRootKeydown(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
    e.preventDefault()
    saveNow()
  } else if (e.altKey && e.key.toLowerCase() === 'o') {
    e.preventDefault()
    outlineOpen.value = !outlineOpen.value
  } else if (e.altKey && e.key.toLowerCase() === 'z') {
    e.preventDefault()
    focusMode.value = !focusMode.value
  }
}

function onSourceInput() {
  markDirty()
  if (typewriterMode.value && sourceRef.value) centerCaret(sourceRef.value)
}

function onSourceScroll() {
  if (mode.value !== 'split' || syncingScroll.value) return
  const src = sourceRef.value
  const prev = previewRef.value
  if (!src || !prev) return
  const sMax = src.scrollHeight - src.clientHeight
  const pMax = prev.scrollHeight - prev.clientHeight
  if (sMax <= 0 || pMax <= 0) return
  syncingScroll.value = true
  prev.scrollTop = (src.scrollTop / sMax) * pMax
  requestAnimationFrame(() => { syncingScroll.value = false })
}

function onPreviewScroll() {
  if (mode.value !== 'split' || syncingScroll.value) return
  const src = sourceRef.value
  const prev = previewRef.value
  if (!src || !prev) return
  const sMax = src.scrollHeight - src.clientHeight
  const pMax = prev.scrollHeight - prev.clientHeight
  if (sMax <= 0 || pMax <= 0) return
  syncingScroll.value = true
  src.scrollTop = (prev.scrollTop / pMax) * sMax
  requestAnimationFrame(() => { syncingScroll.value = false })
}

function trackActiveHeading() {
  const container = mode.value === 'live' ? liveScrollRef.value : previewRef.value
  if (!container || !outline.value.length) return
  const top = container.scrollTop + 80
  let current = outline.value[0].id
  for (const h of outline.value) {
    const el = container.querySelector('#' + CSS.escape(h.id))
    if (el && (el as HTMLElement).offsetTop <= top) current = h.id
    else break
  }
  activeHeadingId.value = current
}

function onScrollTrack() {
  if (scrollTrackTimer !== undefined) window.clearTimeout(scrollTrackTimer)
  scrollTrackTimer = window.setTimeout(trackActiveHeading, 80)
}

function gotoHeading(h: Heading) {
  const scroll = async () => {
    await nextTick()
    const el = document.getElementById(h.id)
    if (el) {
      el.scrollIntoView({ behavior: 'smooth', block: 'start' })
      activeHeadingId.value = h.id
    }
  }
  if (mode.value === 'source') {
    mode.value = 'split'
    void scroll()
  } else {
    void scroll()
  }
}

function onHtmlClick(e: MouseEvent) {
  const target = e.target as HTMLElement | null
  const anchor = target?.closest('a') as HTMLAnchorElement | null
  if (!anchor) return
  const href = anchor.getAttribute('href') || ''
  if (href.startsWith('#')) {
    e.preventDefault()
    const el = document.getElementById(href.slice(1))
    el?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  } else if (/^(https?:|mailto:)/i.test(href)) {
    e.preventDefault()
    BrowserOpenURL(href)
  }
}

function reveal() {
  void api.revealInExplorer(props.tab.account.LocalPath).catch((e) => {
    props.tab.mdError = errText(e)
  })
}

watch(mode, () => {
  nextTick(() => {
    if (mode.value === 'live') {
      for (const [id, el] of blockRefs) if (editingBlockId.value === id) autoSize(el)
    }
    trackActiveHeading()
  })
})

onBeforeUnmount(() => {
  if (saveTimer !== undefined) window.clearTimeout(saveTimer)
  if (scrollTrackTimer !== undefined) window.clearTimeout(scrollTrackTimer)
  if (props.tab.mdDirty) void browser.saveMarkdown(props.tab)
})
</script>

<template>
  <div class="md-view" :class="{ 'focus-on': focusMode }" @keydown="onRootKeydown">
    <div class="md-top">
      <div class="md-file">
        <span class="md-name">{{ fileName }}</span>
        <span class="md-path faint" :title="tab.account.LocalPath">{{ tab.account.LocalPath }}</span>
      </div>
      <div class="md-top-actions">
        <div class="md-mode-switch">
          <button class="md-mode-btn" :class="{ active: mode === 'live' }" title="点击文档即可就地编辑，所见即所得" @click="mode = 'live'">所见即所得</button>
          <button class="md-mode-btn" :class="{ active: mode === 'split' }" title="左侧编辑、右侧实时渲染" @click="mode = 'split'">分屏</button>
          <button class="md-mode-btn" :class="{ active: mode === 'source' }" title="仅显示 Markdown 源码" @click="mode = 'source'">源码</button>
        </div>
        <button class="btn btn-sm" :class="{ 'md-on': outlineOpen }" title="大纲 (Alt+O)" @click="outlineOpen = !outlineOpen">大纲</button>
        <button class="btn btn-sm" :class="{ 'md-on': focusMode }" title="专注模式 (Alt+Z)：淡化其他段落" @click="focusMode = !focusMode">专注</button>
        <button class="btn btn-sm" :class="{ 'md-on': typewriterMode }" title="打字机模式：光标行保持居中" @click="typewriterMode = !typewriterMode">打字机</button>
        <button class="btn btn-sm" :disabled="!tab.mdDirty || tab.mdSaving" title="保存 (Ctrl+S)" @click="saveNow">保存</button>
        <button class="btn btn-sm" title="重新从磁盘加载" @click="browser.loadMarkdown(tab, true)">重载</button>
        <button class="btn btn-sm" title="在文件管理器中显示" @click="reveal">定位</button>
      </div>
    </div>

    <div class="md-toolbar">
      <button class="md-fmt" title="一级标题" @mousedown.prevent="format('h1')">H1</button>
      <button class="md-fmt" title="二级标题" @mousedown.prevent="format('h2')">H2</button>
      <button class="md-fmt" title="三级标题" @mousedown.prevent="format('h3')">H3</button>
      <span class="md-sep"></span>
      <button class="md-fmt" title="粗体 (Ctrl+B)" @mousedown.prevent="format('bold')"><b>B</b></button>
      <button class="md-fmt" title="斜体 (Ctrl+I)" @mousedown.prevent="format('italic')"><i>I</i></button>
      <button class="md-fmt" title="删除线" @mousedown.prevent="format('strike')"><s>S</s></button>
      <button class="md-fmt" title="行内代码" @mousedown.prevent="format('code')">&lt;/&gt;</button>
      <span class="md-sep"></span>
      <button class="md-fmt" title="引用" @mousedown.prevent="format('quote')">引用</button>
      <button class="md-fmt" title="无序列表" @mousedown.prevent="format('ul')">列表</button>
      <button class="md-fmt" title="有序列表" @mousedown.prevent="format('ol')">编号</button>
      <button class="md-fmt" title="任务列表" @mousedown.prevent="format('task')">任务</button>
      <span class="md-sep"></span>
      <button class="md-fmt" title="链接 (Ctrl+K)" @mousedown.prevent="format('link')">链接</button>
      <button class="md-fmt" title="图片" @mousedown.prevent="format('image')">图片</button>
      <button class="md-fmt" title="代码块" @mousedown.prevent="format('codeblock')">代码块</button>
      <button class="md-fmt" title="表格" @mousedown.prevent="format('table')">表格</button>
      <button class="md-fmt" title="分割线" @mousedown.prevent="format('hr')">分割线</button>
      <span class="md-toolbar-hint faint">
        {{ mode === 'live' ? '点击任意段落就地编辑 · Esc / Ctrl+Enter 完成 · Ctrl+S 保存' : 'Ctrl+B 粗体 · Ctrl+I 斜体 · Ctrl+K 链接 · Ctrl+S 保存' }}
      </span>
    </div>

    <div v-if="tab.error" class="md-error error-text">⚠ {{ tab.error }}</div>

    <div class="md-main">
      <div class="md-editor-area">
        <!-- 所见即所得：分块就地渲染与编辑 -->
        <div
          v-if="mode === 'live'"
          ref="liveScrollRef"
          class="md-live-scroll md-doc"
          @scroll="onScrollTrack"
        >
          <div
            v-for="rb in renderedBlocks"
            :key="rb.id"
            class="md-block"
            :class="{
              'is-editing': editingBlockId === rb.id,
              'focus-dim': focusMode && activeBlockId !== null && activeBlockId !== rb.id,
            }"
            @click="onBlockClick(rb.id, $event)"
          >
            <textarea
              v-if="editingBlockId === rb.id"
              :ref="(el) => setBlockRef(rb.id, el)"
              class="md-block-input"
              :class="blockEditClass(rb.id)"
              :value="blocks.find((b) => b.id === rb.id)?.text ?? ''"
              spellcheck="false"
              placeholder="输入 Markdown…"
              @input="onBlockInput(rb.id, $event)"
              @blur="commitBlock(rb.id)"
              @keydown="onBlockKeydown(rb.id, $event)"
            ></textarea>
            <div v-else-if="rb.html" class="md-html" v-html="rb.html" @click="onHtmlClick"></div>
            <div v-else class="md-empty-block faint">点击开始输入 Markdown…</div>
          </div>
          <div class="md-doc-end" @click="beginEdit(blocks[blocks.length - 1]?.id ?? 0, 1)"></div>
        </div>

        <!-- 分屏：源码 + 实时渲染 -->
        <div v-else-if="mode === 'split'" class="md-split">
          <div class="md-split-pane">
            <textarea
              ref="sourceRef"
              v-model="tab.mdContent"
              class="md-source"
              spellcheck="false"
              @input="onSourceInput"
              @scroll="onSourceScroll"
              @keydown="onEditorKeydown"
            ></textarea>
          </div>
          <div
            ref="previewRef"
            class="md-split-pane md-preview md-doc md-html"
            v-html="fullDoc.html"
            @scroll="onPreviewScroll(); onScrollTrack()"
            @click="onHtmlClick"
          ></div>
        </div>

        <!-- 纯源码 -->
        <textarea
          v-else
          ref="sourceRef"
          v-model="tab.mdContent"
          class="md-source md-source-full"
          spellcheck="false"
          @input="onSourceInput"
          @keydown="onEditorKeydown"
        ></textarea>
      </div>

      <aside v-if="outlineOpen && mode !== 'source'" class="md-outline">
        <div class="md-outline-head">大纲</div>
        <div class="md-outline-list">
          <button
            v-for="h in outline"
            :key="h.id"
            class="md-outline-item"
            :class="['level-' + h.level, { active: activeHeadingId === h.id }]"
            :title="h.text"
            @click="gotoHeading(h)"
          >{{ h.text }}</button>
          <p v-if="!outline.length" class="faint md-outline-empty">暂无标题</p>
        </div>
      </aside>
    </div>

    <div class="md-status">
      <span>{{ stats.words }} 字 · {{ stats.lines }} 行 · {{ stats.chars }} 字符</span>
      <div class="topbar-spacer"></div>
      <span v-if="tab.mdError" class="error-text">{{ tab.mdError }}</span>
      <span v-else-if="tab.mdSaving" class="faint">保存中…</span>
      <span v-else-if="tab.mdDirty" class="md-dirty">未保存</span>
      <span v-else class="faint">已保存{{ savedTime }}</span>
      <span class="faint">UTF-8 · Markdown</span>
    </div>
  </div>
</template>

<style scoped>
.md-view {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  user-select: text;
  -webkit-user-select: text;
}
.md-view button { user-select: none; -webkit-user-select: none; }
.md-top {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 8px 14px;
  border-bottom: 1px solid var(--border);
  background: var(--bg-panel);
  flex-wrap: wrap;
}
.md-file { display: flex; flex-direction: column; min-width: 0; flex: 1; }
.md-name { font-weight: 650; color: var(--text); }
.md-path { font-size: 11px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 46vw; }
.md-top-actions { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.md-mode-switch {
  display: inline-flex;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-sm);
  overflow: hidden;
}
.md-mode-btn {
  appearance: none;
  border: 0;
  background: var(--bg-elev);
  color: var(--text-dim);
  font: inherit;
  font-size: 11px;
  padding: 4px 10px;
  cursor: pointer;
}
.md-mode-btn + .md-mode-btn { border-left: 1px solid var(--border-strong); }
.md-mode-btn:hover { background: var(--bg-hover); color: var(--text); }
.md-mode-btn.active { background: var(--accent); color: #fff; }
.md-on { background: var(--accent-soft) !important; border-color: rgba(91, 140, 255, .45) !important; color: var(--accent-hover) !important; }

.md-toolbar {
  display: flex;
  align-items: center;
  gap: 3px;
  padding: 5px 14px;
  border-bottom: 1px solid var(--border);
  background: var(--bg-panel);
  flex-wrap: wrap;
}
.md-fmt {
  appearance: none;
  border: 1px solid transparent;
  background: transparent;
  color: var(--text-dim);
  border-radius: 4px;
  padding: 3px 8px;
  font: inherit;
  font-size: 12px;
  line-height: 1.3;
  cursor: pointer;
}
.md-fmt:hover { background: var(--bg-hover); color: var(--text); border-color: var(--border); }
.md-sep { width: 1px; height: 16px; background: var(--border-strong); margin: 0 5px; }
.md-toolbar-hint { font-size: 11px; margin-left: auto; white-space: nowrap; }
.md-error { padding: 6px 14px; border-bottom: 1px solid var(--border); }

.md-main { flex: 1; min-height: 0; display: flex; overflow: hidden; }
.md-editor-area { flex: 1; min-width: 0; min-height: 0; display: flex; flex-direction: column; }
.md-live-scroll { flex: 1; overflow: auto; padding: 24px 32px 120px; }
.md-doc { max-width: 860px; margin: 0 auto; width: 100%; }
.focus-on .md-doc { max-width: 720px; }
.md-block { position: relative; padding: 2px 6px; border-radius: 4px; cursor: text; transition: opacity .15s; }
.md-block:hover:not(.is-editing) { background: rgba(127, 140, 180, .06); }
.md-block.focus-dim { opacity: .28; }
.md-block.focus-dim:hover, .md-block.is-editing { opacity: 1; }
.md-block.is-editing { background: var(--accent-soft); }
.md-block-input {
  width: 100%;
  display: block;
  background: transparent;
  border: 0;
  outline: none;
  color: var(--text);
  font-family: var(--mono);
  font-size: 13px;
  line-height: 1.8;
  padding: 0;
  margin: 0;
  resize: none;
  overflow: hidden;
  white-space: pre-wrap;
  word-break: break-word;
}
.md-block-input.md-input-h1 { font-size: 1.85em; font-weight: 680; line-height: 1.4; }
.md-block-input.md-input-h2 { font-size: 1.45em; font-weight: 680; line-height: 1.4; }
.md-block-input.md-input-h3 { font-size: 1.2em; font-weight: 680; line-height: 1.4; }
.md-block-input.md-input-quote { color: var(--text-dim); border-left: 3px solid var(--accent); padding-left: 10px; }
.md-block-input.md-input-code { background: var(--bg-elev); border: 1px solid var(--border); padding: 10px 12px; border-radius: 4px; }
.md-empty-block { font-size: 13px; padding: 4px 0; font-style: italic; }
.md-doc-end { min-height: 90px; cursor: text; }

.md-split { flex: 1; min-height: 0; display: flex; }
.md-split-pane { flex: 1; min-width: 0; min-height: 0; overflow: auto; }
.md-split-pane + .md-split-pane { border-left: 1px solid var(--border); }
.md-source {
  width: 100%;
  height: 100%;
  background: var(--bg-base);
  border: 0;
  outline: none;
  color: var(--text);
  font-family: var(--mono);
  font-size: 13px;
  line-height: 1.8;
  padding: 20px 24px;
  resize: none;
  display: block;
  white-space: pre-wrap;
  word-break: break-word;
}
.md-source-full { flex: 1; min-height: 0; }
.md-preview { padding: 20px 28px 100px; }

/* Typora 风格排版 */
.md-html {
  color: var(--text);
  font-size: 14px;
  line-height: 1.85;
  word-wrap: break-word;
}
.md-html :deep(h1), .md-html :deep(h2), .md-html :deep(h3),
.md-html :deep(h4), .md-html :deep(h5), .md-html :deep(h6) {
  font-weight: 680;
  line-height: 1.4;
  margin: 1.3em 0 .6em;
  color: var(--text);
  scroll-margin-top: 16px;
}
.md-html :deep(h1) { font-size: 1.85em; padding-bottom: .3em; border-bottom: 1px solid var(--border); }
.md-html :deep(h2) { font-size: 1.45em; padding-bottom: .25em; border-bottom: 1px solid var(--border); }
.md-html :deep(h3) { font-size: 1.2em; }
.md-html :deep(h4) { font-size: 1.05em; }
.md-html :deep(h5), .md-html :deep(h6) { font-size: .95em; color: var(--text-dim); }
.md-html :deep(p) { margin: .55em 0; }
.md-html :deep(strong) { font-weight: 700; color: var(--text); }
.md-html :deep(a) { color: var(--accent-hover); text-decoration: none; border-bottom: 1px solid rgba(91, 140, 255, .35); }
.md-html :deep(a:hover) { border-bottom-color: var(--accent-hover); }
.md-html :deep(blockquote) {
  margin: .8em 0;
  padding: .2em 1em;
  border-left: 3px solid var(--accent);
  background: var(--accent-soft);
  color: var(--text-dim);
}
.md-html :deep(ul), .md-html :deep(ol) { margin: .5em 0; padding-left: 1.8em; }
.md-html :deep(li) { margin: .2em 0; }
.md-html :deep(li > ul), .md-html :deep(li > ol) { margin: .1em 0; }
.md-html :deep(input[type='checkbox']) { accent-color: var(--accent); margin-right: 6px; }
.md-html :deep(code) {
  font-family: var(--mono);
  font-size: .88em;
  background: var(--bg-elev);
  border: 1px solid var(--border);
  border-radius: 4px;
  padding: 1px 5px;
}
.md-html :deep(pre) {
  background: var(--bg-elev);
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  padding: 12px 14px;
  overflow-x: auto;
  line-height: 1.6;
  margin: .8em 0;
}
.md-html :deep(pre code) { background: none; border: 0; padding: 0; font-size: 12.5px; }
.md-html :deep(table) { border-collapse: collapse; margin: .8em 0; max-width: 100%; display: block; overflow-x: auto; }
.md-html :deep(th), .md-html :deep(td) {
  border: 1px solid var(--border-strong);
  padding: 6px 12px;
  text-align: left;
}
.md-html :deep(th) { background: var(--bg-elev); font-weight: 650; }
.md-html :deep(tr:nth-child(even) td) { background: rgba(127, 140, 180, .04); }
.md-html :deep(hr) { border: 0; border-top: 1px solid var(--border-strong); margin: 1.5em 0; }
.md-html :deep(img) { max-width: 100%; border-radius: var(--radius-sm); }
.md-html :deep(del) { color: var(--text-faint); }

/* highlight.js 配色（跟随深浅主题） */
.md-html :deep(.hljs-keyword), .md-html :deep(.hljs-selector-tag),
.md-html :deep(.hljs-literal), .md-html :deep(.hljs-type) { color: #c792ea; }
.md-html :deep(.hljs-string), .md-html :deep(.hljs-attr),
.md-html :deep(.hljs-template-variable) { color: #a5d6a7; }
.md-html :deep(.hljs-number), .md-html :deep(.hljs-built_in),
.md-html :deep(.hljs-symbol) { color: #f78c6c; }
.md-html :deep(.hljs-title), .md-html :deep(.hljs-function .hljs-title) { color: #82aaff; }
.md-html :deep(.hljs-comment), .md-html :deep(.hljs-quote) { color: var(--text-faint); font-style: italic; }
.md-html :deep(.hljs-meta), .md-html :deep(.hljs-variable) { color: #ffcb6b; }
:root[data-theme='light'] .md-html :deep(.hljs-keyword),
:root[data-theme='light'] .md-html :deep(.hljs-selector-tag),
:root[data-theme='light'] .md-html :deep(.hljs-literal),
:root[data-theme='light'] .md-html :deep(.hljs-type) { color: #a626a4; }
:root[data-theme='light'] .md-html :deep(.hljs-string),
:root[data-theme='light'] .md-html :deep(.hljs-attr),
:root[data-theme='light'] .md-html :deep(.hljs-template-variable) { color: #50a14f; }
:root[data-theme='light'] .md-html :deep(.hljs-number),
:root[data-theme='light'] .md-html :deep(.hljs-built_in),
:root[data-theme='light'] .md-html :deep(.hljs-symbol) { color: #986801; }
:root[data-theme='light'] .md-html :deep(.hljs-title),
:root[data-theme='light'] .md-html :deep(.hljs-function .hljs-title) { color: #4078f2; }
:root[data-theme='light'] .md-html :deep(.hljs-meta),
:root[data-theme='light'] .md-html :deep(.hljs-variable) { color: #c18401; }

/* 大纲侧栏 */
.md-outline {
  width: 210px;
  flex: 0 0 210px;
  border-left: 1px solid var(--border);
  background: var(--bg-panel);
  display: flex;
  flex-direction: column;
  min-height: 0;
}
.md-outline-head {
  padding: 10px 14px;
  font-size: 11px;
  font-weight: 650;
  color: var(--text-faint);
  text-transform: uppercase;
  letter-spacing: .04em;
  border-bottom: 1px solid var(--border);
}
.md-outline-list { flex: 1; overflow: auto; padding: 6px; }
.md-outline-item {
  display: block;
  width: 100%;
  appearance: none;
  border: 0;
  background: transparent;
  color: var(--text-dim);
  font: inherit;
  font-size: 12px;
  text-align: left;
  padding: 4px 8px;
  border-radius: 4px;
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.md-outline-item.level-2 { padding-left: 18px; }
.md-outline-item.level-3 { padding-left: 30px; font-size: 11.5px; }
.md-outline-item.level-4, .md-outline-item.level-5, .md-outline-item.level-6 { padding-left: 40px; font-size: 11px; color: var(--text-faint); }
.md-outline-item:hover { background: var(--bg-hover); color: var(--text); }
.md-outline-item.active { background: var(--accent-soft); color: var(--accent-hover); }
.md-outline-empty { font-size: 11px; text-align: center; padding: 16px 8px; }

.md-status {
  height: 28px;
  flex: 0 0 28px;
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 0 14px;
  border-top: 1px solid var(--border);
  background: var(--bg-panel);
  font-size: 11px;
  color: var(--text-dim);
}
.md-dirty { color: var(--warn); }
</style>
