<template>
  <div
    data-test="openai-quota-observed-at"
    class="flex flex-wrap items-center justify-center gap-x-1 text-[10px] text-gray-500 dark:text-gray-400 sm:justify-start"
  >
    <span>{{ t('admin.accounts.usageWindow.quotaObservedAt') }}</span>
    <time v-if="formatted && value" :datetime="value" class="whitespace-nowrap tabular-nums">{{ formatted }}</time>
    <span v-else>{{ t('admin.accounts.usageWindow.quotaObservationUnknown') }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatDateTime } from '@/utils/format'

const props = defineProps<{ value?: string | null }>()
const { t } = useI18n()
const formatted = computed(() => formatDateTime(props.value))
</script>
