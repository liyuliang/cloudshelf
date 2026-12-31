<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useBrowser, type BrowserTab } from '../stores/browser'
import { api, errText, type S3Object, type TransferItem } from '../lib/api'
import { breadcrumbs, humanSize, iconFor, parentPrefix } from '../lib/path'
import Modal from './Modal.vue'
import PropertiesDialog from './dialogs/PropertiesDialog.vue'
import PresignDialog from './dialogs/PresignDialog.vue'
import CreateShareDialog from './dialogs/CreateShareDialog.vue'
import LANShareDialog from './dialogs/LANShareDialog.vue'

const props = defineProps<{ tab: BrowserTab }>()
const browser = useBrowser()

const searchText = ref('')
const selectedKey = ref<string | null>(null)
const checked = ref<Record<string, boolean>>({})
const properties = ref<{ title: string; rows: [string, string][] } | null>(null)
const presignTarget = ref<string[] | null>(null)
const shareDialog = ref(false)
const lanShareDialog = ref(false)
const folderDialog = ref(false)
const folderName = ref('')
const deleteStage = ref<0 | 1 | 2>(0)
const deleteTargets = ref<S3Object[]>([])
const busyText = ref('')
const notice = ref('')
const transferMode = ref<'copy' | 'move' | null>(null)
const dstPrefix = ref('')
const pickerDirs = ref<S3Object[]>([])
const pickerLoading = ref(false)
let searchTimer: number | undefined
let noticeTimer: number | undefined

const selectedObj = computed(() => props.tab.objects.find((o) => o.Key === selectedKey.value) ?? null)
const crumbs = computed(() => breadcrumbs(props.tab.prefix))
const checkedCount = computed(() => Object.values(checked.value).filter(Boolean).length)
const selectableFiles = computed(() => props.tab.objects.filter((o) => !o.IsDir))
const checkedFileList = computed(() => props.tab.objects.filter((o) => !o.IsDir && checked.value[o.Key]))
const checkedSize = computed(() => checkedFileList.value.reduce((sum, o) => sum + (o.Size || 0), 0))
const checkedPreview = computed(() =>
  checkedFileList.value.slice(0, 6).map((o) => o.Name.split('/').pop() || o.Name),
)
const deleteSize = computed(() => deleteTargets.value.reduce((sum, o) => sum + (o.Size || 0), 0))
const deletePreview = computed(() =>
  deleteTargets.value.slice(0, 6).map((o) => o.Name.split('/').pop() || o.Name),
)
const allChecked = computed(
  () => selectableFiles.value.length > 0 && selectableFiles.value.every((o) => !!checked.value[o.Key]),
)
const someChecked = computed(
  () => !allChecked.value && selectableFiles.value.some((o) => !!checked.value[o.Key]),
)

watch(
  () => props.tab.bucket,
  () => {
    searchText.value = ''
  },
)
watch(
  () => props.tab.objects,
  () => {
    selectedKey.value = null
    checked.value = {}
  },
)
onBeforeUnmount(() => {
  if (searchTimer) window.clearTimeout(searchTimer)
  if (noticeTimer) window.clearTimeout(noticeTimer)
})

function notify(msg: string) {
  notice.value = msg
  if (noticeTimer) window.clearTimeout(noticeTimer)
  noticeTimer = window.setTimeout(() => (notice.value = ''), 3500)
}

function onSearchInput() {
  if (searchTimer) window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => {
    if (!searchText.value.trim()) browser.clearSearch(props.tab)
    else void browser.doSearch(props.tab, searchText.value)
  }, 150)
}

function select(o: S3Object) {
  selectedKey.value = o.Key
  // 旧版行为：文件行左键点中即自动勾选
  if (!o.IsDir) checked.value[o.Key] = true
}

function toggleCheck(o: S3Object) {
  checked.value[o.Key] = !checked.value[o.Key]
  // 勾选即视为当前行，保证「Web URL / 删除」等按行操作有目标
  selectedKey.value = o.Key
}

function toggleAll() {
  if (allChecked.value) {
    checked.value = {}
    return
  }
  const next: Record<string, boolean> = {}
  for (const o of selectableFiles.value) next[o.Key] = true
  checked.value = next
}

function clearChecked() {
  checked.value = {}
}

