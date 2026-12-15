<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { api, errText, type ParquetColumnFilter } from '../lib/api'
import { useBrowser, type BrowserTab } from '../stores/browser'

const props = defineProps<{ tab: BrowserTab }>()
const browser = useBrowser()

const pageSizeOptions = [50, 100, 200, 500]
const pageIndex = computed(() =>
  Math.floor(props.tab.parquetOffset / (props.tab.parquetLimit || 1)),
)
const pageCount = computed(() =>
  Math.max(1, Math.ceil(props.tab.parquetTotal / (props.tab.parquetLimit || 1))),
)
const rangeStart = computed(() =>
  props.tab.parquetTotal === 0 ? 0 : props.tab.parquetOffset + 1,
)
const rangeEnd = computed(() => props.tab.parquetOffset + props.tab.parquetRows.length)
const canPrev = computed(() => props.tab.parquetOffset > 0)
const canNext = computed(() => rangeEnd.value < props.tab.parquetTotal)
const hasActiveFilters = computed(() => props.tab.parquetFilters.length > 0)

function goto(offset: number) {
  if (props.tab.loading) return
  void browser.loadParquet(props.tab, Math.max(0, offset))
}
function prev() {
  goto(props.tab.parquetOffset - props.tab.parquetLimit)
}
function next() {
  goto(props.tab.parquetOffset + props.tab.parquetLimit)
}
function refresh() {
  void browser.loadParquet(props.tab, props.tab.parquetOffset)
}
function changePageSize(e: Event) {
  const n = Number((e.target as HTMLSelectElement).value)
  if (!Number.isFinite(n) || n <= 0) return
  props.tab.parquetLimit = n
  goto(0)
}

// ---- Excel 风格表头筛选 ----

const popoverRef = ref<HTMLElement | null>(null)
const searchInputRef = ref<HTMLInputElement | null>(null)

const filterPopup = reactive({
  open: false,
  column: '',
  left: 0,
  top: 0,
  loading: false,
  error: '',
  values: [] as string[],
  truncated: false,
  search: '',
  selected: new Set<string>(),
})

let distinctReqSeq = 0
let searchTimer: number | undefined

function findFilter(col: string): ParquetColumnFilter | undefined {
  return props.tab.parquetFilters.find((f) => f.column === col)
}

function isColFiltered(col: string): boolean {
  return !!findFilter(col)
}

function filterSummary(f: ParquetColumnFilter): string {
  if (f.text) return `包含 "${f.text}"`
  if (f.useValues) {
    if (f.values.length === 0) return '空结果'
    if (f.values.length === 1) return f.values[0] === '' ? '(空白)' : f.values[0]
    return `${f.values.length} 项`
  }
  return ''
}

async function fetchDistinct(col: string, search: string, preserveSelection: boolean) {
  const seq = ++distinctReqSeq
  filterPopup.loading = true
  filterPopup.error = ''
  try {
    const res = await api.parquetDistinctValues(
      props.tab.account,
      col,
      props.tab.parquetFilters,
      search,
    )
    if (seq !== distinctReqSeq || !filterPopup.open || filterPopup.column !== col) return
    const vals = res.values || []
    filterPopup.values = vals
    filterPopup.truncated = !!res.truncated

    if (!preserveSelection) {
      const existing = findFilter(col)
      if (existing?.useValues) {
        filterPopup.selected = new Set(existing.values)
      } else {
        filterPopup.selected = new Set(vals)
      }
    } else {
      // 搜索关键字变化时：默认勾选新搜出来的全部匹配项，方便直接点确定
      filterPopup.selected = new Set(vals)
    }
  } catch (e) {
    if (seq === distinctReqSeq) filterPopup.error = errText(e)
  } finally {
    if (seq === distinctReqSeq) filterPopup.loading = false
  }
}

