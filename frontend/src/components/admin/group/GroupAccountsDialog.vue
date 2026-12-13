<template>
  <BaseDialog
    :show="show"
    :title="text('admin.groups.groupAccounts.title', '分组账号')"
    width="wide"
    @close="emit('close')"
  >
    <div v-if="group" class="space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2 rounded-md bg-gray-50 px-4 py-3 text-sm dark:bg-dark-700">
        <div class="flex min-w-0 items-center gap-2">
          <span class="truncate font-medium text-gray-900 dark:text-white">{{ group.name }}</span>
          <span class="shrink-0 text-gray-400 dark:text-gray-500">#{{ group.id }}</span>
        </div>
        <span class="text-gray-500 dark:text-gray-400">
          {{ text('admin.groups.groupAccounts.selected', '已选') }}
          <strong class="text-gray-900 dark:text-white">{{ selectedAccountIds.length }}</strong>
          {{ text('admin.groups.accountsUnit', '个账号') }}
          <span class="mx-1">·</span>
          {{ text('admin.groups.groupAccounts.schedulable', '当前可调度') }}
          <strong class="text-emerald-600 dark:text-emerald-400">{{ selectedSchedulableCount }}</strong>
        </span>
      </div>

      <div class="flex flex-col gap-3 sm:flex-row sm:items-center">
        <label class="relative min-w-0 flex-1">
          <Icon name="search" size="sm" class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-gray-400" />
          <input
            v-model="searchQuery"
            data-test="group-accounts-search"
            type="search"
            class="input w-full pl-9"
            :placeholder="text('admin.groups.groupAccounts.searchPlaceholder', '搜索账号名称或 ID...')"
            :disabled="loading || loadFailed || addingPool"
            @keydown.enter.prevent="applySearchNow"
          />
        </label>
        <label class="inline-flex shrink-0 cursor-pointer items-center gap-2 text-sm text-gray-600 dark:text-gray-300">
          <input
            ref="selectVisibleInput"
            data-test="group-accounts-select-visible"
            type="checkbox"
            class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-700"
            :checked="allVisibleSelected"
            :disabled="loading || saving || addingPool || visibleAccounts.length === 0"
            @change="toggleVisibleAccounts"
          />
          {{ text('admin.groups.groupAccounts.selectVisible', '全选当前列表') }}
        </label>
      </div>

      <div v-if="riskAccountIds.length > 0" class="flex items-start gap-2 rounded-md border border-amber-300 bg-amber-50 px-3 py-2.5 text-sm text-amber-800 dark:border-amber-800 dark:bg-amber-900/20 dark:text-amber-200" data-test="group-accounts-mixed-risk">
        <Icon name="exclamationCircle" size="sm" class="mt-0.5 shrink-0" />
        <span>{{ text('admin.groups.groupAccounts.mixedRisk', '这些账号可能让同一渠道混用不同平台。再次点击保存表示确认继续。') }}</span>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2">
        <label class="inline-flex items-center gap-2 text-sm text-gray-700 dark:text-gray-200">
          <input v-model="customOrder" type="checkbox" class="h-4 w-4 rounded text-primary-600" data-test="custom-order" :disabled="loading || saving || addingPool || !selectedAccountIds.length" />
          {{ text('admin.groups.groupAccounts.customOrder', '自定义本组调用顺序') }}
        </label>
        <Select
          v-if="pools.length"
          class="w-full sm:w-56"
          data-test="group-add-pool"
          :model-value="null"
          :options="poolOptions"
          :aria-label="addPoolLabel"
          :disabled="loading || saving || addingPool"
          @update:model-value="addPool"
        >
          <template #selected>
            <span class="inline-flex items-center gap-2 font-medium text-primary-700 dark:text-primary-300">
              <Icon :name="addingPool ? 'refresh' : 'plus'" :class="{ 'animate-spin': addingPool }" size="sm" />
              {{ addPoolLabel }}
            </span>
          </template>
        </Select>
      </div>
      <div v-if="loading" class="flex justify-center py-10">
        <Icon name="refresh" size="lg" class="animate-spin text-primary-500" />
      </div>
      <div v-else-if="loadFailed" class="flex items-center justify-center gap-2 py-10 text-sm text-gray-500 dark:text-gray-400">
        {{ text('admin.groups.groupAccounts.loadFailed', '加载账号失败') }}
        <button type="button" class="btn btn-secondary" data-test="group-accounts-retry" @click="loadDialogData">
          <Icon name="refresh" size="sm" class="mr-1.5" />{{ text('common.retry', '重试') }}
        </button>
      </div>
      <div v-else-if="visibleAccounts.length === 0" class="py-12 text-center text-sm text-gray-400 dark:text-gray-500">
        {{ searchQuery.trim() ? text('admin.groups.groupAccounts.noResults', '没有找到匹配账号') : text('admin.groups.groupAccounts.noAccounts', '没有可配置的账号') }}
      </div>
      <div v-else class="overflow-hidden rounded-md border border-gray-200 dark:border-dark-600">
        <div ref="accountScroller" class="max-h-[min(56vh,520px)] overflow-auto">
          <table class="block w-full text-sm sm:table sm:min-w-[560px]">
            <thead class="sticky top-0 z-[1] hidden bg-gray-50 dark:bg-dark-700 sm:table-header-group">
              <tr class="border-b border-gray-200 dark:border-dark-600">
                <th class="w-12 px-3 py-2 text-center">
                  <span class="sr-only">{{ text('common.select', '选择') }}</span>
                </th>
                <th v-if="customOrder" class="w-36 px-2 py-2 text-left text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ text('admin.groups.groupAccounts.callOrder', '调用顺序') }}
                </th>
                <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ text('admin.groups.groupAccounts.account', '账号') }}
                </th>
                <th class="px-3 py-2 text-left text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ text('admin.groups.groupAccounts.platform', '平台 / 类型') }}
                </th>
                <th class="px-3 py-2 text-right text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ text('admin.groups.groupAccounts.status', '可调度状态') }}
                </th>
              </tr>
            </thead>
            <component
              :is="bucket.members ? VueDraggable : 'tbody'"
              v-for="bucket in rowBuckets" :key="String(bucket.members)"
              v-bind="bucket.members ? { tag: 'tbody', modelValue: orderKeys, disabled: !dragEnabled, handle: '.group-order-handle', animation: 120, ghostClass: 'opacity-40' } : {}"
              class="block divide-y divide-gray-100 dark:divide-dark-600 sm:table-row-group"
              @update:model-value="applyDragOrder"
            >
              <tr
                v-for="account in bucket.rows"
                :key="account.id"
                class="grid grid-cols-[2.5rem_minmax(0,1fr)_auto] items-center py-1.5 transition-colors hover:bg-gray-50 dark:hover:bg-dark-700/50 sm:table-row sm:py-0"
                :class="bucket.members ? 'bg-primary-50/40 dark:bg-primary-900/10' : ''"
              >
                <td class="col-start-1 row-start-1 px-1 py-1 text-center sm:px-3 sm:py-2.5">
                  <button
                    v-if="'members' in account"
                    type="button"
                    class="inline-flex h-8 w-8 items-center justify-center rounded text-primary-600 hover:bg-primary-100 dark:text-primary-300 dark:hover:bg-dark-600"
                    :data-test="`pool-toggle-${-account.id}`"
                    :aria-expanded="expandedPool === account.id"
                    :aria-label="account.name + ': ' + text('admin.groups.groupAccounts.poolMembers', '号池成员')"
                    :title="text('admin.groups.groupAccounts.poolMembers', '号池成员')"
                    @click="expandedPool = expandedPool === account.id ? null : account.id"
                  >
                    <Icon :name="expandedPool === account.id ? 'chevronDown' : 'chevronRight'" size="sm" />
                  </button>
                  <input
                    v-else
                    type="checkbox"
                    :data-test="`group-account-${account.id}`"
                    :checked="isSelected(account.id)"
                    :disabled="saving || addingPool"
                    class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500 dark:bg-dark-700"
                    @change="toggleAccount(account.id)"
                  />
                </td>
                <td v-if="customOrder" class="col-start-3 row-start-1 px-1 sm:px-2">
                  <div v-if="bucket.members && !normalizedSearch" class="inline-flex items-center gap-0.5">
                    <button type="button" class="group-order-handle inline-flex h-8 w-7 touch-none items-center justify-center rounded text-gray-500 enabled:cursor-grab enabled:active:cursor-grabbing focus-visible:ring-2 disabled:opacity-30 dark:text-gray-400" :disabled="!dragEnabled" :data-test="'drag-' + account.id" :title="dragLabel" :aria-label="dragLabel + ': ' + account.name" @keydown.up.prevent="moveAccount(account.id, -1)" @keydown.down.prevent="moveAccount(account.id, 1)">
                      <Icon name="menu" size="sm" />
                    </button>
                    <span class="min-w-5 text-center text-xs font-semibold tabular-nums text-primary-700 dark:text-primary-300">{{ selectedRank.get(account.id)! + 1 }}</span>
                    <button v-for="step in ([-1, 1] as const)" :key="step" type="button" class="inline-flex h-8 w-8 items-center justify-center rounded hover:bg-gray-100 focus-visible:ring-2 disabled:opacity-30 dark:hover:bg-dark-600" :data-test="'order-' + account.id + '-' + (step < 0 ? 'up' : 'down')" :disabled="!dragEnabled || !canMove(account.id, step)" :title="moveLabel(step)" :aria-label="moveLabel(step) + ': ' + account.name" @click="moveAccount(account.id, step)">
                      <Icon :name="step < 0 ? 'chevronUp' : 'chevronDown'" size="sm" />
                    </button>
                  </div>
                  <span v-else-if="bucket.members" class="text-xs text-primary-700 dark:text-primary-300">{{ selectedRank.get(orderKey(account.id))! + 1 }}</span>
                </td>
                <td v-if="'members' in account" colspan="3" class="contents px-3 py-2.5 sm:table-cell" :data-test="`group-pool-${-account.id}`">
                  <div class="contents flex-wrap items-center gap-2 sm:flex">
                    <div class="col-start-2 row-start-1 flex min-w-0 flex-1 items-center gap-2" :class="dragEnabled ? 'group-order-handle cursor-grab active:cursor-grabbing' : ''">
                      <span class="inline-flex shrink-0 items-center gap-1 rounded bg-primary-100 px-1.5 py-1 text-xs font-medium text-primary-700 dark:bg-primary-900/50 dark:text-primary-300">
                        <Icon name="users" size="xs" />{{ text('admin.groups.groupAccounts.pool', '号池') }}
                      </span>
                      <strong class="truncate text-gray-900 dark:text-white" :title="account.name">{{ account.name }}</strong>
                    </div>
                    <div class="col-span-2 col-start-2 row-start-2 flex flex-wrap items-center gap-x-2 pr-1 sm:pr-0">
                      <span v-if="account.added" class="text-xs text-primary-700 dark:text-primary-300">{{ text('admin.groups.groupAccounts.poolAdded', '待加入本组') }} +{{ account.added }}</span>
                      <span class="whitespace-nowrap text-xs font-medium tabular-nums" :class="account.ready ? 'text-emerald-700 dark:text-emerald-300' : 'text-gray-500 dark:text-gray-400'">
                        {{ text('admin.groups.groupAccounts.ready', '可调度') }} {{ account.ready }} / {{ account.members.length }}
                      </span>
                      <button type="button" class="ml-auto rounded px-2 py-1.5 text-xs text-gray-600 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-dark-600" :data-test="`pool-split-${-account.id}`" :disabled="saving || addingPool" :title="text('admin.groups.groupAccounts.splitHint', '保留组内账号，改为单独排序')" @click="splitPool(-account.id)">
                        {{ text('admin.groups.groupAccounts.splitPool', '拆分排序') }}
                      </button>
                    </div>
                  </div>
                  <div v-if="expandedPool === account.id" class="col-span-3 row-start-3 mt-2 divide-y divide-gray-100 border-t border-gray-200 px-3 dark:divide-dark-600 dark:border-dark-600 sm:px-0">
                    <label v-for="member in account.members" :key="member.id" class="flex items-center gap-2 py-2 text-xs">
                      <input type="checkbox" checked class="h-4 w-4 rounded text-primary-600" :data-test="`group-account-${member.id}`" :disabled="saving || addingPool" @change="toggleAccount(member.id)" />
                      <span class="truncate" :title="member.name">{{ member.name }}</span>
                      <span class="text-gray-400">#{{ member.id }}</span>
                      <span v-if="!originalSet.has(member.id)" class="text-primary-700 dark:text-primary-300">{{ text('admin.groups.groupAccounts.poolAdded', '待加入本组') }}</span>
                      <span class="ml-auto shrink-0" :class="isSchedulable(member) ? 'text-emerald-600 dark:text-emerald-400' : 'text-gray-400'">{{ isSchedulable(member) ? text('admin.groups.groupAccounts.ready', '可调度') : text('admin.groups.groupAccounts.unavailable', '暂不可调度') }}</span>
                    </label>
                  </div>
                </td>
                <template v-else>
                  <td class="col-start-2 row-start-1 min-w-0 sm:px-3 sm:py-2.5" :class="bucket.members && dragEnabled ? 'group-order-handle cursor-grab active:cursor-grabbing' : ''">
                    <div class="flex min-w-0 items-center gap-2">
                      <span class="truncate font-medium text-gray-900 dark:text-white" :title="account.name">{{ account.name }}</span>
                      <span class="hidden shrink-0 font-mono text-xs text-gray-400 dark:text-gray-500 sm:inline">#{{ account.id }}</span>
                      <span v-if="isSelected(account.id)" class="hidden shrink-0 rounded bg-primary-50 px-1.5 py-0.5 text-[11px] font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300 sm:inline">
                        {{ text('admin.groups.groupAccounts.selectedTag', '已选') }}
                      </span>
                      <span v-if="normalizedSearch && activePoolByAccount.has(account.id)" class="truncate text-xs text-primary-600 dark:text-primary-300">{{ activePoolByAccount.get(account.id)?.name }}</span>
                    </div>
                  </td>
                  <td class="col-start-2 row-start-2 truncate text-xs text-gray-500 dark:text-gray-400 sm:px-3 sm:py-2.5">
                    <span class="mr-1 font-mono sm:hidden">#{{ account.id }}</span>
                    {{ text(`admin.groups.platforms.${account.platform}`, account.platform) }}
                    <span class="mx-1 text-gray-300 dark:text-dark-500">·</span>
                    {{ account.type }}
                  </td>
                  <td class="col-start-3 row-start-2 px-3 py-1 text-right sm:py-2.5">
                    <span
                      class="inline-flex items-center rounded-md px-2 py-0.5 text-xs font-medium"
                      :class="isSchedulable(account)
                        ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/25 dark:text-emerald-300'
                        : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-400'"
                    >
                      {{ isSchedulable(account) ? text('admin.groups.groupAccounts.ready', '可调度') : text('admin.groups.groupAccounts.unavailable', '暂不可调度') }}
                    </span>
                  </td>
                </template>
              </tr>
            </component>
          </table>
        </div>
        <div v-if="candidateLoading" class="flex justify-center border-t border-gray-100 py-3 dark:border-dark-600">
          <Icon name="refresh" size="sm" class="animate-spin text-primary-500" />
        </div>
        <div v-else-if="canLoadMore" class="border-t border-gray-100 p-2 text-center dark:border-dark-600">
          <button type="button" class="btn btn-secondary px-3 py-1.5 text-xs" data-test="group-accounts-load-more" :disabled="saving" @click="loadMore">
            {{ text('admin.groups.groupAccounts.loadMore', '加载更多') }}
          </button>
        </div>
      </div>
    </div>

    <template #footer>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <span class="text-xs text-gray-500 dark:text-gray-400">
          {{ text('admin.groups.groupAccounts.changeCount', '待变更') }}: {{ changeCount }}
        </span>
        <div class="flex items-center gap-2">
          <button type="button" class="btn btn-secondary" :disabled="saving" @click="emit('close')">
            {{ text('common.cancel', '取消') }}
          </button>
          <button
            type="button"
            data-test="group-accounts-save"
            class="btn btn-primary"
            :disabled="loading || saving || addingPool || changeCount === 0"
            @click="saveSelection"
          >
            <Icon v-if="saving" name="refresh" size="sm" class="mr-1.5 animate-spin" />
            <Icon v-else name="check" size="sm" class="mr-1.5" />
            {{ saving ? text('common.saving', '保存中') : riskAccountIds.length > 0 ? text('admin.groups.groupAccounts.confirmRisk', '确认并保存') : text('common.save', '保存') }}
          </button>
        </div>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { VueDraggable } from 'vue-draggable-plus'
