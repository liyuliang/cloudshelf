<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { EventsOn } from '../../wailsjs/runtime/runtime'
import { api, type TransferProgress } from '../lib/api'

interface Row {
  id: string
  name: string
  percent: number
  status: string
  error: string
  cancelling?: boolean
}

const rows = ref<Row[]>([])
const MAX_ROWS = 200
let off: (() => void) | undefined
let pruneTimer: number | undefined

onMounted(() => {
  off = EventsOn('transfer:progress', (...args: unknown[]) => {
    // Wails 把 EventsEmit 的 optionalData 展开成回调参数；兼容单对象与包成数组的两种形式。
    const first = args.length === 1 ? args[0] : args
    const p = (Array.isArray(first) ? first[0] : first) as TransferProgress | undefined
    if (!p || !p.ID) return
    const idx = rows.value.findIndex((r) => r.id === p.ID)
    const prev = idx >= 0 ? rows.value[idx] : undefined
    // 已取消的任务忽略滞后到达的 running 事件
    if (prev?.status === 'cancelled' && p.Status === 'running') return
    const row: Row = {
      id: p.ID,
      name: p.Name,
      percent:
        p.Status === 'cancelled' && prev
          ? prev.percent
          : Math.max(0, Math.min(100, p.Percent || 0)),
      status: p.Status,
      error: p.Error || '',
      cancelling: p.Status === 'running' ? prev?.cancelling : false,
    }
    if (idx < 0) rows.value.push(row)
    else rows.value[idx] = row
    // 防止长期运行后行数无限增长：超过上限时丢弃最早的已结束行
    if (rows.value.length > MAX_ROWS) {
      rows.value = rows.value.filter((r) => r.status === 'running')
        .concat(rows.value.filter((r) => r.status !== 'running').slice(-MAX_ROWS))
    }
  })
  // 每 60 秒自动清除已结束超过 2 分钟的行，防止长期驻留内存
  pruneTimer = window.setInterval(() => {
    const before = rows.value.length
    rows.value = rows.value.filter((r) => r.status === 'running')
    // 仅在实际清除了行时保留日志行为（静默操作）
    void before
  }, 120_000)
})
onBeforeUnmount(() => {
  off?.()
  if (pruneTimer) window.clearInterval(pruneTimer)
})

const running = computed(() => rows.value.filter((r) => r.status === 'running').length)
const finished = computed(() => rows.value.filter((r) => r.status !== 'running').length)

function clearFinished() {
  rows.value = rows.value.filter((r) => r.status === 'running')
}

function cancelOne(r: Row) {
  if (r.status !== 'running' || r.cancelling) return
  r.cancelling = true
  void api.cancelTransfer(r.id)
}

function cancelAll() {
  for (const r of rows.value) {
    if (r.status === 'running') r.cancelling = true
  }
  void api.cancelAllTransfers()
}

function statusText(r: Row): string {
  if (r.status === 'done') return '✓ 完成'
  if (r.status === 'error') return '✗ 失败'
  if (r.status === 'cancelled') return '已取消'
  if (r.cancelling) return '取消中…'
  return '传输中'
}
</script>

<template>
  <div v-if="rows.length" class="transfer-area">
    <div class="transfer-head">
      <span class="transfer-title">传输进度</span>
      <span v-if="running" class="badge badge-accent">{{ running }} 进行中</span>
      <span v-if="finished" class="badge badge-success">{{ finished }} 已结束</span>
      <div class="topbar-spacer"></div>
      <button
        v-if="running"
        class="btn btn-ghost btn-icon"
        title="取消全部进行中的传输"
        @click="cancelAll"
      >
        全部取消
      </button>
      <button class="btn btn-ghost btn-icon" title="清除已结束的任务" @click="clearFinished">清除已完成</button>
    </div>
    <div class="transfer-scroll">
      <div v-for="r in rows" :key="r.id" class="transfer-row">
        <span class="transfer-name" :title="r.name">{{ r.name }}</span>
        <span
          class="transfer-state"
          :class="{
            ok: r.status === 'done',
            bad: r.status === 'error',
            cancelled: r.status === 'cancelled',
          }"
        >{{ statusText(r) }}</span>
        <div class="progress-track">
          <div
            class="progress-fill"
            :class="{
              done: r.status === 'done',
              bad: r.status === 'error',
              cancelled: r.status === 'cancelled',
            }"
            :style="{ width: r.percent + '%' }"
          ></div>
        </div>
        <span class="transfer-pct mono">{{ r.percent }}%</span>
        <button
          v-if="r.status === 'running'"
          class="btn btn-ghost transfer-cancel"
          :disabled="r.cancelling"
          title="取消此任务"
          @click="cancelOne(r)"
        >
          取消
        </button>
        <span v-else></span>
      </div>
      <div v-if="rows.some((r) => r.status === 'error' && r.error)" class="transfer-errors">
        <p v-for="r in rows.filter((x) => x.status === 'error' && x.error)" :key="r.id" class="error-text">
          {{ r.name }}：{{ r.error }}
        </p>
      </div>
    </div>
  </div>
</template>