function openFilter(col: string, ev: MouseEvent) {
  if (filterPopup.open && filterPopup.column === col) {
    closeFilter()
    return
  }
  const btn = ev.currentTarget as HTMLElement | null
  const th = btn?.closest('th') ?? btn
  const rect = th?.getBoundingClientRect()
  const popW = 276
  const popH = 360
  const left = rect ? Math.max(8, Math.min(rect.left, window.innerWidth - popW - 8)) : 16
  const top = rect ? Math.max(8, Math.min(rect.bottom + 4, window.innerHeight - popH - 8)) : 80

  const existing = findFilter(col)
  filterPopup.open = true
  filterPopup.column = col
  filterPopup.left = left
  filterPopup.top = top
  filterPopup.values = []
  filterPopup.truncated = false
  filterPopup.error = ''
  filterPopup.search = existing?.text || ''
  filterPopup.selected = new Set()

  void fetchDistinct(col, filterPopup.search, false).then(() => {
    searchInputRef.value?.focus()
  })
}

function closeFilter() {
  filterPopup.open = false
  filterPopup.column = ''
  if (searchTimer) {
    window.clearTimeout(searchTimer)
    searchTimer = undefined
  }
}

function onSearchInput() {
  if (searchTimer) window.clearTimeout(searchTimer)
  const col = filterPopup.column
  const q = filterPopup.search
  searchTimer = window.setTimeout(() => {
    if (filterPopup.open && filterPopup.column === col) {
      void fetchDistinct(col, q, true)
    }
  }, 220)
}

const checkedCount = computed(() => {
  let n = 0
  for (const v of filterPopup.values) {
    if (filterPopup.selected.has(v)) n++
  }
  return n
})

const allChecked = computed(
  () => filterPopup.values.length > 0 && checkedCount.value === filterPopup.values.length,
)

const someChecked = computed(
  () => checkedCount.value > 0 && checkedCount.value < filterPopup.values.length,
)

function toggleAll() {
  const next = new Set(filterPopup.selected)
  if (allChecked.value) {
    for (const v of filterPopup.values) next.delete(v)
  } else {
    for (const v of filterPopup.values) next.add(v)
  }
  filterPopup.selected = next
}

function toggleValue(val: string) {
  const next = new Set(filterPopup.selected)
  if (next.has(val)) next.delete(val)
  else next.add(val)
  filterPopup.selected = next
}

function applyFilter() {
  const col = filterPopup.column
  if (!col) return
  const search = filterPopup.search.trim()
  const nextFilters = props.tab.parquetFilters.filter((f) => f.column !== col)

  if (search && filterPopup.truncated && allChecked.value) {
    // 高基数列截断时，全选搜索结果等价于全文件关键字包含筛选
    nextFilters.push({ column: col, values: [], useValues: false, text: search })
  } else if (!filterPopup.truncated && !search && allChecked.value) {
    // 未截断且无搜索且全选：等于不筛选此列
  } else {
    const picked = filterPopup.values.filter((v) => filterPopup.selected.has(v))
    nextFilters.push({ column: col, values: picked, useValues: true, text: '' })
  }

  props.tab.parquetFilters = nextFilters
  closeFilter()
  goto(0)
}

function clearColFilter(col: string) {
  props.tab.parquetFilters = props.tab.parquetFilters.filter((f) => f.column !== col)
  if (filterPopup.open && filterPopup.column === col) closeFilter()
  goto(0)
}

function clearAllFilters() {
  props.tab.parquetFilters = []
  closeFilter()
  goto(0)
}

function onDocMouseDown(e: MouseEvent) {
  if (!filterPopup.open) return
  const target = e.target as HTMLElement | null
  if (!target) return
  if (popoverRef.value?.contains(target)) return
  if (target.closest('.pq-filter-btn')) return
  closeFilter()
}

function onDocKeyDown(e: KeyboardEvent) {
  if (e.key === 'Escape' && filterPopup.open) {
    closeFilter()
  }
}

watch(
  () => props.tab.id,
  () => closeFilter(),
)

onMounted(() => {
  document.addEventListener('mousedown', onDocMouseDown)
  document.addEventListener('keydown', onDocKeyDown)
})