import { adminAPI } from '@/api/admin'
import type { AccountPool } from '@/api/admin/accountPools'
import type { Account, AdminGroup } from '@/types'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'

const PAGE_SIZE = 50
const MEMBER_PAGE_SIZE = 100
const SEARCH_DEBOUNCE_MS = 300

const props = defineProps<{
  show: boolean
  group: AdminGroup | null
}>()

const emit = defineEmits<{
  close: []
  saved: []
}>()

const { t, te } = useI18n()
const appStore = useAppStore()
const loading = ref(false)
const loadFailed = ref(false)
const candidateLoading = ref(false)
const saving = ref(false)
const searchQuery = ref('')
const candidateRows = ref<Account[]>([])
const accountCache = ref<Account[]>([])
const selectedAccountIds = ref<number[]>([])
const originalAccountIds = ref<number[]>([])
const customOrder = ref(false)
const originalOrder = ref<number[]>([])
const pools = ref<AccountPool[]>([])
const groupedPoolIds = ref<number[]>([])
const expandedPool = ref<number | null>(null)
const addingPool = ref(false)
const accountScroller = ref<HTMLElement | null>(null)
const originalSet = computed(() => new Set(originalAccountIds.value))
const addPoolLabel = computed(() => text('admin.groups.groupAccounts.addPool', '添加号池'))
const poolOptions = computed(() => pools.value.map(pool => ({
  value: pool.id,
  label: `${pool.name} (${pool.account_ids.length})`,
  disabled: !pool.account_ids.length || (selectedRank.value.has(-pool.id) && pool.account_ids.every(id => selectedSet.value.has(id))),
})))
const activePoolByAccount = computed(() => {
  const lookup = new Map<number, AccountPool>()
  if (!customOrder.value) return lookup
  const active = new Set(groupedPoolIds.value)
  for (const pool of pools.value) {
    if (active.has(pool.id)) for (const id of pool.account_ids) lookup.set(id, pool)
  }
  return lookup
})

