<template>
  <AppLayout>
    <section class="overflow-hidden rounded-[18px] border border-slate-300/80 bg-sky-100/30 text-sm tabular-nums shadow-sm dark:border-dark-700 dark:bg-dark-900" :aria-label="t('nav.poolStatus')" :aria-busy="busy || access.loading">
      <div class="flex flex-wrap items-center gap-2 border-b border-slate-300/70 px-3 py-3 dark:border-dark-700 sm:gap-3 sm:px-4">
        <span class="hidden h-9 w-9 shrink-0 items-center justify-center rounded-md bg-primary-50 text-primary-600 dark:bg-primary-950/40 dark:text-primary-400 sm:flex" aria-hidden="true">
          <Icon name="users" size="md" />
        </span>
        <select v-if="access.scopes.length > 1" v-model="picked" :aria-label="t('nav.poolStatus')" class="input min-w-0 max-w-full flex-1 sm:max-w-sm">
          <option v-for="scope in access.scopes" :key="scope.id" :value="scope.id">{{ label(scope) }}</option>
        </select>
        <h2 v-else class="min-w-0 break-all text-base font-semibold text-gray-900 dark:text-gray-100">{{ current ? label(current) : t('nav.poolStatus') }}</h2>
        <span v-if="rows.length" class="text-sm font-medium text-emerald-700 dark:text-emerald-300" role="status">
          {{ t('poolStatus.available', { count: available, total: rows.length }) }}
        </span>
        <button type="button" class="btn btn-secondary btn-sm ml-auto h-8 w-8 shrink-0 p-0" :title="t('common.refresh')" :aria-label="t('common.refresh')"
          :disabled="busy || access.loading" @click="refresh">
          <Icon name="refresh" size="sm" :class="{ 'animate-spin': busy || access.loading }" />
        </button>
      </div>
      <p v-if="access.failed || failed" role="alert" class="p-6 text-center text-red-600 dark:text-red-300">{{ t('poolStatus.failed') }}</p>
      <p v-else-if="!rows.length" role="status" class="p-6 text-center text-gray-500 dark:text-gray-400">
        {{ busy || access.loading ? t('common.loading') : t(current ? 'poolStatus.empty' : 'poolStatus.denied') }}
      </p>
      <div v-else class="pool-list dark:bg-dark-800" :class="{ 'pool-weekly': weeklyPool }">
        <div class="pool-grid pool-head bg-gray-50/60 text-xs font-medium text-gray-600 dark:bg-dark-900/30 dark:text-gray-300" aria-hidden="true">
          <span>{{ t('poolStatus.account') }}</span><span>{{ t('poolStatus.status') }}</span>
          <template v-for="win in visibleWindows" :key="win.key">
            <span>{{ t('poolStatus.remaining', { window: win.label }) }}</span><span>{{ t('poolStatus.reset') }}</span>
          </template>
          <span>{{ t('poolStatus.updated') }}</span>
        </div>
        <ul class="divide-y divide-slate-400/30 dark:divide-dark-700">
          <li v-for="row in rows" :key="row.id" class="pool-grid pool-row hover:bg-primary-50/50 dark:hover:bg-white/5">
            <strong class="account font-semibold"><span class="sr-only">{{ t('poolStatus.account') }}</span>#{{ row.id }}</strong>
            <span class="state inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium" :class="stateColor(row.status)">
              <span class="h-1.5 w-1.5 shrink-0 rounded-full bg-current" />{{ t(`poolStatus.states.${row.status}`) }}
            </span>
            <span v-if="row.weekly_only && !weeklyPool" class="weekly-note text-xs text-gray-600 dark:text-gray-300">{{ t('poolStatus.weeklyOnly') }}</span>
            <template v-for="win in row.weekly_only ? weeklyWindows : windows" :key="win.key">
              <div class="meter flex min-w-0 items-center gap-2">
                <span class="window-label text-xs font-medium">{{ row.weekly_only ? t('poolStatus.weeklyOnly') : t('poolStatus.remaining', { window: win.label }) }}</span>
                <span v-if="row[win.key].remaining != null" class="h-1.5 min-w-0 flex-1 overflow-hidden rounded-full bg-gray-200 dark:bg-dark-600" aria-hidden="true">
                  <span class="block h-full rounded-full"
                    :class="meterColor(row[win.key].remaining!, win.key)" :style="{ width: `${row[win.key].remaining}%` }" />
                </span>
                <span class="ml-auto w-12 text-right text-xs font-semibold"><span class="sr-only">{{ t('poolStatus.remaining', { window: win.label }) }}</span>{{ percent(row[win.key].remaining) }}</span>
              </div>
              <span class="reset text-xs text-gray-600 dark:text-gray-300"><span class="time-label">{{ t('poolStatus.resetShort') }}</span>{{ stamp(row[win.key].reset_at) }}</span>
            </template>
            <span class="updated text-xs text-gray-600 dark:text-gray-300"><span class="time-label">{{ t('poolStatus.updatedShort') }}</span>{{ stamp(row.updated_at) }}</span>
          </li>
        </ul>
      </div>
    </section>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import { poolStatusAPI, type PoolMember, type PoolScope } from '@/api/poolStatus'
