<template>
  <AppLayout>
    <section class="overflow-hidden rounded-[18px] border border-slate-300/80 bg-sky-100/30 text-sm tabular-nums shadow-sm dark:border-dark-700 dark:bg-dark-900" :aria-label="t('nav.poolStatus')" :aria-busy="busy || access.loading">
      <div class="relative flex min-h-14 flex-wrap items-center gap-2 border-b border-slate-300/70 py-2.5 pl-3 pr-16 dark:border-dark-700 sm:gap-3 sm:pl-4">
        <span class="hidden h-9 w-9 shrink-0 items-center justify-center rounded-md bg-primary-50 text-primary-600 dark:bg-primary-950/40 dark:text-primary-400 sm:flex" aria-hidden="true">
          <Icon name="users" size="md" />
        </span>
        <select v-if="access.scopes.length > 1" v-model="picked" :aria-label="t('nav.poolStatus')" class="input min-w-0 max-w-full flex-1 sm:max-w-60">
          <option v-for="scope in access.scopes" :key="scope.id" :value="scope.id">{{ label(scope) }}</option>
        </select>
        <h2 v-else class="min-w-0 max-w-[75%] break-all text-base font-semibold text-gray-900 dark:text-gray-100">{{ current ? label(current) : t('nav.poolStatus') }}</h2>
        <RouterLink v-if="workbenchTarget" :to="workbenchTarget" class="btn btn-secondary shrink-0 rounded-lg px-3 py-2" data-testid="pool-workbench">
          <Icon name="userPlus" size="sm" />
          <span>XIASS工作台</span>
        </RouterLink>
        <div v-if="rows.length" class="order-last flex w-full flex-wrap items-center gap-x-4 gap-y-1 text-xs font-medium sm:order-none sm:w-auto" role="status">
          <span class="text-sm font-semibold text-emerald-700 dark:text-emerald-300">{{ t('poolStatus.available', { count: available, total: rows.length }) }}</span>
          <span v-if="suspectedCount" :class="stateColor('suspected')" :title="stateHint('suspected')">{{ t('poolStatus.suspectedCount', { count: suspectedCount }) }}</span>
          <span v-for="[status, count] in issues" :key="status" :class="stateColor(status)" :title="stateHint(status)">{{ t(`poolStatus.states.${status}`) }} {{ count }}</span>
          <span v-if="weeklyCount" class="text-primary-700 dark:text-primary-300">{{ t('poolStatus.weeklyOnly') }} {{ weeklyCount }}</span>
        </div>
        <span v-if="notice" class="order-last flex items-center gap-1 text-xs font-medium sm:ml-auto lg:order-none" :class="noticeError ? 'text-amber-700 dark:text-amber-300' : 'text-gray-600 dark:text-gray-300'" role="status">
          <Icon v-if="!refreshing" :name="noticeError ? 'exclamationCircle' : 'checkCircle'" size="sm" />{{ notice }}
        </span>
        <button type="button" class="btn btn-secondary btn-sm absolute right-3 top-2.5 h-9 w-9 p-0 sm:right-4" :title="refreshLabel" :aria-label="refreshLabel"
          :disabled="busy || access.loading" @click="refresh(true)">
          <Icon name="refresh" size="md" :class="{ 'animate-spin': refreshing }" />
        </button>
      </div>
      <p v-if="access.failed || failed" role="alert" class="p-6 text-center text-red-600 dark:text-red-300">{{ t('poolStatus.failed') }}</p>
      <p v-else-if="!rows.length" role="status" class="p-6 text-center text-gray-500 dark:text-gray-400">
        {{ busy || access.loading ? t('common.loading') : t(current ? 'poolStatus.empty' : 'poolStatus.denied') }}
      </p>
      <div v-else class="pool-list dark:bg-dark-800" :class="{ 'pool-weekly': weeklyPool, 'pool-named': showNames, 'pool-email': showEmails, 'pool-no-quota': noQuota, 'pool-manage': canManage }">
        <div class="pool-grid pool-head bg-gray-50/60 text-xs font-medium text-gray-600 dark:bg-dark-900/30 dark:text-gray-300" aria-hidden="true">
          <span>{{ t('poolStatus.account') }}</span>
          <span v-if="showNames">{{ t('poolStatus.name') }}</span>
          <span v-if="showEmails">{{ t('poolStatus.email') }}</span>
          <span>{{ t('poolStatus.status') }}</span>
          <span :title="capacityHint">{{ t('poolStatus.capacity') }}</span>
          <span v-if="canManage" class="text-center">{{ t('poolStatus.scheduling') }}</span>
          <span v-for="win in visibleWindows" :key="win.key">{{ t('poolStatus.used', { window: win.label }) }}</span>
          <span>{{ t(noQuota ? 'poolStatus.quota' : 'poolStatus.updated') }}</span>
        </div>
        <ul class="divide-y divide-slate-400/30 dark:divide-dark-700">
          <li v-for="row in rows" :key="row.id" class="pool-grid pool-row hover:bg-primary-50/50 dark:hover:bg-white/5">
            <strong class="account font-semibold"><span class="sr-only">{{ t('poolStatus.account') }}</span>#{{ row.id }}</strong>
            <span v-if="showNames" class="account-name min-w-0 truncate text-[13px] font-medium" :title="row.name">{{ accountLabel(row) }}</span>
            <span v-if="showEmails" class="account-email min-w-0 select-text text-xs text-gray-600 dark:text-gray-300" :title="row.email">{{ row.email || '—' }}</span>
            <div class="pool-controls">
              <span class="state inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium" :class="stateColor(displayStatus(row))" :title="stateHint(displayStatus(row))">
                <span class="h-1.5 w-1.5 shrink-0 rounded-full bg-current" />{{ t(`poolStatus.states.${displayStatus(row)}`) }}
              </span>
              <span class="capacity inline-flex">
                <CapacityBadge :color-class="capacityColor(row)" :tooltip="capacityHint"
                  :current="row.current_concurrency ?? '--'" :max="row.concurrency == null ? '--' : row.concurrency > 0 ? row.concurrency : '∞'">
                  <Icon name="grid" size="xs" />
                </CapacityBadge>
              </span>
              <span v-if="canManage" class="schedule inline-flex items-center justify-center">
                <Toggle v-if="row.schedulable != null" :model-value="row.schedulable" :disabled="busy || access.loading"
                  :title="t('poolStatus.toggle', { id: row.id })" :aria-label="t('poolStatus.toggle', { id: row.id })"
                  @update:model-value="setSchedulable(row, $event)" />
              </span>
            </div>
            <span v-if="unsupported(row)" class="no-quota text-xs text-gray-500 dark:text-gray-400">{{ t('poolStatus.notReported') }}</span>
            <span v-else-if="row.weekly_only && !weeklyPool" class="weekly-note text-xs font-medium text-primary-700 dark:text-primary-300">{{ t('poolStatus.weeklyOnly') }}</span>
            <div v-for="win in unsupported(row) ? [] : row.weekly_only ? weeklyWindows : windows" :key="win.key"
              class="meter flex min-w-0 items-center gap-2 text-xs" :title="windowTitle(row[win.key])">
              <span class="used-label">{{ t('poolStatus.used', { window: win.label }) }}</span>
              <span v-if="row[win.key].remaining == null" class="pending text-gray-600 dark:text-gray-300">
                {{ t(row[win.key].reset_passed ? 'poolStatus.pending' : 'poolStatus.missing') }}
              </span>
              <UsageProgressBar v-else :label="win.label" :color="win.color" :wide="true"
                :utilization="Number((100 - row[win.key].remaining!).toFixed(4))" :resets-at="row[win.key].reset_at" />
            </div>
            <span v-if="!unsupported(row)" class="updated text-xs text-gray-600 dark:text-gray-300">
              <span v-if="row.refresh_result === 'failed'" class="refresh-error inline-flex items-center gap-1 text-amber-700 dark:text-amber-300" :title="t('poolStatus.retained') + ' · ' + stamp(row.updated_at)">
                <Icon name="exclamationCircle" size="sm" />{{ t('poolStatus.refreshFailed') }}
              </span>
              <template v-else><span class="time-label">{{ t('poolStatus.updatedShort') }}</span>{{ stamp(row.updated_at) }}</template>
            </span>
          </li>
        </ul>
      </div>
    </section>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import Toggle from '@/components/common/Toggle.vue'