// Only call-order rows have signed keys. Membership changes always use real account IDs.
function orderKey(id: number): number {
  const pool = activePoolByAccount.value.get(id)
  return pool ? -pool.id : id
}

const membersByKey = computed(() => {
  const rows = new Map<number, number[]>()
  for (const id of selectedAccountIds.value) {
    const key = orderKey(id)
    const members = rows.get(key)
    if (members) members.push(id)
    else rows.set(key, [id])
  }
  return rows
})
const orderKeys = computed(() => [...membersByKey.value.keys()])
const selectedRank = computed(() => new Map(orderKeys.value.map((id, index) => [id, index])))
const desiredOrder = computed(() => customOrder.value ? orderKeys.value : [])
const orderChanged = computed(() => desiredOrder.value.length !== originalOrder.value.length || desiredOrder.value.some((id, i) => originalOrder.value[i] !== id))
const candidatePage = ref(0)
const candidatePages = ref(0)
const riskAccountIds = ref<number[]>([])
let searchTimer: ReturnType<typeof setTimeout> | null = null
let loadRevision = 0
let candidateRevision = 0

const selectedSet = computed(() => new Set(selectedAccountIds.value))
const normalizedSearch = computed(() => searchQuery.value.trim().toLocaleLowerCase())
const selectVisibleInput = ref<HTMLInputElement | null>(null)
const visibleAccounts = computed(() => {
  const query = normalizedSearch.value
  const matches = (account: Account) => !query ||
    activePoolByAccount.value.get(account.id)?.name.toLocaleLowerCase().includes(query) ||
    account.name.toLocaleLowerCase().includes(query) ||
    String(account.id).includes(query)
  const selected = accountCache.value.filter((account) => selectedSet.value.has(account.id) && matches(account))
  const merged = new Map<number, Account>()
  for (const account of selected) merged.set(account.id, account)
  // Candidate rows already match the server-side query, which may include fields
  // (such as email) that are intentionally not returned in the account DTO.
  for (const account of candidateRows.value) merged.set(account.id, account)
  return [...merged.values()].sort((a, b) => {
    const aSelected = selectedSet.value.has(a.id)
    const bSelected = selectedSet.value.has(b.id)
    if (aSelected && bSelected) return selectedRank.value.get(orderKey(a.id))! - selectedRank.value.get(orderKey(b.id))!
    return Number(bSelected) - Number(aSelected) || a.name.localeCompare(b.name) || a.id - b.id
  })
})
const allVisibleSelected = computed(() => visibleAccounts.value.length > 0 && visibleAccounts.value.every((account) => selectedSet.value.has(account.id)))
interface PoolRow { id: number; name: string; members: Account[]; ready: number; added: number }
const rowBuckets = computed(() => {
  const selected: (Account | PoolRow)[] = []
  const others: Account[] = []
  const poolRows = new Map<number, PoolRow>()
  for (const account of visibleAccounts.value) {
    if (!selectedSet.value.has(account.id)) {
      others.push(account)
      continue
    }
    const pool = activePoolByAccount.value.get(account.id)
    if (!pool || normalizedSearch.value) {
      selected.push(account)
      continue
    }
    let row = poolRows.get(pool.id)
    if (!row) {
      row = { id: -pool.id, name: pool.name, members: [], ready: 0, added: 0 }
      selected.push(row)
      poolRows.set(pool.id, row)
    }
    row.members.push(account)
    if (isSchedulable(account)) row.ready++
    if (!originalSet.value.has(account.id)) row.added++
  }
  return [{ members: true, rows: selected }, { members: false, rows: others }]
})
const dragEnabled = computed(() => customOrder.value && !normalizedSearch.value && !saving.value && !loading.value && !addingPool.value && orderKeys.value.length > 1)
const dragLabel = computed(() => text('admin.groups.groupAccounts.dragOrder', '拖动调整调用顺序'))