function open(o: S3Object) {
  if (o.IsDir) void browser.navigate(props.tab, o.Key)
}

function goUp() {
  void browser.navigate(props.tab, parentPrefix(props.tab.prefix))
}

function goCrumb(prefix: string) {
  void browser.navigate(props.tab, prefix)
}

function showProps(o: S3Object) {
  const rows: [string, string][] = o.IsDir
    ? [['名称', o.Name], ['Key', o.Key], ['类型', '文件夹']]
    : [
        ['名称', o.Name],
        ['Key', o.Key],
        ['大小', humanSize(o.Size)],
        ['类型', o.Type],
        ['最后修改', o.LastModified],
      ]
  properties.value = { title: o.IsDir ? '文件夹属性' : '文件属性', rows }
}

function openPresign() {
  const files = checkedFiles()
  if (files.length > 0) {
    presignTarget.value = files.map((o) => o.Key)
    return
  }
  const o = selectedObj.value
  if (!o || o.IsDir) return notify('请先选择文件')
  presignTarget.value = [o.Key]
}

function askDelete() {
  // 优先删除已勾选的文件（支持多选）；未勾选时退回到当前选中的行（可删除文件夹）
  const files = checkedFiles()
  if (files.length > 0) {
    deleteTargets.value = files
    deleteStage.value = 1
    return
  }
  const o = selectedObj.value
  if (!o) return notify('请先勾选要删除的文件，或点击文件行后再删除')
  deleteTargets.value = [o]
  deleteStage.value = 1
}

async function confirmDelete() {
  const targets = deleteTargets.value
  if (targets.length === 0) return
  deleteStage.value = 0
  try {
    for (const [i, o] of targets.entries()) {
      busyText.value =
        targets.length > 1 ? `删除中… (${i + 1}/${targets.length})` : '删除中…'
      await api.deleteObject(props.tab.account, props.tab.bucket, o.Key)
    }
    deleteTargets.value = []
    await browser.navigate(props.tab, props.tab.prefix)
    notify(targets.length > 1 ? `已删除 ${targets.length} 项` : '已删除')
  } catch (e) {
    props.tab.error = errText(e)
  } finally {
    busyText.value = ''
  }
}

async function createFolder() {
  const name = folderName.value.trim()
  if (!name) return
  folderDialog.value = false
  folderName.value = ''
  busyText.value = '创建中…'
  try {
    await api.createFolder(props.tab.account, props.tab.bucket, props.tab.prefix, name)
    await browser.navigate(props.tab, props.tab.prefix)
    notify('文件夹已创建')
  } catch (e) {
    props.tab.error = errText(e)
  } finally {
    busyText.value = ''
  }
}

function makeTaskId(): string {
  return `t-${Date.now()}-${Math.random().toString(36).slice(2, 9)}`
}

function reportResult(res: { Success: number; Failed: number; Errors?: string[] }, verb: string) {
  notify(`${verb}完成：${res.Success} 成功${res.Failed ? `，${res.Failed} 失败` : ''}`)
  if (res.Errors && res.Errors.length) props.tab.error = res.Errors.join('；')
}

async function upload() {
  const paths = await api.pickMultipleFiles('选择要上传的文件（可多选）')
  if (!paths || paths.length === 0) return
  busyText.value = '上传中…'
  const items: TransferItem[] = paths.map((p) => {
    const name = p.split(/[\\/]/).pop() || p
    return { ID: makeTaskId(), Name: name, Key: '', LocalPath: p }
  })
  try {
    const res = await api.uploadFiles(props.tab.account, props.tab.bucket, props.tab.prefix, items)
    await browser.navigate(props.tab, props.tab.prefix)
    reportResult(res, '上传')
  } catch (e) {
    props.tab.error = errText(e)
  } finally {
    busyText.value = ''
  }
}

async function download() {
  const files = props.tab.objects.filter((o) => !o.IsDir && checked.value[o.Key])
  if (files.length === 0) return notify('请先勾选文件')
  const dir = await api.pickDirectory('选择下载目录')
  if (!dir) return
  busyText.value = files.length > 1 ? `下载中… (${files.length})` : '下载中…'
  const items: TransferItem[] = files.map((o) => {
    const name = o.Name.split('/').pop() || o.Name
    return { ID: makeTaskId(), Name: name, Key: o.Key, LocalPath: '' }
  })
  try {
    const res = await api.downloadFiles(props.tab.account, props.tab.bucket, dir, items)
    await api.revealInExplorer(dir.replace(/[\\/]$/, '') + '/' + items[0].Name)
    reportResult(res, '下载')
  } catch (e) {
    props.tab.error = errText(e)
  } finally {
    busyText.value = ''
  }
}

