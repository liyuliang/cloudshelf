<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { BrowserTab } from '../stores/browser'
import {
  api, errText,
  type IcebergWarehouse, type IcebergNamespace, type IcebergTable,
  type IcebergTableDetail, type IcebergQueryResult,
} from '../lib/api'

const props = defineProps<{ tab: BrowserTab }>()

const warehouses = ref<IcebergWarehouse[]>([])
const warehousesLoading = ref(false)
const warehousesError = ref('')
const selectedKey = ref('')
const selectedWarehouse = computed(
  () => warehouses.value.find(w => w.Key === selectedKey.value) ?? null,
)

const namespaces = ref<IcebergNamespace[]>([])
const namespacesLoading = ref(false)
const namespacesError = ref('')
const activeNamespace = ref<IcebergNamespace | null>(null)

const tables = ref<IcebergTable[]>([])
const tablesLoading = ref(false)
const tablesError = ref('')

const activeTable = ref<IcebergTable | null>(null)
const detail = ref<IcebergTableDetail | null>(null)
const detailLoading = ref(false)
const detailError = ref('')

const preview = ref<IcebergQueryResult | null>(null)
const previewLoading = ref(false)
const previewError = ref('')

const mode = ref<'browse' | 'sql'>('browse')
const sqlWarehouseKey = ref('')
const sqlWarehouse = computed(
  () => warehouses.value.find(w => w.Key === sqlWarehouseKey.value) ?? null,
)
const sqlText = ref('')
const sqlResult = ref<IcebergQueryResult | null>(null)
const sqlLoading = ref(false)
const sqlError = ref('')

const previewColumns = computed(() => {
  if (preview.value && preview.value.Columns.length > 0) return preview.value.Columns
  return detail.value?.Columns.map(c => c.Name) ?? []
})

function quoteIdent(s: string): string {
  return '"' + s.replace(/"/g, '""') + '"'
}

function tableQuery(wh: IcebergWarehouse, ns: IcebergNamespace, table: string): string {
  const parts = [quoteIdent(wh.Alias), ...ns.Parts.map(quoteIdent), quoteIdent(table)]
  return 'SELECT * FROM ' + parts.join('.') + ' LIMIT 100'
}

function clearTableSelection() {
  activeTable.value = null
  detail.value = null
  detailError.value = ''
  preview.value = null
  previewError.value = ''
}

async function loadWarehouses() {
  warehousesLoading.value = true
  warehousesError.value = ''
  try {
    const list = await api.icebergListWarehouses(props.tab.account)
    warehouses.value = list
    if (list.length === 0) {
      selectedKey.value = ''
      return
    }
    const keep = list.find(w => w.Key === selectedKey.value)
    await selectWarehouse(keep ?? list[0])
  } catch (e) {
    warehousesError.value = errText(e)
  } finally {
    warehousesLoading.value = false
  }
}

async function selectWarehouse(w: IcebergWarehouse) {
  selectedKey.value = w.Key
  namespaces.value = []
  activeNamespace.value = null
  tables.value = []
  clearTableSelection()
  await loadNamespaces(w)
}

async function loadNamespaces(w: IcebergWarehouse) {
  namespacesLoading.value = true
  namespacesError.value = ''
  try {
    const list = await api.icebergListNamespaces(props.tab.account, w.Key)
    namespaces.value = list
    if (list.length === 0) {
      activeNamespace.value = null
      tables.value = []
      return
    }
    const keep = list.find(n => n.Name === activeNamespace.value?.Name)
    await selectNamespace(keep ?? list[0])
  } catch (e) {
    namespacesError.value = errText(e)
  } finally {
    namespacesLoading.value = false
  }
}

async function selectNamespace(ns: IcebergNamespace) {
  activeNamespace.value = ns
  tables.value = []
  clearTableSelection()
  const wh = selectedWarehouse.value
  if (!wh) return
  tablesLoading.value = true
  tablesError.value = ''
  try {
    tables.value = await api.icebergListTables(props.tab.account, wh.Key, ns.Parts)
  } catch (e) {
    tablesError.value = errText(e)
  } finally {
    tablesLoading.value = false
  }
}

async function openTable(t: IcebergTable) {
  const wh = selectedWarehouse.value
  if (!wh) return
  activeTable.value = t
  detail.value = null
  detailError.value = ''
  preview.value = null
  previewError.value = ''
  detailLoading.value = true
  previewLoading.value = true
  try {
    const d = await api.icebergGetTable(props.tab.account, wh.Key, t.Namespace, t.Name)
    detail.value = d
  } catch (e) {
    detailError.value = errText(e)
  } finally {
    detailLoading.value = false
  }
  try {
    preview.value = await api.icebergPreviewTable(props.tab.account, wh.Key, t.Namespace, t.Name, 200)
  } catch (e) {
    previewError.value = errText(e)
  } finally {
    previewLoading.value = false
  }
}

function openInSql(t: IcebergTable) {
  const wh = selectedWarehouse.value
  if (!wh) return
  sqlWarehouseKey.value = wh.Key
  sqlText.value = tableQuery(wh, activeNamespace.value ?? { Parts: t.Namespace, Name: t.NamespaceName }, t.Name)
  sqlResult.value = null
  sqlError.value = ''
  mode.value = 'sql'
}

function showSqlConsole() {
  if (!sqlWarehouseKey.value) {
    sqlWarehouseKey.value = selectedKey.value || warehouses.value[0]?.Key || ''
  }
  if (!sqlText.value.trim()) {
    sqlText.value = 'SELECT 1 AS ok'
  }
  mode.value = 'sql'
}


async function runSQL() {
  if (!sqlText.value.trim() || sqlLoading.value) return
  if (!sqlWarehouseKey.value) {
    sqlError.value = '请先选择要查询的 warehouse'
    return
  }
  sqlLoading.value = true
  sqlError.value = ''
  try {
    sqlResult.value = await api.icebergRunSQL(props.tab.account, sqlWarehouseKey.value, sqlText.value, 1000)
  } catch (e) {
    sqlError.value = errText(e)
    sqlResult.value = null
  } finally {
    sqlLoading.value = false
  }
}

function onSqlKeydown(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
    e.preventDefault()
    void runSQL()
  }
}