function applyDragOrder(ids: number[]) {
  if (dragEnabled.value && ids.length === orderKeys.value.length && new Set(ids).size === ids.length && ids.every(id => membersByKey.value.has(id))) {
    selectedAccountIds.value = ids.flatMap(id => membersByKey.value.get(id)!)
  }
}
const partiallyVisibleSelected = computed(() =>
  visibleAccounts.value.some((account) => selectedSet.value.has(account.id)) && !allVisibleSelected.value,
)
const canLoadMore = computed(() => candidatePage.value < candidatePages.value)
const changeCount = computed(() => {
  const original = originalSet.value
  const selected = selectedSet.value
  let count = 0
  for (const id of original) if (!selected.has(id)) count++
  for (const id of selected) if (!original.has(id)) count++
  return count || Number(orderChanged.value)
})
const selectedSchedulableCount = computed(() =>
  accountCache.value.filter((account) => selectedSet.value.has(account.id) && isSchedulable(account)).length,
)

function text(key: string, fallback: string): string {
  return te(key) ? t(key) : fallback
}

function upsertAccounts(accounts: Account[]) {
  const byID = new Map(accountCache.value.map((account) => [account.id, account]))
  for (const account of accounts) byID.set(account.id, account)
  accountCache.value = [...byID.values()]
}