function checkedFiles(): S3Object[] {
  return checkedFileList.value
}

async function browsePicker(prefix: string) {
  const clean = prefix.replace(/^\/+/, '')
  const normalized = clean && !clean.endsWith('/') ? clean + '/' : clean
  dstPrefix.value = normalized
  pickerLoading.value = true
  try {
    const res = await api.listObjects(props.tab.account, props.tab.bucket, normalized)
    pickerDirs.value = (res.Items || []).filter((o) => o.IsDir)
  } catch (e) {
    notify('加载目录失败：' + errText(e))
  } finally {
    pickerLoading.value = false
  }
}

function openMoveCopy(mode: 'copy' | 'move') {
  if (checkedFiles().length === 0) return notify('请先勾选文件')
  transferMode.value = mode
  void browsePicker(props.tab.prefix)
}

async function confirmMoveCopy() {
  const mode = transferMode.value
  const files = checkedFiles()
  if (!mode || files.length === 0) return
  const target = dstPrefix.value.trim().replace(/^\/+/, '')
  const normalized = target && !target.endsWith('/') ? target + '/' : target
  transferMode.value = null
  const verb = mode === 'move' ? '移动' : '复制'
  busyText.value = `${verb}中…`
  try {
    const items: TransferItem[] = files.map((f) => {
      const name = f.Name.split('/').pop() || f.Name
      return { ID: makeTaskId(), Name: `[${verb}] ${name}`, Key: f.Key, LocalPath: '' }
    })
    const res =
      mode === 'move'
        ? await api.moveObjects(props.tab.account, props.tab.bucket, items, normalized)
        : await api.copyObjects(props.tab.account, props.tab.bucket, items, normalized)
    await browser.navigate(props.tab, props.tab.prefix)
    reportResult(res, verb)
  } catch (e) {
    props.tab.error = errText(e)
  } finally {
    busyText.value = ''
  }
}
</script>