function cell(v: string | null | undefined): string {
  return v === null || v === undefined ? '' : v
}

onMounted(() => {
  void loadWarehouses()
})
</script>

<template>
  <div class="iceberg-view">
    <div class="browser-toolbar">
      <span class="faint">{{ tab.account.Name }} · Iceberg / Lakekeeper</span>
      <button class="btn btn-sm" :class="{ 'btn-primary': mode === 'browse' }" @click="mode = 'browse'">数据集</button>
      <button class="btn btn-sm" :class="{ 'btn-primary': mode === 'sql' }" @click="showSqlConsole">SQL 查询</button>
      <button class="btn btn-sm" :disabled="warehousesLoading" @click="loadWarehouses">刷新</button>
      <span v-if="warehousesLoading" class="busy-text">正在加载 warehouse…</span>
    </div>

    <p v-if="warehousesError" class="error-text center-hint">{{ warehousesError }}</p>

    <div v-else class="iceberg-body">
      <!-- 左栏：warehouse 列表 -->
      <aside class="iceberg-warehouses">
        <div class="iceberg-pane-head">
          <span>Warehouse</span>
          <span class="badge">{{ warehouses.length }}</span>
        </div>
        <div class="iceberg-wh-scroll">
          <div
            v-for="w in warehouses"
            :key="w.Key"
            class="iceberg-wh-item"
            :class="{ active: w.Key === selectedKey }"
            :title="w.Key"
            @click="selectWarehouse(w)"
          >
            <div class="iceberg-wh-name">{{ w.Name }}</div>
            <div class="faint iceberg-wh-meta">{{ w.ProjectName || w.ProjectID }} · SQL 别名 {{ w.Alias }}</div>
          </div>
          <p v-if="!warehousesLoading && warehouses.length === 0" class="faint center-hint">
            没有可访问的 warehouse
          </p>
        </div>
      </aside>

      <!-- 数据集浏览 -->
      <section v-if="mode === 'browse'" class="iceberg-main">
        <template v-if="selectedWarehouse">
          <div class="iceberg-ns-bar">
            <span class="faint">Namespace</span>
            <span v-if="namespacesLoading" class="busy-text">加载中…</span>
            <span v-else-if="namespacesError" class="error-text">{{ namespacesError }}</span>
            <template v-else>
              <button
                v-for="ns in namespaces"
                :key="ns.Name"
                class="rws-section-btn"
                :class="{ active: activeNamespace?.Name === ns.Name }"
                @click="selectNamespace(ns)"
              >
                {{ ns.Name }}
              </button>
              <span v-if="namespaces.length === 0" class="faint">暂无 namespace</span>
            </template>
          </div>

          <div class="iceberg-datasets-layout" :class="{ 'has-detail': activeTable }">
            <div class="iceberg-table-list">
              <table class="rws-table">
                <thead>
                  <tr>
                    <th>数据集</th>
                    <th>Namespace</th>
                    <th></th>
                  </tr>
                </thead>
                <tbody>
                  <tr
                    v-for="t in tables"
                    :key="t.NamespaceName + '.' + t.Name"
                    class="rws-row"
                    :class="{ 'rws-row-active': activeTable?.Name === t.Name && activeTable?.NamespaceName === t.NamespaceName }"
                    @click="openTable(t)"
                  >
                    <td><strong>{{ t.Name }}</strong></td>
                    <td class="rws-oid">{{ t.NamespaceName }}</td>
                    <td>
                      <button class="btn btn-sm" @click.stop="openInSql(t)">SQL</button>
                    </td>
                  </tr>
                </tbody>
              </table>
              <p v-if="tablesLoading" class="faint center-hint">加载数据集…</p>
              <p v-else-if="tablesError" class="error-text center-hint">{{ tablesError }}</p>
              <p v-else-if="tables.length === 0" class="faint center-hint">该 namespace 下暂无数据集</p>
            </div>

            <div v-if="activeTable" class="iceberg-detail">
              <div class="iceberg-detail-head">
                <strong>{{ activeTable.NamespaceName }}.{{ activeTable.Name }}</strong>
                <span class="faint">SQL 别名 {{ selectedWarehouse.Alias }}</span>
                <button class="btn btn-sm" @click="openInSql(activeTable)">在 SQL 中查询</button>
              </div>

              <div v-if="detailLoading" class="faint">加载字段定义…</div>
              <p v-else-if="detailError" class="error-text">{{ detailError }}</p>
              <div v-else-if="detail && detail.Columns.length" class="iceberg-fields">
                <table class="rws-table">
                  <thead>
                    <tr><th>字段</th><th>类型</th><th>必填</th></tr>
                  </thead>
                  <tbody>
                    <tr v-for="c in detail.Columns" :key="c.ID">
                      <td>{{ c.Name }}</td>
                      <td class="rws-oid">{{ c.Type }}</td>
                      <td>{{ c.Required ? '是' : '' }}</td>
                    </tr>
                  </tbody>
                </table>
              </div>

              <div class="iceberg-preview-head">
                <span class="faint">数据预览（前 200 行）</span>
                <span v-if="preview" class="faint">
                  {{ preview.Rows.length }} 行 · {{ preview.ElapsedMs }} ms
                </span>
                <span v-if="previewLoading" class="busy-text">DuckDB 查询中…</span>
              </div>
              <p v-if="previewError" class="error-text">{{ previewError }}</p>
              <div v-else-if="preview" class="rws-csv-scroll">
                <table class="rws-table rws-csv-table">
                  <thead>
                    <tr><th v-for="h in previewColumns" :key="h">{{ h }}</th></tr>
                  </thead>
                  <tbody>
                    <tr v-for="(row, ri) in preview.Rows" :key="ri" class="rws-row">
                      <td v-for="(v, ci) in row" :key="ci">{{ cell(v) }}</td>
                    </tr>
                  </tbody>
                </table>
                <p v-if="preview.Rows.length === 0" class="faint center-hint">暂无数据</p>
              </div>
            </div>
          </div>
        </template>
        <p v-else-if="!warehousesLoading" class="faint center-hint">请选择左侧 warehouse</p>
      </section>

      <!-- SQL 查询 -->
      <section v-else class="iceberg-sql">
        <div class="iceberg-sql-editor">
          <div class="iceberg-aliases">
            <span class="faint">查询 warehouse：</span>
            <select v-model="sqlWarehouseKey" class="input iceberg-sql-select">
              <option v-for="w in warehouses" :key="w.Key" :value="w.Key">
                {{ w.Name }}（别名 {{ w.Alias }}）
              </option>
            </select>
            <span v-if="sqlWarehouse" class="faint">
              表引用：<code>{{ sqlWarehouse.Alias }}.namespace.table</code> · Ctrl+Enter 运行
            </span>
          </div>
          <textarea
            v-model="sqlText"
            class="input iceberg-sql-text"
            spellcheck="false"
            placeholder="例如：SELECT * FROM alias.namespace.table LIMIT 100"
            @keydown="onSqlKeydown"
          ></textarea>
          <div class="iceberg-sql-actions">
            <button class="btn btn-primary btn-sm" :disabled="sqlLoading" @click="runSQL">
              {{ sqlLoading ? '执行中…' : '运行' }}
            </button>
            <span v-if="sqlResult" class="faint">
              {{ sqlResult.Rows.length }} 行{{ sqlResult.Truncated ? '（已截断）' : '' }} · {{ sqlResult.ElapsedMs }} ms
            </span>
          </div>
          <p v-if="sqlError" class="error-text">{{ sqlError }}</p>
        </div>

        <div v-if="sqlResult" class="rws-csv-scroll iceberg-sql-result">
          <table class="rws-table rws-csv-table">
            <thead>
              <tr><th v-for="h in sqlResult.Columns" :key="h">{{ h }}</th></tr>
            </thead>
            <tbody>
              <tr v-for="(row, ri) in sqlResult.Rows" :key="ri" class="rws-row">
                <td v-for="(v, ci) in row" :key="ci">{{ cell(v) }}</td>
              </tr>
            </tbody>
          </table>
          <p v-if="sqlResult.Rows.length === 0" class="faint center-hint">查询返回 0 行</p>
        </div>
      </section>
    </div>
  </div>
</template>
