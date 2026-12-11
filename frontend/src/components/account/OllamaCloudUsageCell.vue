<template>
  <div
    v-if="state?.eligible"
    class="min-w-0 max-w-full space-y-1"
    data-testid="ollama-cloud-usage-cell"
  >
    <!-- legacy 模式：官方 5h / 7d 滚动窗口。credits 账号的官方 settings 页也会
         夹带窗口数据，但与月度信用池语义不符，按 mode 不渲染以免误导运营。 -->
    <template v-if="!isCredits">
      <UsageProgressBar
        v-if="snapshot?.data?.five_hour"
        label="5h"
        :utilization="snapshot.data.five_hour.used_percent"
        :resets-at="snapshot.data.five_hour.reset_at"
        color="indigo"
        data-testid="ollama-cloud-five-hour"
      />
      <UsageProgressBar
        v-if="snapshot?.data?.seven_day"
        label="7d"
        :utilization="snapshot.data.seven_day.used_percent"
        :resets-at="snapshot.data.seven_day.reset_at"
        color="emerald"
        data-testid="ollama-cloud-seven-day"
      />
    </template>
    <!-- credits 模式：月度信用池已用进度（(pool-balance)/pool，clamp 0-100）。
         monthly_credit_usd 未录入或余额解析失败时不渲染，只显示原始余额文本。 -->
    <UsageProgressBar
      v-if="creditsPoolUtilization !== null"
      :label="t('admin.accounts.ollamaCloud.monthlyPoolShort')"
      :utilization="creditsPoolUtilization"
      color="amber"
      data-testid="ollama-cloud-monthly-pool"
    />
    <p v-if="balance" class="break-words text-[10px] text-gray-500 dark:text-gray-400" data-testid="ollama-cloud-balance">
      {{ t('admin.accounts.ollamaCloud.balance') }}: {{ balance }}<template v-if="monthlyPool !== null"> / ${{ monthlyPool }}</template>
    </p>
    <p v-if="isCredits && snapshotTime" class="text-[10px] text-gray-500 dark:text-gray-400" data-testid="ollama-cloud-snapshot-time">
      {{ t('admin.accounts.ollamaCloud.updatedAt') }}: {{ formatDateTime(snapshotTime) }}
    </p>
  </div>
  <!-- 不合格：展示后端原因码的可解释提示，而不是空白占位。 -->
  <span
    v-else-if="eligibleReasonLabel"
    class="inline-block max-w-full truncate text-[10px] text-amber-600 dark:text-amber-400"
    :title="eligibleReasonLabel"
    data-testid="ollama-cloud-usage-ineligible"
  >{{ eligibleReasonLabel }}</span>
  <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import { formatDateTime } from '@/utils/format'
import UsageProgressBar from './UsageProgressBar.vue'

const props = defineProps<{ account: Account }>()
const { t } = useI18n()
const state = computed(() => props.account.ollama_cloud_usage)
const snapshot = computed(() => state.value?.snapshot)
const isCredits = computed(() => state.value?.mode === 'ollama_credits')
const balance = computed(() => snapshot.value?.data?.balance?.trim() ?? '')
const snapshotTime = computed(() => snapshot.value?.fetched_at || snapshot.value?.last_attempt_at)
const monthlyPool = computed(() => {
  const pool = state.value?.monthly_credit_usd
  return isCredits.value && typeof pool === 'number' && Number.isFinite(pool) && pool > 0 ? pool : null
})
const creditsPoolUtilization = computed(() => {
  const pool = monthlyPool.value
  if (pool === null || !/^-?\$?\s*(?:\d+|\d{1,3}(?:,\d{3})+)(?:\.\d+)?$/.test(balance.value)) return null
  const remaining = Number(balance.value.replace(/[$,\s]/g, ''))
  if (!Number.isFinite(remaining)) return null
  return Math.min(100, Math.max(0, (1 - remaining / pool) * 100))
})
const eligibleReasonLabel = computed(() => {
  const reason = state.value?.eligible_reason
  return reason ? t(`admin.accounts.ollamaCloud.eligibleReason.${reason}`) : ''
})
</script>