onBeforeUnmount(() => {
  document.removeEventListener('mousedown', onDocMouseDown)
  document.removeEventListener('keydown', onDocKeyDown)
  if (searchTimer) window.clearTimeout(searchTimer)
})
</script>

<template>
  <div class="parquet-view">
    <div class="pq-top">
      <div class="pq-file">
        <span class="pq-name">{{ tab.account.Name }}</span>
        <span class="pq-path faint" :title="tab.account.LocalPath">{{ tab.account.LocalPath }}</span>
      </div>
      <div class="pq-meta faint">
        <template v-if="hasActiveFilters">
          筛选 {{ tab.parquetTotal }} / {{ tab.parquetFileTotal }} 行
        </template>
        <template v-else>
          共 {{ tab.parquetTotal }} 行
        </template>
        · 显示 {{ rangeStart }}–{{ rangeEnd }} 行
        <span v-if="tab.parquetHeaders.length"> · {{ tab.parquetHeaders.length }} 列</span>
      </div>
    </div>

    <div v-if="hasActiveFilters" class="pq-filter-bar">
      <span class="pq-filter-bar-label faint">筛选:</span>
      <span v-for="f in tab.parquetFilters" :key="f.column" class="pq-filter-chip">
        <span class="pq-chip-col">{{ f.column }}</span>
        <span class="pq-chip-val">{{ filterSummary(f) }}</span>
        <button class="pq-chip-x" title="清除此列筛选" @click="clearColFilter(f.column)">✕</button>
      </span>
      <button class="btn pq-clear-all" @click="clearAllFilters">清除全部筛选</button>
    </div>

    <div class="table-wrap">
      <div class="table-scroll">
        <table v-if="tab.parquetHeaders.length" class="pq-table">
          <thead>
            <tr>
              <th class="pq-rownum">#</th>
              <th
                v-for="(h, i) in tab.parquetHeaders"
                :key="i"
                :class="{ 'pq-th-filtered': isColFiltered(h) }"
              >
                <div class="pq-th-inner">
                  <span class="pq-th-label" :title="h">{{ h }}</span>
                  <button
                    class="pq-filter-btn"
                    :class="{ active: isColFiltered(h) || (filterPopup.open && filterPopup.column === h) }"
                    :title="isColFiltered(h) ? '已筛选（点击修改）' : '筛选此列'"
                    @click.stop="openFilter(h, $event)"
                  >
                    <svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
                      <path
                        v-if="isColFiltered(h)"
                        fill="currentColor"
                        d="M1.5 2.5h13l-5 5.6v4.4l-3 1.5V8.1l-5-5.6z"
                      />
                      <path
                        v-else
                        fill="currentColor"
                        d="M4 6l4 4 4-4H4z"
                      />
                    </svg>
                  </button>
                </div>
              </th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(row, ri) in tab.parquetRows" :key="ri">
              <td class="pq-rownum">{{ tab.parquetOffset + ri + 1 }}</td>
              <td v-for="(cell, ci) in row" :key="ci" :title="cell">{{ cell }}</td>
            </tr>
          </tbody>
        </table>
        <p v-if="tab.loading" class="empty-hint faint">正在加载…</p>
        <p v-else-if="!tab.parquetHeaders.length && !tab.error" class="empty-hint faint">
          这个文件没有列
        </p>
        <p v-else-if="tab.parquetHeaders.length && !tab.parquetRows.length && !tab.error" class="empty-hint faint">
          没有符合当前筛选条件的数据
        </p>
      </div>
    </div>

    <div class="msg-area">
      <p v-if="tab.error" class="error-text">⚠ 读取失败: {{ tab.error }}</p>
    </div>

    <div class="action-bar">
      <button class="btn" :disabled="tab.loading || !canPrev" @click="prev">← 上一页</button>
      <button class="btn" :disabled="tab.loading || !canNext" @click="next">下一页 →</button>
      <span class="faint pq-page">第 {{ pageIndex + 1 }} / {{ pageCount }} 页</span>
      <select class="input pq-pagesize" :value="tab.parquetLimit" @change="changePageSize">
        <option v-for="n in pageSizeOptions" :key="n" :value="n">每页 {{ n }} 行</option>
      </select>
      <button class="btn" :disabled="tab.loading" @click="refresh">刷新</button>
      <div class="topbar-spacer"></div>
      <span class="faint">只读预览</span>
    </div>

    <!-- Excel 风格表头筛选浮层 -->
    <div
      v-if="filterPopup.open"
      ref="popoverRef"
      class="pq-filter-popover"
      :style="{ left: `${filterPopup.left}px`, top: `${filterPopup.top}px` }"
    >
      <div class="pq-pop-head">
        <span class="pq-pop-title" :title="filterPopup.column">{{ filterPopup.column }}</span>
        <button class="pq-pop-close" title="关闭" @click="closeFilter">✕</button>
      </div>

      <div class="pq-pop-search">
        <input
          ref="searchInputRef"
          v-model="filterPopup.search"
          class="input pq-pop-input"
          type="text"
          placeholder="搜索值…"
          @input="onSearchInput"
          @keydown.enter="applyFilter"
        />
      </div>

      <div class="pq-pop-body">
        <p v-if="filterPopup.loading" class="pq-pop-hint faint">正在读取列值…</p>
        <p v-else-if="filterPopup.error" class="pq-pop-hint error-text">{{ filterPopup.error }}</p>
        <template v-else>
          <label v-if="filterPopup.values.length" class="pq-pop-item pq-pop-all">
            <input
              type="checkbox"
              :checked="allChecked"
              :indeterminate="someChecked"
              @change="toggleAll"
            />
            <span>全选 ({{ filterPopup.values.length }})</span>
          </label>
          <div class="pq-pop-list">
            <label
              v-for="v in filterPopup.values"
              :key="v"
              class="pq-pop-item"
              :title="v || '(空白)'"
            >
              <input
                type="checkbox"
                :checked="filterPopup.selected.has(v)"
                @change="toggleValue(v)"
              />
              <span :class="{ 'pq-blank': v === '' }">{{ v === '' ? '(空白)' : v }}</span>
            </label>
            <p v-if="!filterPopup.values.length" class="pq-pop-hint faint">没有匹配的值</p>
          </div>
          <p v-if="filterPopup.truncated" class="pq-pop-trunc faint">
            仅展示前 {{ filterPopup.values.length }} 个值，可输入关键字搜索
          </p>
        </template>
      </div>

      <div class="pq-pop-foot">
        <button
          class="btn"
          :disabled="!isColFiltered(filterPopup.column)"
          @click="clearColFilter(filterPopup.column)"
        >
          清除筛选
        </button>
        <button class="btn primary" @click="applyFilter">确定</button>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* 允许鼠标选中并复制 Parquet 界面中的所有信息（覆盖全局 body 的 user-select: none） */
