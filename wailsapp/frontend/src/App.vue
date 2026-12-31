<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import MenuBar from './components/MenuBar.vue'
import AccountList from './components/AccountList.vue'
import UnlockGate from './components/UnlockGate.vue'
import TabWorkspace from './components/TabWorkspace.vue'
import TransferBar from './components/TransferBar.vue'
import LogPanel from './components/LogPanel.vue'
import LANSharePanel from './components/LANSharePanel.vue'
import AccountEditDialog from './components/dialogs/AccountEditDialog.vue'
import ProxyDialog from './components/dialogs/ProxyDialog.vue'
import SimpleDialogs from './components/dialogs/SimpleDialogs.vue'
import UpdateDialog from './components/dialogs/UpdateDialog.vue'
import Modal from './components/Modal.vue'
import { useSession } from './stores/session'
import { useBrowser } from './stores/browser'
import { api, errText, type Account, type ReleaseInfo, type ShareSession } from './lib/api'
import { EventsOn, OnFileDrop, OnFileDropOff } from '../wailsjs/runtime/runtime'

type Dialog = 'account-edit' | 'proxy' | 'change-pw' | 'change-db' | 'export' | 'import' | null
type Kind = 'change-pw' | 'change-db' | 'export' | 'import'

const session = useSession()
const browser = useBrowser()
const dialog = ref<Dialog>(null)
const editTarget = ref<Account | null>(null)
const selected = ref<Account | null>(null)
const toast = ref('')
let toastTimer: number | undefined

const simpleKind = computed<Kind | null>(() => {
  const d = dialog.value
  return d === 'change-pw' || d === 'change-db' || d === 'export' || d === 'import'
    ? (d as Kind)
    : null
})

const confirmState = ref<{
  message: string
  yes: () => void
  title?: string
  yesLabel?: string
} | null>(null)
const lanPanelOpen = ref(false)
const updateOpen = ref(false)
const updateChecking = ref(false)
const updateInfo = ref<ReleaseInfo | null>(null)
let offUpdateAvailable: (() => void) | undefined
let offAppReset: (() => void) | undefined

const AUTO_LOCK_MS = 10 * 60 * 1000
const ACTIVITY_EVENTS = ['mousemove', 'mousedown', 'keydown', 'wheel', 'touchstart'] as const
let idleTimer: number | undefined
let lastActivityReset = 0

function clearIdleTimer() {
  if (idleTimer !== undefined) {
    window.clearTimeout(idleTimer)
    idleTimer = undefined
  }
}

async function autoLock() {
  clearIdleTimer()
  if (!session.unlocked) return
  dialog.value = null
  confirmState.value = null
  editTarget.value = null
  selected.value = null
  // 只锁定账号库并回到主密码界面，不关闭后台局域网分享服务（lanServer）
  await session.lock()
  notify('超过 10 分钟未操作，已自动锁定')
}

function resetIdleTimer(force = false) {
  if (!session.unlocked) {
    clearIdleTimer()
    return
  }
  const now = Date.now()
  if (!force && now - lastActivityReset < 1000) return
  lastActivityReset = now
  clearIdleTimer()
  idleTimer = window.setTimeout(() => {
    void autoLock()
  }, AUTO_LOCK_MS)
}

function onUserActivity() {
  resetIdleTimer(false)
}

watch(
  () => session.unlocked,
  (unlocked) => {
    if (unlocked) {
      resetIdleTimer(true)
    } else {
      clearIdleTimer()
    }
  },
)

function resetAppState() {
  clearIdleTimer()
  dialog.value = null
  confirmState.value = null
  editTarget.value = null
  selected.value = null
  lanPanelOpen.value = false
  updateOpen.value = false
  toast.value = ''
  browser.closeAll()
  session.resetLocal()
}

onMounted(() => {
  void session.init()
  OnFileDrop((_x, _y, paths) => {
    void openLocalFilePaths(paths)
  }, false)
  offUpdateAvailable = EventsOn('update:available', (info: ReleaseInfo) => {
    updateInfo.value = info
    updateChecking.value = false
    updateOpen.value = true
  })
  offAppReset = EventsOn('app:reset', () => {
    resetAppState()
  })
  for (const ev of ACTIVITY_EVENTS) {
    window.addEventListener(ev, onUserActivity, { passive: true })
  }
})

