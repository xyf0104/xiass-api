<template>
  <section class="min-w-0 border-t border-gray-200 pt-3 dark:border-dark-700">
    <button type="button" class="flex w-full items-center gap-2 py-1 text-left font-medium"
      :aria-expanded="open" :disabled="disabled || locked" @click="toggle">
      <Icon name="users" size="sm" />号池权限
      <span class="text-xs font-normal text-gray-500 dark:text-gray-400">查看账号 · XIASS 工作台</span>
      <Icon :name="open ? 'chevronUp' : 'chevronDown'" size="sm" class="ml-auto" />
    </button>
    <div v-if="open" class="mt-2 space-y-2">
      <p v-if="error" role="alert" class="text-red-600 dark:text-red-300">{{ error }}</p>
      <p v-if="loading" role="status">正在加载号池权限…</p>
      <button v-else-if="!ready" type="button" class="btn btn-secondary btn-sm" @click="load"><Icon name="refresh" size="sm" />重新加载</button>
      <fieldset v-else :disabled="disabled || locked" class="min-w-0 space-y-2">
        <div class="flex flex-wrap gap-2">
          <input v-model="keyword" type="search" class="input min-w-0 flex-1 basis-48" placeholder="搜索用户邮箱或用户名" aria-label="搜索用户邮箱或用户名" />
          <select v-model="scope" aria-label="查看范围" class="input min-w-0 flex-1 basis-48">
            <option disabled value="">选择查看范围</option>
            <option value="all">整个号池</option>
            <option v-for="g in groups" :key="g.id" :value="g.id">仅限分组：{{ g.name }}</option>
          </select>
          <button type="button" class="btn btn-primary" :disabled="!canGrant" @click="askGrant"><Icon name="userPlus" size="sm" />授权查看和管理</button>
        </div>
        <div v-if="keyword.trim()" class="max-h-36 overflow-y-auto">
          <p v-if="searching" class="py-1 text-xs">搜索中…</p>
          <p v-else-if="searchFailed" class="py-1 text-xs text-red-500">搜索失败，请重试</p>
          <p v-else-if="!users.length" class="py-1 text-xs">没有匹配的用户</p>
          <label v-for="user in users" :key="user.id" class="flex cursor-pointer items-center gap-2 py-1.5">
            <input v-model="selected" type="radio" name="pool-viewer" :value="user.id" />
            <span class="min-w-0 break-all">{{ user.email }} <span class="text-xs opacity-75">#{{ user.id }} {{ user.username }}</span></span>
          </label>
        </div>
        <p v-if="overlap" role="status" class="text-xs text-amber-700 dark:text-amber-300">已有相同或重叠的授权，请先撤销原范围。</p>
        <div v-if="viewers.length" class="max-h-48 divide-y divide-gray-200 overflow-y-auto dark:divide-dark-700">
          <div v-for="viewer in viewers" :key="viewer.id" class="flex flex-wrap items-center gap-2 py-1.5">
            <span class="min-w-0 flex-1 basis-40 break-all">{{ viewer.email }} <span class="text-xs opacity-75">#{{ viewer.user_id }}</span></span>
            <span class="max-w-full break-words text-xs">{{ scopeName(viewer) }}</span>
            <span v-if="viewer.group_id === null || viewer.group_name" class="text-xs text-primary-600 dark:text-primary-300">XIASS 工作台</span>
            <button class="btn btn-secondary btn-sm text-red-600 dark:text-red-300" type="button" @click="askRevoke(viewer)"><Icon name="x" size="sm" />撤销</button>
          </div>
        </div>
        <p v-else class="text-xs text-gray-500 dark:text-gray-400">暂无授权用户</p>
      </fieldset>
    </div>
    <ConfirmDialog :show="!!pending" :title="pending?.kind === 'grant' ? '授权号池和 XIASS 工作台' : '撤销号池权限'"
      :message="pending?.message || ''" :danger="pending?.kind === 'revoke'" confirm-text="确认" cancel-text="取消"
      @cancel="pending = null" @confirm="save" />
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { accountPoolsAPI, type AccountPool, type PoolViewer } from '@/api/admin/accountPools'
import { getAllIncludingInactive } from '@/api/admin/groups'
import { list as searchUsers } from '@/api/admin/users'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import type { AdminUser } from '@/types'