.parquet-view {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  user-select: text;
  -webkit-user-select: text;
}
.parquet-view button,
.parquet-view select {
  user-select: none;
  -webkit-user-select: none;
}
.pq-top {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.pq-file {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.pq-name {
  font-weight: 600;
  color: var(--text);
}
.pq-path {
  font-size: 11px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 60vw;
}
.pq-meta {
  margin-left: auto;
  font-size: 12px;
  white-space: nowrap;
}
.pq-filter-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  padding: 6px 14px;
  background: var(--bg-panel);
  border-bottom: 1px solid var(--border);
  font-size: 12px;
}
.pq-filter-bar-label {
  margin-right: 2px;
}
.pq-filter-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 8px;
  border-radius: var(--radius-sm);
  background: var(--accent-soft);
  border: 1px solid rgba(91, 140, 255, .35);
  color: var(--text);
}
.pq-chip-col {
  font-weight: 600;
}
.pq-chip-val {
  color: var(--text-dim);
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.pq-chip-x {
  background: none;
  border: none;
  color: var(--text-dim);
  cursor: pointer;
  padding: 0 2px;
  font-size: 11px;
  line-height: 1;
}
.pq-chip-x:hover {
  color: var(--text);
}
.pq-clear-all {
  margin-left: auto;
  padding: 2px 8px;
  font-size: 11px;
}
.pq-page {
  font-size: 12px;
}
.pq-pagesize {
  width: auto;
  padding: 4px 8px;
}
.pq-table {
  border-collapse: collapse;
  font-size: 12px;
  width: max-content;
  min-width: 100%;
}
.pq-table th,
.pq-table td {
  border-bottom: 1px solid var(--border);
  border-right: 1px solid var(--border);
  padding: 6px 10px;
  text-align: left;
  white-space: nowrap;
  max-width: 360px;
  overflow: hidden;
  text-overflow: ellipsis;
}
.pq-table thead th {
  position: sticky;
  top: 0;
  background: var(--bg-elev);
  color: var(--text-dim);
  font-weight: 600;
  z-index: 1;
  padding: 4px 6px 4px 10px;
}
.pq-table thead th.pq-th-filtered {
  color: var(--text);
  background: var(--bg-active);
}
.pq-th-inner {
  display: flex;
  align-items: center;
  gap: 6px;
}
.pq-th-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  user-select: text;
  -webkit-user-select: text;
}
.pq-filter-btn {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  padding: 0;
  border: 1px solid transparent;
  border-radius: 4px;
  background: transparent;
  color: var(--text-faint);
  cursor: pointer;
}
.pq-filter-btn:hover {
  background: var(--bg-hover);
  color: var(--text);
  border-color: var(--border-strong);
}
.pq-filter-btn.active {
  color: var(--accent);
  background: var(--accent-soft);
  border-color: rgba(91, 140, 255, .4);
}
.pq-table tbody tr:hover {
  background: var(--bg-hover);
}
.pq-table .pq-rownum {
  color: var(--text-faint);
  text-align: right;
  position: sticky;
  left: 0;
  background: var(--bg-panel);
}
.pq-table thead .pq-rownum {
  background: var(--bg-elev);
  z-index: 2;
  padding: 6px 10px;
}