onUnmounted(() => {
  OnFileDropOff()
  offUpdateAvailable?.()
  offAppReset?.()
  clearIdleTimer()
  for (const ev of ACTIVITY_EVENTS) {
    window.removeEventListener(ev, onUserActivity)
  }
})

function notify(msg: string) {
  toast.value = msg
  if (toastTimer) window.clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => (toast.value = ''), 3500)
}

async function handleMenu(name: string) {
  switch (name) {
    case 'new-account':
      editTarget.value = null
      dialog.value = 'account-edit'
      break
    case 'edit-account':
      if (!selected.value) return notify('请先选择一个账号')
      editTarget.value = selected.value
      dialog.value = 'account-edit'
      break
    case 'delete-account':
      askDelete()
      break
    case 'test-account':
      await testSelected()
      break
    case 'export':
      dialog.value = 'export'
      break
    case 'import':
      dialog.value = 'import'
      break
    case 'lock':
      await session.lock()
      selected.value = null
      notify('已加锁')
      break
    case 'change-pw':
      dialog.value = 'change-pw'
      break
    case 'change-db':
      dialog.value = 'change-db'
      break
    case 'proxy':
      dialog.value = 'proxy'
      break
    case 'open-account':
      if (selected.value) browser.openAccount(selected.value)
      break
    case 'load-share':
      void loadShareFromMenu()
      break
    case 'open-local-file':
      void openLocalFileFromMenu()
      break
    case 'remove-local':
      askRemoveLocal()
      break
    case 'lan-shares':
      lanPanelOpen.value = !lanPanelOpen.value
      break
    case 'check-update':
      void checkUpdateManual()
      break
    default:
      break
  }
}

async function checkUpdateManual() {
  updateOpen.value = true
  updateChecking.value = true
  try {
    updateInfo.value = await api.checkForUpdate()
  } catch (e) {
    updateOpen.value = false
    notify('检查更新失败：' + errText(e))
  } finally {
    updateChecking.value = false
  }
}

// 从菜单加载分享配置
async function loadShareFromMenu() {
  try {
    const path = await api.pickFile('选择分享配置文件（.cloudshelf，兼容旧版 .s3share）')
    if (!path) return
    const b64 = await api.readFileB64(path)
    const needPw = await api.needSharePassword(b64)
    if (needPw) {
      // 需要口令：简单用 prompt（后续可改为 Modal）
      const pw = window.prompt('请输入分享口令')
      if (!pw) return
      const sess = await api.openShareFile(b64, pw)
      openShareTab(sess)
    } else {
      const sess = await api.openShareFile(b64, '')
      openShareTab(sess)
    }
  } catch (e) {
    notify(errText(e))
  }
}

// ---- 本地文件（Parquet/CSV 预览、Markdown 编辑）----

async function openLocalFilePaths(paths: string[]) {
  if (!session.unlocked) {
    notify('请先解锁账号库再打开本地文件')
    return
  }
  const localFiles = paths.filter((p) => /\.(parquet|csv|md|markdown)$/i.test(p))
  if (localFiles.length === 0) {
    if (paths.length) notify('仅支持拖入 .parquet / .csv / .md / .markdown 文件')
    return
  }
  let last: Account | null = null
  for (const p of localFiles) {
    try {
      last = await api.openLocalFile(p)
    } catch (e) {
      notify('打开失败：' + errText(e))
    }
  }
  if (!last) return
  const opened: Account = last
  try {
    await session.reloadAccounts()
  } catch (e) {
    notify(errText(e))
  }
  const acc = session.accounts.find((a) => a.ID === opened.ID) ?? opened
  selected.value = acc
  browser.openAccount(acc)
  notify(localFiles.length > 1 ? `已打开 ${localFiles.length} 个本地文件` : `已打开 ${acc.Name}`)
}

async function openLocalFileFromMenu() {
  try {
    const path = await api.pickFileFiltered(
      '选择本地文件 (Parquet / CSV / Markdown)',
      '支持的文件 (*.parquet;*.csv;*.md;*.markdown)',
      '*.parquet;*.csv;*.md;*.markdown',
    )
    if (!path) return
    await openLocalFilePaths([path])
  } catch (e) {
    notify(errText(e))
  }
}

