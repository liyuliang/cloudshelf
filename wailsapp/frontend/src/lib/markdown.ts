import { marked } from 'marked'
import DOMPurify from 'dompurify'
import hljs from 'highlight.js/lib/common'

export interface Heading {
  level: number
  text: string
  id: string
  index: number
}

export interface MdBlock {
  id: number
  text: string
  sep: string
}

let nextBlockId = 1

marked.setOptions({ gfm: true, breaks: false })

/** 把 Markdown 渲染为安全的 HTML，并做代码高亮与外部链接处理。 */
export function renderMarkdown(src: string): string {
  if (!src.trim()) return ''
  const raw = marked.parse(src, { async: false }) as string
  const clean = DOMPurify.sanitize(raw, {
    USE_PROFILES: { html: true },
    ADD_ATTR: ['target', 'rel', 'id', 'class'],
  })
  const doc = new DOMParser().parseFromString(clean, 'text/html')
  for (const code of doc.querySelectorAll('pre > code')) {
    const lang = /language-([\w+-]+)/.exec(code.className)?.[1]
    if (lang && hljs.getLanguage(lang)) {
      try {
        hljs.highlightElement(code as HTMLElement)
      } catch {
        // 高亮失败时保留原始文本
      }
    }
  }
  for (const a of doc.querySelectorAll('a[href]')) {
    const href = a.getAttribute('href') || ''
    if (/^(https?:|mailto:)/i.test(href)) {
      a.setAttribute('target', '_blank')
      a.setAttribute('rel', 'noopener noreferrer')
    }
  }
  return doc.body.innerHTML
}

/** 给 HTML 中的标题分配锚点 id，并返回大纲条目。idPlaceholder 用于缓存后统一编号。 */
export function annotateHeadings(html: string, startIndex: number, idPlaceholder = ''): {
  html: string
  headings: Heading[]
  nextIndex: number
} {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const headings: Heading[] = []
  let idx = startIndex
  for (const el of doc.querySelectorAll('h1, h2, h3, h4, h5, h6')) {
    const id = idPlaceholder || `md-h-${idx}`
    el.id = id
    headings.push({
      level: Number(el.tagName.slice(1)),
      text: (el.textContent || '').trim() || '（无标题）',
      id,
      index: idx,
    })
    idx++
  }
  return { html: doc.body.innerHTML, headings, nextIndex: idx }
}

export interface CachedBlockRender {
  html: string // 标题 id 为 __MDH__ 占位，渲染时按文档顺序替换为 md-h-N
  headings: { level: number; text: string }[]
}

const renderCache = new Map<string, CachedBlockRender>()
const MAX_CACHE = 400

/** 按块内容缓存渲染结果，避免每次按键重渲染整篇文档。 */
export function renderBlockCached(text: string): CachedBlockRender {
  const hit = renderCache.get(text)
  if (hit) return hit
  const { html, headings } = annotateHeadings(renderMarkdown(text), 0, '__MDH__')
  const entry: CachedBlockRender = {
    html,
    headings: headings.map((h) => ({ level: h.level, text: h.text })),
  }
  if (renderCache.size >= MAX_CACHE) renderCache.clear()
  renderCache.set(text, entry)
  return entry
}

/** 将占位 id 替换为文档内唯一编号，并补齐大纲条目。 */
export function assignHeadingIds(
  cached: CachedBlockRender, startIndex: number,
): { html: string; headings: Heading[]; nextIndex: number } {
  let idx = startIndex
  const headings: Heading[] = []
  const html = cached.html.replace(/id="__MDH__"/g, () => {
    const id = `md-h-${idx}`
    headings.push({ ...cached.headings[headings.length], id, index: idx })
    idx++
    return `id="${id}"`
  })
  return { html, headings, nextIndex: idx }
}

/**
 * 按空行切分为块，保留原始空行分隔（包括行尾空格与末尾换行），
 * 使 joinBlocks(splitBlocks(src)) === src，且围栏代码块内部的空行不会被切开。
 */
export function splitBlocks(src: string): MdBlock[] {
  if (src === '') return [{ id: nextBlockId++, text: '', sep: '' }]
  const normalized = src.replace(/\r\n/g, '\n')
  const lines = normalized.match(/[^\n]*\n|[^\n]+$/g) || []
  const blocks: MdBlock[] = []
  let cur = ''
  let sep = ''
  let inFence = false
  let fenceChar = ''
  let fenceLen = 0

  const flush = () => {
    blocks.push({ id: nextBlockId++, text: cur, sep })
    cur = ''
    sep = ''
  }

  for (const line of lines) {
    const body = line.replace(/\n$/, '')
    const fm = /^\s*(`{3,}|~{3,})/.exec(body)
    if (fm) {
      if (!inFence) {
        inFence = true
        fenceChar = fm[1][0]
        fenceLen = fm[1].length
      } else if (fm[1][0] === fenceChar && fm[1].length >= fenceLen) {
        inFence = false
      }
    }
    if (!inFence && body.trim() === '') {
      sep += line
    } else {
      if (sep) flush()
      cur += line
    }
  }
  if (cur || sep || blocks.length === 0) flush()
  return blocks
}

export function joinBlocks(blocks: MdBlock[]): string {
  return blocks.map((b) => b.text + b.sep).join('')
}

export interface DocStats {
  chars: number
  lines: number
  words: number
}

export function countStats(src: string): DocStats {
  const chars = src.length
  const lines = src === '' ? 0 : src.split('\n').length
  const cjk = (src.match(/[\u3400-\u9fff\uf900-\ufaff]/g) || []).length
  const latin = (src.match(/[A-Za-z0-9_'-]+/g) || []).length
  return { chars, lines, words: cjk + latin }
}

export interface EditResult {
  value: string
  start: number
  end: number
}

/** 包裹选区（粗体/斜体/行内代码等）；无选区时插入占位文本并选中。 */
export function wrapSelection(
  src: string, start: number, end: number, before: string, after: string, placeholder: string,
): EditResult {
  const selected = src.slice(start, end) || placeholder
  const value = src.slice(0, start) + before + selected + after + src.slice(end)
  return {
    value,
    start: start + before.length,
    end: start + before.length + selected.length,
  }
}

/** 给选区涉及的每一行加前缀（标题/列表/引用）。 */
export function prefixLines(
  src: string, start: number, end: number, prefix: string,
): EditResult {
  const lineStart = src.lastIndexOf('\n', start - 1) + 1
  const nextBreak = src.indexOf('\n', end)
  const lineEnd = nextBreak < 0 ? src.length : nextBreak
  const body = src.slice(lineStart, lineEnd)
  const lines = body.split('\n')
  const already = lines.every((l) => l.startsWith(prefix))
  const changed = lines.map((l) => (already ? l.slice(prefix.length) : prefix + l)).join('\n')
  const value = src.slice(0, lineStart) + changed + src.slice(lineEnd)
  return {
    value,
    start: lineStart,
    end: lineStart + changed.length,
  }
}

/** 在选区位置插入片段。 */
export function insertText(
  src: string, start: number, end: number, text: string, caretBack = 0,
): EditResult {
  const value = src.slice(0, start) + text + src.slice(end)
  const pos = start + text.length - caretBack
  return { value, start: pos, end: pos }
}