import CapacityBadge from '@/components/account/CapacityBadge.vue'
import UsageProgressBar from '@/components/account/UsageProgressBar.vue'
import { poolStatusAPI, type PoolMember, type PoolScope, type PoolWindow } from '@/api/poolStatus'
import { usePoolStatusStore } from '@/stores/poolStatus'

const { t } = useI18n()
const props = defineProps<{ initialScope?: number }>()
const auth = useAuthStore()
const access = usePoolStatusStore()
const windows = [{ key: 'five_hour', label: '5h', color: 'indigo' }, { key: 'seven_day', label: '7d', color: 'emerald' }] as const
const weeklyWindows = [windows[1]]
const picked = ref<number | undefined>(props.initialScope)
const current = computed(() => access.scopes.find(s => s.id === picked.value) ?? access.scopes[0])
const rows = ref<PoolMember[]>([])
const canManage = computed(() => auth.isAdmin || auth.isWorkbenchAdmin)
const capacityHint = computed(() => t('poolStatus.capacityHint'))
const showEmails = computed(() => rows.value.some(row => row.email))
const showNames = computed(() => showEmails.value || rows.value.some(row => row.name))
const weeklyCount = computed(() => rows.value.filter(row => row.weekly_only).length)
const weeklyPool = computed(() => weeklyCount.value > 0 && weeklyCount.value === rows.value.length)
const unsupported = (row: PoolMember) => row.refreshable === false && !row.updated_at && row.five_hour.remaining == null && row.seven_day.remaining == null
const noQuota = computed(() => rows.value.length > 0 && rows.value.every(unsupported))
const visibleWindows = computed(() => noQuota.value ? [] : weeklyPool.value ? weeklyWindows : windows)
const available = computed(() => rows.value.filter(row => row.status === 'active').length)
type DisplayStatus = PoolMember['status'] | 'suspected'
const displayStatus = (row: PoolMember): DisplayStatus => row.status === 'active' && row.suspected_rate_limit ? 'suspected' : row.status
const suspectedCount = computed(() => rows.value.filter(row => displayStatus(row) === 'suspected').length)
const issues = computed(() => {
  const counts = new Map<PoolMember['status'], number>()
  for (const { status } of rows.value) {
    if (status !== 'active') counts.set(status, (counts.get(status) ?? 0) + 1)
  }
  return counts
})
const busy = ref(false)
const failed = ref(false)
const workbenchTarget = computed(() => {
  if (auth.isAdmin) return { name: 'AdminOpenAIReauthorization', query: { workspace: 'reauthorization' } }
  if (!current.value || failed.value) return null
  return { name: 'PoolWorkbench', params: { grantID: current.value.id } }
})
const refreshing = ref(false)
const liveError = ref(false)
const toggleError = ref<number>()
const refreshLabel = computed(() => t(rows.value.some(row => row.refreshable) ? 'poolStatus.refresh' : 'common.refresh'))
const refreshFailures = computed(() => rows.value.filter(row => row.refresh_result === 'failed').length)
const pendingCount = computed(() => rows.value.filter(row => row.refreshable && row.refresh_result !== 'failed' &&
  ((!row.weekly_only && row.five_hour.remaining == null) || row.seven_day.remaining == null)).length)