const props = defineProps<{ pool: AccountPool; disabled: boolean }>()
const emit = defineEmits<{ locked: [value: boolean] }>()
const open = ref(false)
const ready = ref(false)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const viewers = ref<PoolViewer[]>([])
const groups = ref<{ id: number; name: string }[]>([])
const keyword = ref('')
const users = ref<Pick<AdminUser, 'id' | 'email' | 'username' | 'role'>[]>([])
const searching = ref(false)
const searchFailed = ref(false)
const selected = ref<number | null>(null)
const selectedUser = computed(() => users.value.find(u => u.id === selected.value))
const scope = ref<number | 'all' | ''>('')
type Pending = { kind: 'grant'; message: string; user: number; group: number | null }
  | { kind: 'revoke'; message: string; id: number }
const pending = ref<Pending | null>(null)
const locked = computed(() => saving.value || !!pending.value)
watch(locked, value => emit('locked', value), { flush: 'sync' })
const overlap = computed(() => scope.value !== '' && viewers.value.some(v => v.user_id === selected.value &&
  (v.group_id === null || scope.value === 'all' || v.group_id === scope.value)))
const canGrant = computed(() => !!selectedUser.value && scope.value !== '' && !overlap.value && !searching.value)

function scopeName(v: PoolViewer) {
  return v.group_id === null ? '整个号池' : v.group_name || '分组已删除（授权失效）'
}

function toggle() {
  open.value = !open.value
  keyword.value = ''
  scope.value = ''
  if (open.value && !loading.value) void load()
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [list, options] = await Promise.all([accountPoolsAPI.viewers(props.pool.id), getAllIncludingInactive()])
    viewers.value = list
    groups.value = options
    ready.value = true
  } catch {
    ready.value = false
    error.value = '读取号池权限失败，请重试。'
  } finally { loading.value = false }
}

watch(keyword, (value, _, cleanup) => {
  selected.value = null
  users.value = []
  searchFailed.value = false
  searching.value = !!value.trim()
  if (!searching.value) return
  const ctrl = new AbortController()
  const timer = setTimeout(async () => {
    try {
      const result = await searchUsers(1, 15, { status: 'active', search: value.trim(), include_subscriptions: false }, { signal: ctrl.signal })
      if (!ctrl.signal.aborted) users.value = result.items.filter(u => (u.role === 'user' || u.role === 'workbench_admin') && u.status === 'active')
    } catch {
      if (!ctrl.signal.aborted) searchFailed.value = true
    } finally {
      if (!ctrl.signal.aborted) searching.value = false
    }
  }, 250)
  cleanup(() => { clearTimeout(timer); ctrl.abort() })
})

function askGrant() {
  const user = selectedUser.value
  const group = groups.value.find(g => g.id === scope.value)
  if (!user || !canGrant.value || (!group && scope.value !== 'all')) return
  const range = group ? `仅「${group.name}」分组内的成员` : '整个号池（含以后加入的账号）'
  pending.value = { kind: 'grant', user: user.id, group: group?.id ?? null,
    message: `允许 ${user.email} (#${user.id}) 查看「${props.pool.name}」的账号邮箱、状态和额度，并使用 XIASS 工作台添加、重新授权及删除符合条件的账号？范围：${range}。删除账号会影响其所属的所有分组。` }
}

function askRevoke(v: PoolViewer) {
  pending.value = { kind: 'revoke', id: v.id, message: `撤销 ${v.email} (#${v.user_id}) 对「${props.pool.name} · ${scopeName(v)}」的全部号池权限？` }
}

async function save() {
  const action = pending.value
  if (!action || saving.value) return
  saving.value = true
  pending.value = null
  try {
    if (action.kind === 'grant') await accountPoolsAPI.grantView(props.pool.id, action.user, action.group)
    else await accountPoolsAPI.revokeView(props.pool.id, action.id)
    keyword.value = ''
    scope.value = ''
    await load()
  } catch { error.value = '更新号池权限失败，请刷新后重试。' }
  finally { saving.value = false }
}
</script>
