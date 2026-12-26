<template>
  <AppLayout>
    <div class="space-y-6">
      <div v-if="loading" class="flex items-center justify-center py-12"><LoadingSpinner /></div>
      <template v-else-if="stats">
        <UserDashboardStats :stats="stats" :balance="user?.balance || 0" :is-simple="authStore.isSimpleMode" :platform-quotas="platformQuotas" />
        <UserDashboardCharts v-model:startDate="startDate" v-model:endDate="endDate" v-model:granularity="granularity" :loading="loadingCharts" :trend="trendData" :models="modelStats" @dateRangeChange="refreshRange" @granularityChange="loadCharts" @refresh="refreshAll" />
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-3">
          <div class="lg:col-span-2"><UserDashboardRecentUsage :data="recentUsage" :loading="loadingUsage" /></div>
          <div class="lg:col-span-1"><UserDashboardQuickActions /></div>
        </div>
      </template>
      <div v-else class="flex justify-center py-12">
        <button type="button" class="btn btn-secondary" data-test="dashboard-retry" @click="refreshAll">
          <Icon name="refresh" size="sm" />
          {{ $t('common.retry') }}
        </button>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, computed, onBeforeMount, onBeforeUnmount } from 'vue'
import { useAuthStore } from '@/stores/auth'
import Icon from '@/components/icons/Icon.vue'
import { usageAPI, type UserDashboardStats as UserStatsType } from '@/api/usage'
import AppLayout from '@/components/layout/AppLayout.vue'; import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import UserDashboardStats from '@/components/user/dashboard/UserDashboardStats.vue'; import UserDashboardCharts from '@/components/user/dashboard/UserDashboardCharts.vue'
import UserDashboardRecentUsage from '@/components/user/dashboard/UserDashboardRecentUsage.vue'; import UserDashboardQuickActions from '@/components/user/dashboard/UserDashboardQuickActions.vue'
import type { UsageLog, TrendDataPoint, ModelStat, PlatformQuotaItem } from '@/types'
import { getMyPlatformQuotas } from '@/api/user'
import { formatDateLocalInput } from '@/utils/format'

const authStore = useAuthStore(); const user = computed(() => authStore.user)
const stats = ref<UserStatsType | null>(null); const loading = ref(false); const loadingUsage = ref(false); const loadingCharts = ref(false)
const trendData = ref<TrendDataPoint[]>([]); const modelStats = ref<ModelStat[]>([]); const recentUsage = ref<UsageLog[]>([])
const platformQuotas = ref<PlatformQuotaItem[] | null>(null)

const startDate = ref(formatDateLocalInput(new Date(Date.now() - 6 * 86400000)))
const endDate = ref(formatDateLocalInput(new Date()))
const granularity = ref<'day' | 'hour'>('day')
let refreshSeq = 0
let chartSeq = 0
let recentController: AbortController | undefined

async function loadStats(seq: number) {
  loading.value = !stats.value
  try {
    const result = await usageAPI.getDashboardStats()
    if (seq === refreshSeq) stats.value = result
  } catch (error) {
    console.error('Failed to load dashboard stats:', error)
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

async function loadCharts() {
  const seq = ++chartSeq
  loadingCharts.value = true
  const range = { start_date: startDate.value, end_date: endDate.value }
  try {
    const [trend, models] = await Promise.all([
      usageAPI.getDashboardTrend({ ...range, granularity: granularity.value }),
      usageAPI.getDashboardModels(range)
    ])
    if (seq !== chartSeq) return
    trendData.value = trend.trend || []
    modelStats.value = models.models || []
  } catch (error) {
    if (seq === chartSeq) console.error('Failed to load charts:', error)
  } finally {
    if (seq === chartSeq) loadingCharts.value = false
  }
}

async function loadRecent() {
  recentController?.abort()
  recentController = new AbortController()
  const { signal } = recentController
  loadingUsage.value = true
  try {
    const res = await usageAPI.query({
      start_date: startDate.value,
      end_date: endDate.value,
      page: 1,
      page_size: 5
    }, { signal })
    if (!signal.aborted) recentUsage.value = res.items.slice(0, 5)
  } catch (error) {
    if (!signal.aborted) console.error('Failed to load recent usage:', error)
  } finally {
    if (!signal.aborted) loadingUsage.value = false
  }
}

async function loadPlatformQuotas(seq: number) {
  try {
    const data = await getMyPlatformQuotas()
    if (seq === refreshSeq) platformQuotas.value = data.platform_quotas ?? []
  } catch (error) {
    console.warn('Failed to load platform quotas:', error)
    if (seq === refreshSeq && !platformQuotas.value) platformQuotas.value = []
  }
}

function refreshRange() {
  void loadCharts()
  void loadRecent()
}

function refreshAll() {
  const seq = ++refreshSeq
  void loadStats(seq)
  void authStore.refreshUser().catch(error => console.warn('Failed to refresh user:', error))
  refreshRange()
  void loadPlatformQuotas(seq)
}

onBeforeMount(refreshAll)
onBeforeUnmount(() => {
  refreshSeq++
  chartSeq++
  recentController?.abort()
})
</script>