const noticeError = computed(() => !!toggleError.value || liveError.value || refreshFailures.value > 0 || pendingCount.value > 0)
const notice = computed(() => {
  if (toggleError.value) return t('poolStatus.toggleFailed', { id: toggleError.value })
  if (refreshing.value) return t('poolStatus.refreshing')
  if (liveError.value) return t('poolStatus.retained')
  const counts = {
    refreshed: rows.value.filter(row => row.refresh_result === 'updated').length,
    recent: rows.value.filter(row => row.refresh_result === 'recent').length,
    refreshFailures: refreshFailures.value,
    pendingCount: pendingCount.value
  }
  return Object.entries(counts).filter(([, count]) => count > 0).map(([key, count]) => t(`poolStatus.${key}`, { count })).join(' · ')
})
let request: AbortController | undefined
let timer: ReturnType<typeof setInterval>

function label(s: PoolScope) { return s.group_name ? `${s.name} · ${s.group_name}` : s.name }
function accountLabel(row: PoolMember) {
  const name = row.name?.trim() || ''
  if (!row.email) return name || '—'
  const index = name.toLowerCase().indexOf(row.email.toLowerCase())
  if (index < 0) return name || '—'
  return `${name.slice(0, index)}${name.slice(index + row.email.length)}`.replace(/^[\s.·_()-]+|[\s.·_()-]+$/g, '') || '—'
}
function windowTitle(window: PoolWindow) {
  if (window.reset_passed) return t('poolStatus.resetPassed')
  return window.reset_at ? `${t('poolStatus.reset')} ${stamp(window.reset_at)}` : undefined
}
function stamp(value: string | null) {
  if (!value) return '--'
  const d = new Date(value)
  const two = (n: number) => String(n).padStart(2, '0')
  return Number.isNaN(d.getTime()) ? '--' : `${two(d.getMonth() + 1)}/${two(d.getDate())} ${two(d.getHours())}:${two(d.getMinutes())}`
}
function stateHint(status: DisplayStatus) {
  return ['suspected', 'quota', 'limited'].includes(status) ? t(`poolStatus.hints.${status}`) : undefined
}
function stateColor(status: DisplayStatus) {
  if (status === 'active') return 'text-emerald-700 dark:text-emerald-300'
  if (status === 'suspected') return 'text-orange-700 dark:text-orange-300'
  if (status === 'error' || status === 'expired') return 'text-red-600 dark:text-red-300'
  if (status === 'disabled') return 'text-gray-500 dark:text-gray-400'
  return 'text-amber-700 dark:text-amber-300'
}
function availabilityOrder(row: PoolMember) {
  if (row.status === 'active') return 0
  if (row.quota_pause_window === '7d') return 3
  if (row.quota_pause_window === '5h') return 2
  return 1
}
function capacityColor(row: PoolMember) {
  const used = row.current_concurrency ?? 0
  if (row.concurrency && row.concurrency > 0 && used >= row.concurrency) return 'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-400'
  if (used > 0) return 'bg-yellow-100 text-yellow-700 dark:bg-yellow-900/30 dark:text-yellow-400'
  return 'bg-gray-100 text-gray-600 dark:bg-gray-800 dark:text-gray-400'
}

