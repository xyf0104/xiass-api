<template>
  <div v-if="weekendScheduled && weekendStatus" class="border-y border-orange-200 bg-orange-50 px-4 py-3 text-sm leading-6 text-orange-800 dark:border-orange-900 dark:bg-orange-950/30 dark:text-orange-200" data-test="weekend-promotion">
    <strong class="inline-flex items-center gap-1.5"><DiscountIcon />{{ weekendActive ? (weekendStatus.mode === 'custom' ? '限时八折生效中' : '周末八折生效中') : (weekendStatus.mode === 'custom' ? '限时八折活动' : '周末八折活动') }}</strong>
    <span class="ml-2">{{ weekendStatus.mode === 'custom' ? '活动时段内，全部分组在原价基础上再享 8 折。' : '北京时间每周六、周日，全部分组在原价基础上再享 8 折。' }}</span>
    <span v-if="weekendStatus.starts_at" class="ml-2">开始：{{ promotionDate(weekendStatus.starts_at) }}</span>
    <span v-if="weekendStatus.ends_at" class="ml-2">结束：{{ promotionDate(weekendStatus.ends_at) }}</span>
    <div v-if="weekendCountdown !== null && weekendNextChange !== null" class="mt-2 flex flex-wrap items-baseline gap-x-2 gap-y-1" data-test="promotion-countdown">
      <span>{{ weekendActive ? '优惠剩余时间' : '距优惠开启' }}</span>
      <strong class="whitespace-nowrap text-base font-bold tabular-nums text-orange-700 dark:text-orange-400" role="timer" aria-live="off">{{ weekendCountdown }}</strong>
      <span class="text-xs text-orange-700/80 dark:text-orange-300/80">{{ weekendActive ? '截止' : '开启' }}：{{ promotionDate(weekendNextChange) }}（北京时间）</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import DiscountIcon from '@/components/common/DiscountIcon.vue'
import { useWeekendDiscount } from '@/composables/useWeekendDiscount'

// Keep the per-second countdown local, without re-rendering the model table.
const {
  status: weekendStatus,
  scheduled: weekendScheduled,
  active: weekendActive,
  nextChangeAt: weekendNextChange,
  countdown: weekendCountdown
} = useWeekendDiscount()
const dateFormatter = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai', dateStyle: 'short', timeStyle: 'medium', hour12: false
})
const promotionDate = (value: string | number) => dateFormatter.format(new Date(value))
</script>