/* Excel 风格筛选浮层 */
.pq-filter-popover {
  position: fixed;
  z-index: 900;
  width: 276px;
  background: var(--bg-panel);
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-sm);
  box-shadow: var(--shadow);
  display: flex;
  flex-direction: column;
  overflow: hidden;
  user-select: none;
}
.pq-pop-head {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 10px;
  background: var(--bg-elev);
  border-bottom: 1px solid var(--border);
}
.pq-pop-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
  font-size: 12px;
  user-select: text;
}
.pq-pop-close {
  background: none;
  border: none;
  color: var(--text-dim);
  cursor: pointer;
  padding: 2px 4px;
  border-radius: 4px;
}
.pq-pop-close:hover {
  background: var(--bg-hover);
  color: var(--text);
}
.pq-pop-search {
  padding: 8px 10px 6px;
}
.pq-pop-input {
  width: 100%;
  padding: 5px 8px;
  font-size: 12px;
}
.pq-pop-body {
  padding: 0 10px 8px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.pq-pop-list {
  max-height: 200px;
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: 4px;
  background: var(--bg-base);
  padding: 4px 0;
}
.pq-pop-item {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 4px 8px;
  font-size: 12px;
  cursor: pointer;
}
.pq-pop-item:hover {
  background: var(--bg-hover);
}
.pq-pop-item span {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.pq-pop-all {
  padding: 4px 2px;
  font-weight: 600;
}
.pq-blank {
  color: var(--text-faint);
  font-style: italic;
}
.pq-pop-hint,
.pq-pop-trunc {
  margin: 4px 0 0;
  padding: 4px 6px;
  font-size: 11px;
}
.pq-pop-foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  padding: 8px 10px;
  border-top: 1px solid var(--border);
  background: var(--bg-elev);
}
</style>
