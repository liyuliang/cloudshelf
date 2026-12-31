<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import Modal from '../Modal.vue'
import { api, errText, type Account } from '../../lib/api'

const props = defineProps<{ account: Account; bucket: string; objectKeys: string[] }>()
const emit = defineEmits<{ close: [] }>()

const minutes = ref(10)
const results = ref<{ key: string; url: string; error?: string }[]>([])
const error = ref('')
const busy = ref(false)
const copied = ref('')

const urlCount = computed(() => results.value.filter((r) => r.url).length)

async function regenerate() {
  busy.value = true
  error.value = ''
  copied.value = ''
  const mins = Math.max(1, Number(minutes.value) || 10)
  try {
    results.value = await Promise.all(
      props.objectKeys.map(async (key) => {
        try {
          return { key, url: await api.presignURL(props.account, props.bucket, key, mins) }
        } catch (e) {
          return { key, url: '', error: errText(e) }
        }
      }),
    )
  } catch (e) {
    error.value = errText(e)
  } finally {
    busy.value = false
  }
}

watch(minutes, () => void regenerate())
onMounted(() => void regenerate())

async function copyOne(key: string, url: string) {
  if (!url) return
  await api.copyText(url)
  copied.value = `已复制：${key}`
}

async function copyAll() {
  const urls = results.value.map((r) => r.url).filter(Boolean)
  if (urls.length === 0) return
  await api.copyText(urls.join('\n'))
  copied.value = `已复制 ${urls.length} 条 URL`
}
</script>

<template>
  <Modal title="预签名 Web URL" width="620px" @close="emit('close')">
    <div class="form-row">
      <label>有效期（分钟）</label>
      <input v-model.number="minutes" class="input" type="number" min="1" />
    </div>
    <p v-if="error" class="error-text">{{ error }}</p>
    <div class="presign-list">
      <div v-for="r in results" :key="r.key" class="presign-item">
        <div class="presign-key-row">
          <span class="presign-key mono" :title="r.key">{{ r.key }}</span>
          <button class="btn btn-ghost btn-sm" :disabled="!r.url" @click="copyOne(r.key, r.url)">
            复制
          </button>
        </div>
        <textarea class="input mono presign-url" rows="2" readonly :value="r.url || r.error || '生成中…'" />
      </div>
      <p v-if="busy && results.length === 0" class="faint">生成中…</p>
    </div>
    <p v-if="copied" class="success-text">{{ copied }}</p>
    <div class="dialog-actions">
      <button v-if="results.length > 1" class="btn" :disabled="urlCount === 0" @click="copyAll">
        复制全部（{{ urlCount }}）
      </button>
      <button class="btn btn-primary" @click="emit('close')">关闭</button>
    </div>
  </Modal>
</template>

<style scoped>
.presign-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-height: 360px;
  overflow: auto;
}
.presign-item {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.presign-key-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.presign-key {
  font-size: 11px;
  color: var(--text-dim);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.presign-url {
  font-size: 11px;
  resize: none;
}
.btn-sm {
  padding: 3px 9px;
  font-size: 11px;
}
</style>