function setMembers(members: Account[], order: number[]) {
  customOrder.value = order.length > 0 && members.length > 0
  groupedPoolIds.value = order.filter(id => id < 0).map(id => -id)
  expandedPool.value = null
  const ranks = new Map(order.map((id, i) => [id, i]))
  const sorted = [...members].sort((a, b) => (ranks.get(orderKey(a.id)) ?? ranks.size) - (ranks.get(orderKey(b.id)) ?? ranks.size) || a.priority - b.priority || a.id - b.id)
  const ids = [...new Set(sorted.map(a => a.id))]
  originalAccountIds.value = ids
  selectedAccountIds.value = [...ids]
  originalOrder.value = [...desiredOrder.value]
}

function canMove(id: number, step: number) {
  const index = selectedRank.value.get(id)
  return index !== undefined && index + step >= 0 && index + step < orderKeys.value.length
}

function moveLabel(step: number) {
  return step < 0 ? text('admin.groups.groupAccounts.moveUp', '优先调用：上移') : text('admin.groups.groupAccounts.moveDown', '降低顺序：下移')
}

function moveAccount(id: number, step: number) {
  if (!dragEnabled.value || !canMove(id, step)) return
  const ids = [...orderKeys.value]
  const index = selectedRank.value.get(id)!
  ids.splice(index + step, 0, ...ids.splice(index, 1))
  applyDragOrder(ids)
}