import { usePoolStatusStore } from '@/stores/poolStatus'

const { t } = useI18n()
const access = usePoolStatusStore()
const windows = [{ key: 'five_hour', label: '5h' }, { key: 'seven_day', label: '7d' }] as const
const weeklyWindows = [windows[1]]
const picked = ref<number>()
const current = computed(() => access.scopes.find(s => s.id === picked.value) ?? access.scopes[0])
const rows = ref<PoolMember[]>([])
const weeklyPool = computed(() => rows.value.length > 0 && rows.value.every(row => row.weekly_only))
const visibleWindows = computed(() => weeklyPool.value ? weeklyWindows : windows)
const available = computed(() => rows.value.filter(row => row.status === 'active').length)
const busy = ref(false)
const failed = ref(false)
let request: AbortController | undefined
let timer: ReturnType<typeof setInterval>

function label(s: PoolScope) { return s.group_name ? `${s.name} · ${s.group_name}` : s.name }
function percent(n: number | null) { return n == null ? '--' : `${Number(n.toFixed(1))}%` }
function stamp(value: string | null) {
  if (!value) return '--'
  const d = new Date(value)
  const two = (n: number) => String(n).padStart(2, '0')
  return Number.isNaN(d.getTime()) ? '--' : `${two(d.getMonth() + 1)}/${two(d.getDate())} ${two(d.getHours())}:${two(d.getMinutes())}`
}
function stateColor(status: PoolMember['status']) {
  if (status === 'active') return 'text-emerald-700 dark:text-emerald-300'
  if (status === 'error' || status === 'expired') return 'text-red-600 dark:text-red-300'
  if (status === 'disabled') return 'text-gray-500 dark:text-gray-400'
  return 'text-amber-700 dark:text-amber-300'
}
function meterColor(value: number, key: string) {
  if (value <= 5) return 'bg-red-500'
  if (value <= 20) return 'bg-amber-500'
  return key === 'five_hour' ? 'bg-primary-500' : 'bg-emerald-500'
}

async function readMembers(id: number) {
  request?.abort()
  const ctrl = new AbortController()
  request = ctrl
  busy.value = true
  failed.value = false
  try {
    const items = await poolStatusAPI.members(id, ctrl.signal)
    if (!ctrl.signal.aborted) rows.value = items
  } catch (err) {
    if (ctrl.signal.aborted) return
    rows.value = []
    failed.value = true
    if ((err as { status?: number })?.status === 404) await access.refresh()
  } finally {
    if (!ctrl.signal.aborted) busy.value = false
  }
}

watch(() => current.value?.id, id => {
  request?.abort()
  picked.value = id
  rows.value = []
  busy.value = failed.value = false
  if (id) void readMembers(id)
}, { immediate: true, flush: 'sync' })

async function refresh() {
  const before = current.value?.id
  await access.refresh()
  if (before && before === current.value?.id && !busy.value && !request?.signal.aborted) void readMembers(before)
}

function visibilityChanged() {
  if (document.hidden) {
    request?.abort()
    rows.value = []
    busy.value = false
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
.pool-list { container-type: inline-size; }
.pool-grid {
  display: grid;
  grid-template-columns: minmax(64px, .65fr) minmax(82px, .85fr) minmax(110px, 1.65fr) minmax(82px, 1fr) minmax(110px, 1.65fr) minmax(82px, 1fr) minmax(90px, 1fr);
  align-items: center;
  gap: 12px;
  padding: 0 16px;
}
.pool-head { min-height: 34px; }
.weekly-note { grid-column: span 2; }
@container (width > 750px) {
  .pool-weekly .pool-grid { grid-template-columns: 1fr 1fr 2fr 1fr 1fr; }
}
.pool-row { min-height: 35px; }
.window-label, .time-label { display: none; }
.reset, .updated { white-space: nowrap; }
@media (max-height: 820px) {
  .pool-row { min-height: 30px; }
}
@container (max-width: 750px) {
  .pool-grid { grid-template-columns: auto 1fr auto; padding: 10px 12px; gap: 6px 10px; }
  .pool-head, .weekly-note { display: none; }
  .window-label { display: inline-block; min-width: 46px; white-space: nowrap; }
  .time-label { display: inline; margin-right: 4px; }
  .meter { grid-column: 1 / 3; }
  .updated { grid-area: 1 / 3; text-align: right; }
  .reset { text-align: right; }
}
@container (max-width: 325px) {
  .pool-grid { grid-template-columns: 1fr auto; }
  .updated { grid-area: auto; grid-column: 1 / -1; text-align: left; }
  .meter { grid-column: 1; }
  .meter > :last-child { width: 40px; }
  .reset .time-label { display: none; }
}
</style>