async function setSchedulable(row: PoolMember, enabled: boolean) {
  const id = current.value?.id
  if (!id || !canManage.value || busy.value || access.loading || row.schedulable == null || row.schedulable === enabled) return
  request?.abort()
  const ctrl = new AbortController()
  request = ctrl
  busy.value = true
  toggleError.value = undefined
  try {
    await poolStatusAPI.setSchedulable(id, row.id, enabled, ctrl.signal)
    // Enabling scheduling does not override a quota pause or a cooldown.
    if (!ctrl.signal.aborted) await readMembers(id)
  } catch (err) {
    if (ctrl.signal.aborted) return
    const status = (err as { status?: number })?.status
    if ([401, 403, 404].includes(status ?? 0)) {
      rows.value = []
      await access.refresh()
      if (!ctrl.signal.aborted && current.value?.id === id) await readMembers(id)
    } else {
      toggleError.value = row.id
    }
  } finally {
    if (!ctrl.signal.aborted) busy.value = false
  }
}

async function readMembers(id: number, live = false) {
  request?.abort()
  const ctrl = new AbortController()
  request = ctrl
  busy.value = true
  refreshing.value = live
  toggleError.value = undefined
  failed.value = liveError.value = false
  try {
    const items = live ? await poolStatusAPI.refresh(id, ctrl.signal) : await poolStatusAPI.members(id, ctrl.signal)
    if (!ctrl.signal.aborted) {
      rows.value = [...items].sort((a, b) => availabilityOrder(a) - availabilityOrder(b))
    }
  } catch (err) {
    if (ctrl.signal.aborted) return
    const status = (err as { status?: number })?.status
    if (live && rows.value.length && ![401, 403, 404].includes(status ?? 0)) {
      liveError.value = true
      return
    }
    rows.value = []
    failed.value = true
    if (status === 404 || status === 403) await access.refresh()
  } finally {
    if (!ctrl.signal.aborted) busy.value = refreshing.value = false
  }
}

watch(() => current.value?.id, id => {
  request?.abort()
  if (id) picked.value = id
  rows.value = []
  toggleError.value = undefined
  busy.value = failed.value = refreshing.value = liveError.value = false
  if (id) void readMembers(id)
}, { immediate: true, flush: 'sync' })

async function refresh(live = false) {
  if (busy.value || access.loading) return
  const before = current.value?.id
  await access.refresh()
  if (before && before === current.value?.id && !busy.value && !request?.signal.aborted) {
    await readMembers(before, live && rows.value.some(row => row.refreshable))
  }
}

function visibilityChanged() {
  if (document.hidden) {
    request?.abort()
    rows.value = []
    busy.value = refreshing.value = liveError.value = false
  } else if (current.value) void readMembers(current.value.id)
}

onMounted(() => {
  timer = setInterval(() => { if (!document.hidden && !busy.value) void refresh() }, 60000)
  document.addEventListener('visibilitychange', visibilityChanged)
})
onBeforeUnmount(() => {
  clearInterval(timer)
  request?.abort()
  document.removeEventListener('visibilitychange', visibilityChanged)
})
</script>