function splitPool(poolID: number) {
  selectedAccountIds.value = [...membersByKey.value.values()].flat()
  groupedPoolIds.value = groupedPoolIds.value.filter(id => id !== poolID)
  expandedPool.value = null
}

async function addPool(value: unknown) {
  const pool = pools.value.find(item => item.id === value)
  const group = props.group
  if (!pool || !group || saving.value || addingPool.value || loading.value) return
  const revision = loadRevision
  addingPool.value = true
  try {
    const members = await fetchMembers({
      account_pool: String(pool.id),
      ...(group.platform === 'composite' ? {} : { platform: group.platform }),
      sort_by: 'id', sort_order: 'asc', include_scheduler_score: '0',
    }, revision)
    if (revision !== loadRevision || props.group?.id !== group.id) return
    const poolIDs = new Set(pool.account_ids)
    const eligible = members.filter(a => poolIDs.has(a.id) && (group.platform === 'composite' || a.platform === group.platform))
    if (!eligible.length) {
      appStore.showError(text('admin.groups.groupAccounts.noPoolMembers', '号池中没有适用本分组的账号'))
      return
    }
    upsertAccounts(eligible)
    customOrder.value = true
    if (!groupedPoolIds.value.includes(pool.id)) groupedPoolIds.value.push(pool.id)
    selectedAccountIds.value = [...new Set([...eligible.map(a => a.id), ...selectedAccountIds.value])]
    expandedPool.value = null
    clearRiskConfirmation()
    searchQuery.value = ''
    await nextTick()
    if (accountScroller.value) accountScroller.value.scrollTop = 0
  } catch (error: unknown) {
    if (revision === loadRevision) appStore.showError(extractApiErrorMessage(error, text('admin.groups.groupAccounts.poolLoadFailed', '加载号池失败，请重试')))
  } finally {
    if (revision === loadRevision) addingPool.value = false
  }
}

async function fetchMembers(filters: Parameters<typeof adminAPI.accounts.list>[2], revision: number): Promise<Account[]> {
  const items: Account[] = []
  let page = 1
  let pages = 1
  do {
    const response = await adminAPI.accounts.list(page, MEMBER_PAGE_SIZE, filters)
    if (revision !== loadRevision) return []
    items.push(...response.items)
    pages = response.pages || Math.ceil(response.total / (response.page_size || MEMBER_PAGE_SIZE))
    page++
  } while (page <= pages)
  return items
}

async function fetchCandidatePage(page: number, append: boolean, query: string) {
  const group = props.group
  if (!group) return
  const revision = ++candidateRevision
  candidateLoading.value = true
  try {
    const response = await adminAPI.accounts.list(page, PAGE_SIZE, {
      ...(group.platform === 'composite' ? {} : { platform: group.platform }),
      ...(query ? { search: query } : {}),
    })
    if (revision !== candidateRevision || props.group?.id !== group.id) return
    candidateRows.value = append
      ? [...new Map([...candidateRows.value, ...response.items].map((account) => [account.id, account])).values()]
      : response.items
    upsertAccounts(response.items)
    candidatePage.value = response.page
    candidatePages.value = response.pages
  } catch (error: unknown) {
    if (revision === candidateRevision) {
      appStore.showError(extractApiErrorMessage(error, text('admin.groups.groupAccounts.loadFailed', '加载账号失败')))
    }
  } finally {
    if (revision === candidateRevision) candidateLoading.value = false
  }
}