function askRemoveLocal() {
  const acc = selected.value
  if (!acc || acc.Provider !== 'local') return
  confirmState.value = {
    title: '移除本地文件',
    yesLabel: '移除',
    message: `移除本地文件「${acc.Name}」？仅从列表移除，不会删除磁盘上的文件。`,
    yes: async () => {
      confirmState.value = null
      try {
        await api.removeLocalFile(acc.ID)
        browser.closeAccount(acc.ID)
        await session.reloadAccounts()
        selected.value = null
        notify('已移除')
      } catch (e) {
        notify(errText(e))
      }
    },
  }
}

function openShareTab(sess: ShareSession) {
  if (sess.Expired) {
    notify(`该分享的有效期已于 ${sess.ExpiresAt} 结束，无法使用。`)
    return
  }
  browser.openShareSession(sess)
}

// 从解锁界面加载的分享（未解锁账号库也可用）
function onShareLoaded(sess: ShareSession) {
  // 标记为分享模式（不需要解锁也能浏览）
  session.unlocked = true
  browser.openShareSession(sess)
}

function handleAccountAction(name: string, acc: Account | null) {
  if (acc) selected.value = acc
  void handleMenu(name)
}

function askDelete() {
  const acc = selected.value
  if (!acc) return notify('请先选择一个账号')
  confirmState.value = {
    message: `确定删除账号「${acc.Name}」吗？此操作不可撤销。`,
    yes: async () => {
      confirmState.value = null
      try {
        await api.deleteAccount(acc.ID)
        await session.reloadAccounts()
        selected.value = null
        notify('账号已删除')
      } catch (e) {
        notify(errText(e))
      }
    },
  }
}

async function testSelected() {
  const acc = selected.value
  if (!acc) return notify('请先选择一个账号')
  notify('正在测试连接…')
  try {
    await api.testAccount(acc)
    notify('连接成功')
  } catch (e) {
    notify('连接失败：' + errText(e))
  }
}

async function onSaved() {
  dialog.value = null
  try {
    await session.reloadAccounts()
  } catch (e) {
    notify(errText(e))
  }
  notify('账号已保存')
}

async function onChanged() {
  await session.reloadAccounts()
}

async function onRelock() {
  selected.value = null
  await session.lock()
  notify('存储位置已修改，请重新输入主密码解锁')
}
</script>

<template>
  <div class="shell">
    <MenuBar v-if="session.unlocked" @action="handleMenu" />

    <UnlockGate
      v-if="!session.unlocked"
      @open-proxy="dialog = 'proxy'"
      @check-update="checkUpdateManual"
      @share-loaded="onShareLoaded"
    />

    <div v-else class="body-row">
      <AccountList
        @action="handleAccountAction"
        @select="(acc) => (selected = acc)"
      />
      <main class="content">
        <TabWorkspace />
      </main>
    </div>

    <TransferBar />
    <LANSharePanel v-if="session.unlocked && lanPanelOpen" @notify="notify" />
    <LogPanel />

    <AccountEditDialog
      v-if="dialog === 'account-edit'"
      :account="editTarget"
      @close="dialog = null"
      @saved="onSaved"
    />
    <ProxyDialog v-if="dialog === 'proxy'" @close="dialog = null" />
    <SimpleDialogs
      v-if="simpleKind"
      :kind="simpleKind"
      @close="dialog = null"
      @changed="onChanged"
      @relock="onRelock"
    />
    <UpdateDialog
      v-if="updateOpen"
      :info="updateInfo"
      :checking="updateChecking"
      @close="updateOpen = false"
      @notify="notify"
    />

    <Modal
      v-if="confirmState"
      :title="confirmState.title ?? '确认删除'"
      width="360px"
      @close="confirmState = null"
    >
      <p>{{ confirmState.message }}</p>
      <div class="dialog-actions">
        <button class="btn" @click="confirmState = null">取消</button>
        <button class="btn btn-danger" @click="confirmState?.yes()">
          {{ confirmState.yesLabel ?? '删除' }}
        </button>
      </div>
    </Modal>

    <div v-if="toast" class="toast">{{ toast }}</div>
  </div>
</template>