<style scoped>
.pool-list { container-type: inline-size; --controls: 110px 76px; }
.pool-manage { --controls: 110px 76px 58px; }
.pool-controls { display: contents; }
.pool-grid {
  display: grid;
  grid-template-columns: var(--identity) var(--controls) var(--limits) minmax(96px, .85fr);
  --identity: minmax(52px, .45fr);
  --limits: repeat(2, minmax(204px, 1.65fr));
  align-items: center;
  gap: 10px;
  padding: 0 16px;
}
.pool-named .pool-grid { --identity: minmax(52px, .45fr) minmax(116px, 1.6fr); }
.pool-email .pool-grid { --identity: minmax(48px, .45fr) minmax(80px, 1.1fr) minmax(154px, 2fr); }
.pool-weekly .pool-grid { --limits: minmax(204px, 1.65fr); }
.pool-no-quota .pool-grid { grid-template-columns: var(--identity) var(--controls) minmax(190px, 2fr); }
.pool-head { min-height: 34px; }
.no-quota { grid-column: auto / -1; }
.pool-list:not(.pool-no-quota) .no-quota { grid-column: span 3; }
.pool-row { min-height: 35px; }
.account-email { overflow-wrap: anywhere; }
.meter :deep([data-test="usage-progress-row"]) { justify-content: flex-start; white-space: nowrap; }
.meter :deep([data-test="usage-progress-row"] > span) { font-size: 12px; }
.meter :deep([data-test="usage-progress-row"] > span:nth-child(3)) { width: 36px; }
.meter :deep([data-test="usage-progress-row"] > span:nth-child(4)) { margin-left: 2px; color: inherit; opacity: .78; }
.used-label, .time-label { display: none; }
.updated { white-space: nowrap; }
.account { font-size: 13px; }
.refresh-error { vertical-align: middle; }
@media (max-height: 820px) {
  .pool-row { min-height: 30px; }
}
@container (min-width: 1100px) and (max-width: 1180px) {
  .pool-grid { padding: 0 9px; gap: 6px; }
}
@container (width < 1100px) {
  .pool-list .pool-grid { grid-template-columns: auto minmax(0, 1fr) auto; padding: 10px 12px; gap: 6px 10px; }
  .pool-head { display: none; }
  .pool-named .account-name { grid-column: 2; }
  .pool-controls { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 12px; grid-column: 1 / -1; }
  .schedule { margin-left: auto; }
  .pool-email .account-email { grid-area: 2 / 1 / auto / -1; }
  .meter, .weekly-note { grid-column: 1 / -1; }
  .meter { display: grid; grid-template-columns: minmax(56px, 1fr) minmax(0, 202px); }
  /* Reserve the reset column even when the upstream omits the countdown. */
  .meter :deep([data-test="usage-progress-row"]) {
    display: grid;
    grid-template-columns: 32px minmax(0, 1fr) 36px 58px;
    gap: 4px;
  }
  .meter :deep([data-test="usage-progress-row"] > div) { width: 100%; }
  .meter :deep([data-test="usage-progress-row"] > span:nth-child(4)), .pending { text-align: right; }
  .used-label { display: inline; white-space: nowrap; }
  .time-label { display: inline; margin-right: 4px; }
  .updated { grid-area: 1 / 3; text-align: right; font-size: 11px; opacity: .85; }
  .pool-list .pool-grid .no-quota { grid-column: 1 / -1; }
}
@container (560px <= width < 760px) {
  .pool-list .pool-row { grid-template-columns: auto minmax(0, 1fr) auto; gap: 3px 12px; }
  .pool-controls { grid-area: 1 / 3; justify-self: end; }
  .meter, .weekly-note { grid-column: 1 / 3; }
  .meter { grid-template-columns: 56px 202px; }
  .updated { grid-area: 2 / 3; }
  .pool-email .account-email { grid-column: 1 / 3; }
}
@container (760px <= width < 1100px) {
  .pool-list .pool-row { grid-template-columns: auto minmax(0, 1fr) auto 266px; gap: 3px 12px; padding: 7px 12px; }
  .pool-email .account-email { grid-area: 2 / 1 / 3 / 3; }
  .pool-controls { grid-area: 1 / 3; display: grid; grid-template-columns: var(--controls); gap: 6px; }
  .schedule { margin: 0; }
  .updated { grid-area: 2 / 3; text-align: left; }
  .meter, .weekly-note { grid-column: 4; }
  .pool-list .pool-grid .no-quota { grid-area: 1 / 4 / 3 / 5; }
}
@container (width < 760px) {
  .state { min-width: 62px; }
}
@container (max-width: 355px) {
  .pool-list .pool-grid { padding: 8px; gap: 6px; }
  .updated { grid-area: auto / 1 / auto / -1; }
  .meter { gap: 4px; }
  .used-label { font-size: 11px; }
}
@container (max-width: 274px) {
  .pool-list .pool-grid { grid-template-columns: auto minmax(0, 1fr); }
}
@container (max-width: 246px) {
  .meter { grid-template-columns: minmax(0, 1fr); }
  .pending { text-align: left; }
}
</style>