async function loadDialogData() {
  const group = props.group
  if (!group) return
  const revision = ++loadRevision
  candidateRevision++
  loading.value = true
  loadFailed.value = false
  candidateRows.value = []
  accountCache.value = []
  selectedAccountIds.value = []
  originalAccountIds.value = []
  customOrder.value = false
  originalOrder.value = []
  pools.value = []
  groupedPoolIds.value = []
  addingPool.value = false
  expandedPool.value = null
  riskAccountIds.value = []
  candidatePage.value = 0
  candidatePages.value = 0
  try {
    const [members, candidates, poolList] = await Promise.all([
      fetchMembers({ group: String(group.id) }, revision),
      adminAPI.accounts.list(1, PAGE_SIZE, group.platform === 'composite' ? {} : { platform: group.platform }),
      adminAPI.accountPools.list().catch((error: unknown) => {
        // Never flatten a saved pool into individual accounts on a failed lookup.
        if (group.account_call_order?.some(id => id < 0)) throw error
        if (revision === loadRevision) appStore.showError(text('admin.groups.groupAccounts.poolLoadFailed', '加载号池失败，请重试'))
        return { items: [] }
      }),
    ])
    if (revision !== loadRevision || props.group?.id !== group.id) return
    pools.value = poolList.items
    setMembers(members, group.account_call_order ?? [])
    upsertAccounts([...members, ...candidates.items])
    candidateRows.value = candidates.items
    candidatePage.value = candidates.page
    candidatePages.value = candidates.pages
  } catch (error: unknown) {
    if (revision === loadRevision) {
      loadFailed.value = true
      appStore.showError(extractApiErrorMessage(error, text('admin.groups.groupAccounts.loadFailed', '加载账号失败')))
    }
  } finally {
    if (revision === loadRevision) loading.value = false
  }
}

watch(
  () => [props.show, props.group?.id] as const,
  ([show]) => {
    if (!show) {
      loadRevision++
      candidateRevision++
      return
    }
    if (searchTimer) clearTimeout(searchTimer)
    searchTimer = null
    searchQuery.value = ''
    void loadDialogData()
  },
  { immediate: true },
)

watch(searchQuery, (value) => {
  if (!props.show) return
  if (searchTimer) clearTimeout(searchTimer)
  const query = value.trim()
  const revision = ++candidateRevision
  candidateRows.value = []
  candidatePage.value = 0
  candidatePages.value = 0
  candidateLoading.value = false
  searchTimer = setTimeout(() => {
    searchTimer = null
    if (revision !== candidateRevision) return
    void fetchCandidatePage(1, false, query)
  }, SEARCH_DEBOUNCE_MS)
})

watch([allVisibleSelected, partiallyVisibleSelected], async () => {
  await nextTick()
  if (selectVisibleInput.value) selectVisibleInput.value.indeterminate = partiallyVisibleSelected.value
}, { immediate: true })

function applySearchNow() {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = null
  candidateRows.value = []
  candidatePage.value = 0
  candidatePages.value = 0
  void fetchCandidatePage(1, false, searchQuery.value.trim())
}

function loadMore() {
  if (!canLoadMore.value || candidateLoading.value) return
  void fetchCandidatePage(candidatePage.value + 1, true, searchQuery.value.trim())
}

function isSelected(accountID: number): boolean {
  return selectedSet.value.has(accountID)
}

function clearRiskConfirmation() {
  riskAccountIds.value = []
}

function toggleAccount(accountID: number) {
  selectedAccountIds.value = isSelected(accountID)
    ? selectedAccountIds.value.filter((id) => id !== accountID)
    : [...selectedAccountIds.value, accountID]
  clearRiskConfirmation()
}

function toggleVisibleAccounts() {
  const visibleIDs = new Set(visibleAccounts.value.map((account) => account.id))
  selectedAccountIds.value = allVisibleSelected.value
    ? selectedAccountIds.value.filter((id) => !visibleIDs.has(id))
    : [...new Set([...selectedAccountIds.value, ...visibleIDs])]
  clearRiskConfirmation()
}

function isFuture(value: string | null | undefined): boolean {
  if (!value) return false
  const timestamp = Date.parse(value)
  return Number.isFinite(timestamp) && timestamp > Date.now()
}

function isSchedulable(account: Account): boolean {
  const nowSeconds = Date.now() / 1000
  const expired = typeof account.expires_at === 'number' && account.expires_at <= nowSeconds
  return account.status === 'active' && account.schedulable !== false &&
    !(expired && account.auto_pause_on_expired !== false) &&
    !isFuture(account.rate_limit_reset_at) && !isFuture(account.overload_until) &&
    !isFuture(account.temp_unschedulable_until)
}

