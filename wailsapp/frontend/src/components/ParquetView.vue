<script setup lang="ts">
import { computed } from 'vue'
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
</script>

<template>
  <div class="parquet-view">
    <div class="pq-top">
      <div class="pq-file">
        <span class="pq-name">{{ tab.account.Name }}</span>
        <span class="pq-path faint" :title="tab.account.LocalPath">{{ tab.account.LocalPath }}</span>
      </div>
      <div class="pq-meta faint">
        共 {{ tab.parquetTotal }} 行 · 显示 {{ rangeStart }}–{{ rangeEnd }} 行
        <span v-if="tab.parquetHeaders.length"> · {{ tab.parquetHeaders.length }} 列</span>
      </div>
    </div>

    <div class="table-wrap">
      <div class="table-scroll">
        <table v-if="tab.parquetHeaders.length" class="pq-table">
          <thead>
            <tr>
              <th class="pq-rownum">#</th>
              <th v-for="(h, i) in tab.parquetHeaders" :key="i">{{ h }}</th>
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
          这个 parquet 文件没有列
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
  </div>
</template>

<style scoped>
.parquet-view {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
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
}
</style>
