<template>
  <div class="min-w-0 space-y-3 border-t border-gray-200 pt-4 dark:border-dark-700">
    <p class="text-sm text-gray-600 dark:text-gray-300">仅授权本人或有权管理的账号。确认添加后，账号将按上方配置用于 API 调用。请勿向他人转发回调链接。</p>
    <button v-if="!task" type="button" class="btn btn-primary" data-testid="oauth-start" :disabled="disabled || busy" @click="begin">
      <Icon :name="busy ? 'refresh' : 'link'" size="sm" :class="{ 'animate-spin': busy }" />{{ busy ? '正在生成' : '生成授权链接' }}
    </button>
    <template v-else>
      <div>
        <label for="workbench-auth-url" class="input-label">OAuth 授权链接</label>
        <div class="flex min-w-0 flex-wrap gap-2">
          <input id="workbench-auth-url" :value="task.auth_url" readonly class="input min-w-0 flex-1 basis-48 font-mono text-xs" autocomplete="off" />
          <button type="button" class="btn btn-secondary" title="复制授权链接" aria-label="复制授权链接" @click="copyToClipboard(task.auth_url)">
            <Icon :name="copied ? 'check' : 'copy'" size="sm" />
          </button>
          <a class="btn btn-primary" data-testid="oauth-open" :href="task.auth_url" target="_blank" rel="noopener noreferrer">
            <Icon name="externalLink" size="sm" />打开授权页
          </a>
        </div>
      </div>
      <label class="block">
        <span class="input-label">回调链接</span>
        <textarea v-model="callback" data-testid="oauth-callback" class="input w-full resize-y font-mono text-sm" rows="3" maxlength="16384"
          :disabled="busy" autocomplete="off" autocapitalize="off" :spellcheck="false" placeholder="粘贴授权后地址栏中的完整 localhost 回调链接" @input="error = ''" />
      </label>
      <div class="flex flex-wrap justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="cancel">取消授权</button>
        <button type="button" data-testid="oauth-save" class="btn btn-primary" :disabled="busy || disabled || !callback.trim()" @click="complete">
          <Icon name="userPlus" size="sm" />{{ busy ? '正在处理' : '确认添加账号' }}
        </button>
      </div>
    </template>
    <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-300">{{ error }}</p>
    <p v-else-if="notice" role="status" class="text-sm text-emerald-700 dark:text-emerald-300">{{ notice }}</p>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { workbenchClient } from '@/api/admin/workbenchClient'
import type { BatchOAuthConfig, BatchOAuthTask } from '@/api/admin/openaiBatchOAuth'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{ grantId?: number; config: BatchOAuthConfig; disabled: boolean }>()
const emit = defineEmits<{ created: []; busy: [boolean] }>()
const client = workbenchClient(props.grantId)
const path = '/admin/openai/workbench/oauth'
interface AuthorizationLink { task_id: string; expires_at: string; auth_url: string }
const task = ref<AuthorizationLink>()
const { copied, copyToClipboard } = useClipboard()
const busy = ref(false)
const callback = ref('')
const error = ref('')
const notice = ref('')
let disposed = false
let expiry: ReturnType<typeof setTimeout> | undefined
watch(() => busy.value || !!task.value, value => emit('busy', value))

async function begin() {
  if (props.disabled || busy.value || task.value) return
  busy.value = true
  error.value = notice.value = ''
  try {
    const { data } = await client.post<AuthorizationLink>(path, props.config)
    if (disposed) { await client.delete(`${path}/${encodeURIComponent(data.task_id)}`); return }
    if (!data.auth_url?.startsWith('https://auth.openai.com/oauth/authorize?') || !data.task_id || !Number.isFinite(Date.parse(data.expires_at))) {
      error.value = '授权链接无效，请重新生成。'
      return
    }
    task.value = data
    expiry = setTimeout(() => { if (!busy.value) { reset(); error.value = '授权链接已过期，请重新生成。' } }, Math.max(0, Date.parse(data.expires_at) - Date.now()))
  } catch (e) { error.value = extractApiErrorMessage(e, '生成授权链接失败。') }
  finally { busy.value = false }
}

function reset() {
  clearTimeout(expiry)
  task.value = undefined
  callback.value = ''
  notice.value = ''
}

async function cancel() {
  if (!task.value || busy.value) return
  const id = task.value.task_id
  busy.value = true
  reset()
  error.value = ''
  try { await client.delete(`${path}/${encodeURIComponent(id)}`) }
  catch { error.value = '未确认撤销，原链接到期后将自动失效。' }
  finally { busy.value = false }
}

async function complete() {
  if (!task.value || busy.value || !callback.value.trim() || props.disabled) return
  busy.value = true
  error.value = ''
  try {
    const { data } = await client.post<BatchOAuthTask>(`${path}/${encodeURIComponent(task.value.task_id)}/complete`, { callback_url: callback.value.trim() }, { timeout: 70000 })
    reset()
    if (data.status !== 'completed') {
      error.value = data.reason === 'oauth_exchange_failed' ? '授权未完成，请重新生成链接。' : '未确认添加成功，请先核对账号列表。'
      return
    }
    notice.value = `${data.email} ${data.reason === 'account_already_exists' ? '已存在，未重复添加' : '已添加'}`
    emit('created')
  } catch (e) {
    const status = (e as { status?: number })?.status
    if (status === 400) {
      error.value = '回调链接无效或与本次授权不匹配，请检查完整地址。'
    } else if (status === 404 || status === 409 || status === 403) {
      reset()
      error.value = '授权失效或号池配置有变，请重新生成链接。'
    } else error.value = '未确认添加结果，请先核对账号列表。'
  }
  finally { busy.value = false }
}

onBeforeUnmount(() => { disposed = true; clearTimeout(expiry); void cancel() })
</script>