async function mapWithLimit<T, R>(items: T[], limit: number, worker: (item: T) => Promise<R>): Promise<R[]> {
  const results = new Array<R>(items.length)
  let cursor = 0
  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, async () => {
    while (cursor < items.length) {
      const index = cursor++
      results[index] = await worker(items[index])
    }
  }))
  return results
}

async function reloadMembersAfterPartialSave(groupID: number) {
  const revision = ++loadRevision
  const members = await fetchMembers({ group: String(groupID) }, revision)
  if (revision !== loadRevision || props.group?.id !== groupID) return
  upsertAccounts(members)
  setMembers(members, props.group?.account_call_order ?? [])
}

async function saveSelection() {
  const group = props.group
  if (!group || saving.value || addingPool.value || changeCount.value === 0) return
  saving.value = true
  try {
    const initiallySelected = new Set(originalAccountIds.value)
    const desiredSelected = selectedSet.value
    const changedIDs = [...new Set([...initiallySelected, ...desiredSelected])]
      .filter((id) => initiallySelected.has(id) !== desiredSelected.has(id))

    const plans = await mapWithLimit(changedIDs, 5, async (id) => {
      const account = await adminAPI.accounts.getById(id)
      const currentGroupIDs = account.group_ids ?? account.groups?.map((item) => item.id)
      if (!currentGroupIDs) throw new Error(`无法确认账号 ${id} 的现有分组，已停止保存以防覆盖其他分组`)
      const next = new Set(currentGroupIDs)
      if (desiredSelected.has(id)) next.add(group.id)
      else next.delete(group.id)
      return { id, platform: account.platform, groupIDs: [...next] }
    })

    const riskChecks = await mapWithLimit(plans, 5, async (plan) => {
      if (plan.groupIDs.length === 0) return { id: plan.id, hasRisk: false }
      const result = await adminAPI.accounts.checkMixedChannelRisk({
        account_id: plan.id,
        platform: plan.platform,
        group_ids: plan.groupIDs,
      })
      return { id: plan.id, hasRisk: result.has_risk === true }
    })
    const riskyIDs = riskChecks.filter((item) => item.hasRisk).map((item) => item.id)
    const plannedPlatforms = new Set([
      ...accountCache.value
        .filter((account) => selectedSet.value.has(account.id))
        .map((account) => account.platform),
      ...plans
        .filter((plan) => desiredSelected.has(plan.id))
        .map((plan) => plan.platform),
    ])
    if (plannedPlatforms.has('anthropic') && plannedPlatforms.has('antigravity')) {
      riskyIDs.push(...plans.map((plan) => plan.id))
    }
    const uniqueRiskyIDs = [...new Set(riskyIDs)]
    if (uniqueRiskyIDs.length > 0 && riskAccountIds.value.length === 0) {
      riskAccountIds.value = uniqueRiskyIDs
      return
    }

    const riskySet = new Set(uniqueRiskyIDs)
    const outcomes = await mapWithLimit(plans, 4, async (plan) => {
      try {
        await adminAPI.accounts.update(plan.id, {
          group_ids: plan.groupIDs,
          ...(riskySet.has(plan.id) ? { confirm_mixed_channel_risk: true } : {}),
        })
        return { id: plan.id, error: null as unknown }
      } catch (error: unknown) {
        return { id: plan.id, error }
      }
    })
    const failed = outcomes.filter((result) => result.error !== null)
    if (failed.length > 0) {
      await reloadMembersAfterPartialSave(group.id)
      const detail = extractApiErrorMessage(failed[0].error, '')
      const prefix = text('admin.groups.groupAccounts.partialSave', '已保存 {saved} 个，{failed} 个失败。请检查后重试。')
        .replace('{saved}', String(outcomes.length - failed.length))
        .replace('{failed}', String(failed.length))
      appStore.showError(detail ? `${prefix} ${detail}` : prefix)
      return
    }

    if (orderChanged.value) {
      // Membership was saved above. An order-only retry must not rewrite account bindings.
      originalAccountIds.value = [...selectedAccountIds.value]
      const order = [...desiredOrder.value]
      const updated = await adminAPI.groups.update(group.id, { account_call_order: order })
      if (order.length !== (updated.account_call_order?.length ?? 0) || order.some((id, i) => updated.account_call_order?.[i] !== id)) {
        throw new Error(text('admin.groups.groupAccounts.orderNotSaved', '服务器未保存本组调用顺序'))
      }
      originalOrder.value = order
    }
    appStore.showSuccess(text('admin.groups.groupAccounts.saved', '分组账号已更新'))
    emit('saved')
  } catch (error: unknown) {
    appStore.showError(extractApiErrorMessage(error, text('admin.groups.groupAccounts.saveFailed', '保存分组账号失败')))
  } finally {
    saving.value = false
  }
}

onUnmounted(() => {
  if (searchTimer) clearTimeout(searchTimer)
  loadRevision++
  candidateRevision++
})
</script>