<template>
  <div class="object-browser">
    <div class="browser-top">
      <div class="crumbs">
        <button class="crumb-link" @click="browser.loadBuckets(tab)">← Bucket 列表</button>
        <button class="crumb-link crumb-root" @click="goCrumb('')">{{ tab.bucket }}</button>
        <template v-for="c in crumbs" :key="c.prefix">
          <span class="crumb-sep">/</span>
          <button class="crumb-link" @click="goCrumb(c.prefix)">{{ c.label }}</button>
        </template>
      </div>
      <div class="search-row">
        <input
          v-model="searchText"
          class="input"
          placeholder="按名称前缀搜索，或粘贴完整路径自动进入该目录…"
          @input="onSearchInput"
        />
        <button
          v-if="searchText || tab.searchActive"
          class="btn btn-ghost"
          title="清空搜索"
          @click="searchText = ''; browser.clearSearch(tab)"
        >
          ✕
        </button>
      </div>
      <div v-if="tab.searchActive" class="search-status">
        服务端前缀搜索「{{ tab.searchKeyword }}」· 找到 {{ tab.objects.length }} 项
      </div>
    </div>

    <div class="table-wrap">
      <div class="obj-grid table-header">
        <span class="cell-main">
          <input
            class="row-check"
            type="checkbox"
            :checked="allChecked"
            :indeterminate.prop="someChecked"
            :disabled="selectableFiles.length === 0"
            title="全选 / 取消全选"
            @change="toggleAll"
          />
          <span>名称</span>
        </span>
        <span>大小</span><span>类型</span><span>修改时间</span>
      </div>
      <div class="table-scroll">
        <div v-if="tab.prefix !== ''" class="obj-grid table-row back-row" @dblclick="goUp">
          <span class="cell-main">⬆ 返回上一级</span><span></span><span></span><span></span>
        </div>

        <div
          v-for="o in tab.objects"
          :key="o.Key"
          class="obj-grid table-row"
          :class="{ active: selectedKey === o.Key }"
          @click="select(o)"
          @dblclick="open(o)"
          @contextmenu.prevent="showProps(o)"
        >
          <span class="cell-main">
            <input
              v-if="!o.IsDir"
              class="row-check"
              type="checkbox"
              :checked="!!checked[o.Key]"
              @click.stop
              @change="toggleCheck(o)"
            />
            <span v-else class="row-check-placeholder"></span>
            <span class="row-icon">{{ iconFor(o) }}</span>
            <span class="cell-name" :title="o.Name">{{ o.Name }}</span>
          </span>
          <span class="cell-meta">{{ o.IsDir ? '' : humanSize(o.Size) }}</span>
          <span class="cell-meta">{{ o.IsDir ? '文件夹' : o.Type }}</span>
          <span class="cell-meta">{{ o.LastModified || '' }}</span>
        </div>

        <p v-if="tab.loading" class="empty-hint faint">正在加载…</p>
        <p v-else-if="tab.objects.length === 0" class="empty-hint faint">该目录下没有条目</p>
      </div>
    </div>

    <div class="msg-area">
      <p v-if="tab.error" class="error-text">⚠ {{ tab.error }}</p>
      <p v-if="tab.truncated" class="truncate-hint">
        ⚠ 超过单页 1000 项上限，仅显示第一页；请用搜索按前缀查找。
      </p>
      <p v-if="notice" class="success-text">{{ notice }}</p>
    </div>

    <div v-if="checkedCount" class="selection-bar">
      <span>已选 {{ checkedCount }} 个文件 · {{ humanSize(checkedSize) }}</span>
      <span class="selection-names" :title="checkedPreview.join('、')">{{ checkedPreview.join('、') }}</span>
      <button class="btn btn-ghost btn-sm" @click="clearChecked">取消选择</button>
    </div>

    <div class="action-bar">
      <button class="btn" :disabled="tab.loading" @click="browser.refresh(tab)">刷新</button>
      <button class="btn" :disabled="!!busyText" @click="upload">上传</button>
      <button
        class="btn"
        :disabled="!!busyText || checkedCount === 0"
        :title="checkedCount === 0 ? '请先勾选要下载的文件' : ''"
        @click="download"
      >
        下载<span v-if="checkedCount"> ({{ checkedCount }})</span>
      </button>
      <button
        class="btn"
        :disabled="!!busyText || checkedCount === 0"
        :title="checkedCount === 0 ? '请先勾选文件' : ''"
        @click="openMoveCopy('copy')"
      >
        复制到…<span v-if="checkedCount"> ({{ checkedCount }})</span>
      </button>
      <button
        class="btn"
        :disabled="!!busyText || checkedCount === 0"
        :title="checkedCount === 0 ? '请先勾选文件' : ''"
        @click="openMoveCopy('move')"
      >
        移动到…<span v-if="checkedCount"> ({{ checkedCount }})</span>
      </button>
      <button
        class="btn btn-danger"
        :disabled="!!busyText || (checkedCount === 0 && !selectedObj)"
        :title="checkedCount === 0 && !selectedObj ? '请先勾选文件或选中一行' : ''"
        @click="askDelete"
      >
        删除<span v-if="checkedCount"> ({{ checkedCount }})</span>
      </button>
      <button
        class="btn"
        :disabled="!!busyText || (checkedCount === 0 && (!selectedObj || selectedObj.IsDir))"
        :title="checkedCount === 0 && (!selectedObj || selectedObj.IsDir) ? '请先勾选文件或选中单个文件' : ''"
        @click="openPresign"
      >
        Web URL<span v-if="checkedCount"> ({{ checkedCount }})</span>
      </button>
      <button class="btn" :disabled="!!busyText" @click="folderDialog = true">新建文件夹</button>
      <button class="btn" :disabled="!!busyText" @click="shareDialog = true">只读分享</button>
      <button class="btn" :disabled="!!busyText" @click="lanShareDialog = true">局域网分享</button>
      <div class="topbar-spacer"></div>
      <span v-if="busyText" class="busy-text">{{ busyText }}</span>
    </div>

    <PropertiesDialog
      v-if="properties"
      :title="properties.title"
      :rows="properties.rows"
      @close="properties = null"
    />
    <PresignDialog
      v-if="presignTarget"
      :account="tab.account"
      :bucket="tab.bucket"
      :object-keys="presignTarget"
      @close="presignTarget = null"
    />

    <Modal v-if="folderDialog" title="新建文件夹" width="360px" @close="folderDialog = false">
      <div class="form-row">
        <label>名称</label>
        <input v-model="folderName" class="input" placeholder="文件夹名" @keyup.enter="createFolder" />
      </div>
      <div class="dialog-actions">
        <button class="btn" @click="folderDialog = false">取消</button>
        <button class="btn btn-primary" @click="createFolder">创建</button>
      </div>
    </Modal>

    <Modal v-if="deleteStage === 1" title="删除确认" width="420px" @close="deleteStage = 0">
      <p v-if="deleteTargets.length === 1">删除「{{ deleteTargets[0].Name }}」？</p>
      <p v-else>删除已选 {{ deleteTargets.length }} 个文件（{{ humanSize(deleteSize) }}）？</p>
      <div v-if="deleteTargets.length > 1" class="selection-preview">
        <span v-for="n in deletePreview" :key="n">{{ n }}</span>
        <span v-if="deleteTargets.length > deletePreview.length">等共 {{ deleteTargets.length }} 项</span>
      </div>
      <div class="dialog-actions">
        <button class="btn" @click="deleteStage = 0">取消</button>
        <button class="btn btn-danger" @click="deleteStage = 2">继续</button>
      </div>
    </Modal>
    <Modal v-if="deleteStage === 2" title="再次确认" width="380px" @close="deleteStage = 0">
      <p>删除后不可恢复，确认继续？</p>
      <div class="dialog-actions">
        <button class="btn" @click="deleteStage = 0">取消</button>
        <button class="btn btn-danger" @click="confirmDelete">确认删除</button>
      </div>
    </Modal>

    <CreateShareDialog
      v-if="shareDialog"
      :account="tab.account"
      :bucket="tab.bucket"
      @close="shareDialog = false"
    />

    <LANShareDialog
      v-if="lanShareDialog"
      :account="tab.account"
      :bucket="tab.bucket"
      :prefix="tab.prefix"
      @close="lanShareDialog = false"
      @notify="notify"
    />

    <Modal
      v-if="transferMode"
      :title="transferMode === 'move' ? '移动到' : '复制到'"
      width="440px"
      @close="transferMode = null"
    >
      <p class="selection-summary">
        已选 {{ checkedCount }} 个文件 · {{ humanSize(checkedSize) }} · Bucket：{{ tab.bucket }}
      </p>
      <div class="selection-preview">
        <span v-for="n in checkedPreview" :key="n">{{ n }}</span>
        <span v-if="checkedCount > checkedPreview.length">等共 {{ checkedCount }} 项</span>
      </div>
      <div class="form-row">
        <label>目标路径</label>
        <input
          v-model="dstPrefix"
          class="input"
          placeholder="留空表示根目录，例如 archive/2026/"
          @keyup.enter="confirmMoveCopy"
        />
      </div>
      <div class="picker-box">
        <div class="picker-bar">
          <button class="btn btn-ghost" :disabled="pickerLoading" @click="browsePicker('')">/ 根目录</button>
          <button
            v-if="dstPrefix"
            class="btn btn-ghost"
            :disabled="pickerLoading"
            @click="browsePicker(parentPrefix(dstPrefix))"
          >
            ⬆ 上一级
          </button>
          <span v-if="pickerLoading" class="faint" style="margin-left: auto; font-size: 11px">加载中…</span>
        </div>
        <div class="picker-list">
          <div
            v-for="d in pickerDirs"
            :key="d.Key"
            class="picker-dir"
            @click="browsePicker(d.Key)"
          >
            <span>📁</span>
            <span>{{ d.Name }}</span>
          </div>
          <p v-if="!pickerLoading && pickerDirs.length === 0" class="faint" style="margin: 8px; font-size: 12px">
            当前目录下没有子文件夹
          </p>
        </div>
      </div>
      <div class="dialog-actions">
        <button class="btn" @click="transferMode = null">取消</button>
        <button class="btn btn-primary" @click="confirmMoveCopy">
          {{ transferMode === 'move' ? '确定移动' : '确定复制' }}
        </button>
      </div>
    </Modal>
  </div>
</template>
