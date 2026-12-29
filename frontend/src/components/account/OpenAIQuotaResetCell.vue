<template>
  <div v-if="visible" class="space-y-1">
    <div
      data-testid="openai-quota-action-row"
      class="flex w-full min-w-0 flex-wrap items-center gap-x-1 gap-y-0.5"
    >
      <div class="flex min-w-0 flex-auto flex-wrap items-center justify-around gap-x-1 whitespace-nowrap">
        <slot name="pre-actions" />
        <button
          type="button"
          data-testid="openai-reset-credit-count"
          class="inline-flex items-center gap-0.5 rounded px-0.5 py-0.5 text-[10px] font-medium text-blue-600 transition-colors hover:bg-blue-50 disabled:cursor-not-allowed disabled:opacity-50 dark:text-blue-400 dark:hover:bg-blue-900/30"
          :disabled="loading || resetting"
          :title="countButtonTitle"
          @click="handleQuery()"
        >
          <Icon name="refresh" size="xs" :class="{ 'animate-spin': loading }" />
          {{ t('admin.accounts.openaiQuotaReset.count') }}<span v-if="data">{{ availableResetCount }}</span>
        </button>
        <button
          type="button"
          data-testid="openai-reset-credit-reset"
          class="inline-flex items-center gap-0.5 rounded px-0.5 py-0.5 text-[10px] font-medium text-orange-600 transition-colors hover:bg-orange-50 disabled:cursor-not-allowed disabled:opacity-50 dark:text-orange-400 dark:hover:bg-orange-900/30"
          :disabled="resetting || loading || !canReset"
          :title="resetButtonTitle"
          @click="openResetConfirm"
        >
          <Icon name="refresh" size="xs" :class="{ 'animate-spin': resetting }" />
          {{ t('admin.accounts.openaiQuotaReset.reset') }}
        </button>
      </div>
      <div class="flex min-w-0 flex-auto flex-wrap items-center justify-around gap-x-1 whitespace-nowrap">
        <button
          type="button"
          data-testid="openai-codex-credits"
          class="inline-flex items-center gap-0.5 rounded px-0.5 py-0.5 text-[10px] font-medium text-emerald-700 hover:bg-emerald-50 disabled:opacity-50 dark:text-emerald-400 dark:hover:bg-emerald-900/30"
          :title="codexCreditsTitle"
          :disabled="loading || resetting"
          @click="handleQuery()"
        >
          {{ t('admin.accounts.openaiQuotaReset.codexCredits') }}
          <span class="tabular-nums">{{ codexCreditsDisplay }}</span>
        </button>
        <OpenAIReferralCell :account="account" />
      </div>
    </div>

    <div v-if="primaryResetCreditExpiry" class="space-y-1">
      <div class="flex flex-wrap items-center gap-1">
        <span
          class="inline-flex max-w-full items-center rounded bg-gray-100 px-1.5 py-0.5 text-[10px] leading-4 text-gray-600 tabular-nums dark:bg-dark-800 dark:text-gray-300"
          :title="t('admin.accounts.openaiQuotaReset.expiresAtFull', { time: formatResetCreditExpiry(primaryResetCreditExpiry, 'full') })"
        >
          {{ t('admin.accounts.openaiQuotaReset.expiresAt', { time: formatResetCreditExpiry(primaryResetCreditExpiry, 'short') }) }}
        </span>
        <button
          v-if="hiddenResetCreditCount > 0"
          type="button"
          data-testid="reset-credit-expiry-toggle"
          class="inline-flex items-center rounded-full bg-gray-100 px-1.5 py-0.5 text-[10px] font-medium leading-4 text-gray-600 transition-colors hover:bg-gray-200 dark:bg-dark-800 dark:text-gray-300 dark:hover:bg-dark-700"
          :aria-expanded="showResetCreditDetails"
          :aria-label="resetCreditDetailsToggleLabel"
          :title="resetCreditDetailsTitle"
          @click="toggleResetCreditDetails"
        >
          +{{ hiddenResetCreditCount }}
        </button>
      </div>

      <div
        v-if="showResetCreditDetails && resetCreditExpirations.length > 1"
        data-testid="reset-credit-expiry-details"
        class="inline-grid max-w-full gap-0.5 rounded border border-gray-200 bg-white px-1.5 py-1 text-[10px] leading-4 text-gray-600 shadow-sm dark:border-dark-700 dark:bg-dark-900 dark:text-gray-300"
      >
        <span class="sr-only">{{ t('admin.accounts.openaiQuotaReset.expirationDetails') }}</span>
        <span
          v-for="(expiresAt, index) in resetCreditExpirations"
          :key="`${expiresAt}-${index}`"
          class="flex min-w-0 items-center gap-1 tabular-nums"
          :title="t('admin.accounts.openaiQuotaReset.expiresAtFull', { time: formatResetCreditExpiry(expiresAt, 'full') })"
        >
          <span class="h-1 w-1 shrink-0 rounded-full bg-gray-400 dark:bg-dark-500" />
          <span class="truncate">{{ formatResetCreditExpiry(expiresAt, 'short') }}</span>
        </span>
      </div>
    </div>

    <!-- Error / success feedback -->
    <div
      v-if="error"
      class="text-[10px] text-red-600 dark:text-red-400"
      :title="error"
    >
      <span>{{ truncatedError }}</span>
      <button
        v-if="isPendingError"
        type="button"
        data-testid="reset-pending-reconcile"
        class="ml-1 inline-flex items-center rounded px-1 py-0.5 font-medium text-blue-600 underline decoration-dotted underline-offset-2 disabled:cursor-not-allowed disabled:opacity-50 dark:text-blue-400"
        :disabled="reconciling || resetting || loading"
        @click="handleReconcile"
      >
        {{ reconciling ? t('admin.accounts.autoResetCredit.reconciling') : t('admin.accounts.autoResetCredit.reconcile') }}
      </button>
    </div>
    <div
      v-else-if="resetWarning"
      class="text-[10px] text-amber-600 dark:text-amber-400"
    >
      {{ resetWarning }}
    </div>
    <div
      v-else-if="resetMessage"
      class="text-[10px] text-emerald-600 dark:text-emerald-400"
    >
      {{ resetMessage }}
    </div>

    <ConfirmDialog
      :show="showResetConfirm"
      :title="t('admin.accounts.openaiQuotaReset.confirmTitle')"
      :message="t('admin.accounts.openaiQuotaReset.confirmMessage', { count: availableResetCount })"
      :confirm-text="t('admin.accounts.openaiQuotaReset.reset')"
      :cancel-text="t('common.cancel')"
      danger
      @confirm="confirmReset"
      @cancel="showResetConfirm = false"
    />
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import {
  refreshOpenAIQuota,
  resetOpenAIQuota,
  reconcileOpenAIQuotaReset,
  type OpenAICredits,
  type OpenAIQuotaUsage,
  type OpenAIQuotaResetResult
} from '@/api/admin/accounts'
import { buildOpenAICredentialGenerationKey } from '@/utils/accountUsageRefresh'
import { isOpenAIQuotaReauthError } from '@/utils/openAIQuotaReauth'
import { formatCompactNumber, formatDateTime } from '@/utils/format'
import Icon from '@/components/icons/Icon.vue'
import OpenAIReferralCell from './OpenAIReferralCell.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'

const props = defineProps<{
  account: Account
}>()

const emit = defineEmits<{
  'account-updated': [account: Account]
  'credits-updated': [payload: {
    accountId: number
    snapshot: NonNullable<Account['extra']>['codex_credits_snapshot']
  }]
  'reauth-status': [payload: { accountId: number; needsReauth: boolean }]
}>()

const { t } = useI18n()

// Visible only for OpenAI OAuth accounts.
const visible = computed(() => props.account.platform === 'openai' && props.account.type === 'oauth')
const credentialGenerationKey = computed(() => buildOpenAICredentialGenerationKey(props.account))

const loading = ref(false)
const resetting = ref(false)
const error = ref<string | null>(null)
const data = ref<OpenAIQuotaUsage | null>(null)
const cachedData = ref<OpenAIQuotaUsage | null>(null)
const liveCodexCredits = ref<OpenAICredits | null | undefined>(undefined)
const resetMessage = ref<string | null>(null)
const resetWarning = ref<string | null>(null)
const showResetConfirm = ref(false)
const showResetCreditDetails = ref(false)
const reconciling = ref(false)
let requestGeneration = 0
onBeforeUnmount(() => { requestGeneration++ })
let reportedNeedsReauth = false
let reportedReauthAccountID = props.account.id

const reportReauthStatus = (needsReauth: boolean, force = false) => {
  const accountId = props.account.id
  if (!force && reportedReauthAccountID === accountId && reportedNeedsReauth === needsReauth) return
  reportedReauthAccountID = accountId
  reportedNeedsReauth = needsReauth
  emit('reauth-status', { accountId, needsReauth })
}

// Rehydrate the card from the persisted snapshot. Credits that already expired
// are dropped and the count is clamped to what remains: the snapshot has no
// freshness signal, so an unfiltered read would offer to consume credits that no
// longer exist. A snapshot claiming credits with no usable expiration left is
// treated as absent, which keeps the reset button gated on a live query.
const readCachedResetCredits = (account: Account): OpenAIQuotaUsage | null => {
  const cached = account.extra?.codex_reset_credit_snapshot
  if (!cached || typeof cached !== 'object' || Array.isArray(cached)) return null

  const { available_count: count, credits: rawCredits } = cached as {
    available_count?: unknown
    credits?: unknown
  }
  if (typeof count !== 'number' || !Number.isFinite(count)) return null

  const now = Date.now()
  const credits: { expires_at?: string }[] = []
  if (Array.isArray(rawCredits)) {
    for (const credit of rawCredits) {
      if (!credit || typeof credit !== 'object') continue
      const expiresAt = (credit as { expires_at?: unknown }).expires_at
      if (typeof expiresAt !== 'string' || expiresAt.trim() === '') continue
      const expiryTime = new Date(expiresAt).getTime()
      // Unparsable timestamps are kept: they are already rendered verbatim and
      // dropping them would silently understate the available count.
      if (!Number.isNaN(expiryTime) && expiryTime <= now) continue
      credits.push({ expires_at: expiresAt })
    }
  }
  const availableCount = Math.min(Math.max(count, 0), credits.length)
  // A snapshot that claimed credits but has none left is no longer informative;
  // report "unknown" so the operator re-queries instead of trusting it.
  if (count > 0 && availableCount <= 0) return null
  return {
    fetched_at: 0,
    rate_limit_reset_credits: {
      available_count: availableCount,
      credits
    }
  }
}

cachedData.value = readCachedResetCredits(props.account)
data.value = cachedData.value

// 影子账号的额度查询会 resolve 到母账号,但影子本身不支持重置(后端返回 409);
// 重置必须在母账号上进行。前端据此禁用影子的重置入口(外审 F6)。
const isShadow = computed(() => props.account.parent_account_id != null)

const availableResetCount = computed(() => data.value?.rate_limit_reset_credits?.available_count ?? 0)
const normalizeCredits = (credits?: Partial<OpenAICredits> | null): OpenAICredits | null => {
  if (typeof credits?.has_credits !== 'boolean' || typeof credits.unlimited !== 'boolean') return null
  return {
    has_credits: credits.has_credits,
    unlimited: credits.unlimited,
    balance: typeof credits.balance === 'string' ? credits.balance : null
  }
}
const codexCredits = computed(() => liveCodexCredits.value === undefined
  ? normalizeCredits(props.account.extra?.codex_credits_snapshot?.credits)
  : liveCodexCredits.value
)
const codexCreditsBalance = computed(() => {
  const credits = codexCredits.value
  if (!credits) return '—'
  if (credits.unlimited) return t('admin.accounts.openaiQuotaReset.codexCreditsUnlimited')
  if (!credits.has_credits) return '0'
  const raw = credits.balance?.trim()
  if (raw && /^[+]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?$/.test(raw) && Number.isFinite(Number(raw))) {
    return raw
  }
  return t('admin.accounts.openaiQuotaReset.codexCreditsAvailable')
})
const codexCreditsDisplay = computed(() => {
  const value = codexCreditsBalance.value
  return value.length > 12 && Number.isFinite(Number(value)) ? formatCompactNumber(Number(value)) : value
})
const codexCreditsTitle = computed(() => {
  const description = t('admin.accounts.openaiQuotaReset.codexCreditsTooltip')
  const at = liveCodexCredits.value === undefined
    ? props.account.extra?.codex_credits_snapshot?.fetched_at
    : data.value?.fetched_at
  const checked = at ? t('admin.accounts.openaiQuotaReset.pointsUpdatedAt', { time: formatDateTime(new Date(at * 1000)) }) : ''
  return [`${description} ${codexCreditsBalance.value}`, checked].filter(Boolean).join('\n')
})
// Prefer the live payload and fall back to the persisted snapshot only when the
// live state is unknown, so the count and the expirations never come from two
// different generations of the same data.
const resetCreditExpirations = computed(() =>
  ((data.value ?? cachedData.value)?.rate_limit_reset_credits?.credits ?? [])
    .map((credit) => credit.expires_at?.trim() ?? '')
    .filter((expiresAt) => expiresAt.length > 0)
    .sort(compareResetCreditExpiry)
)
const primaryResetCreditExpiry = computed(() => resetCreditExpirations.value[0] ?? '')
const hiddenResetCreditCount = computed(() => Math.max(resetCreditExpirations.value.length - 1, 0))
const canReset = computed(() => availableResetCount.value > 0 && !isShadow.value)

const resetCreditDetailsTitle = computed(() =>
  resetCreditExpirations.value
    .map((expiresAt) => formatResetCreditExpiry(expiresAt, 'full'))
    .join('\n')
)

const resetCreditDetailsToggleLabel = computed(() => {
  if (showResetCreditDetails.value) {
    return t('admin.accounts.openaiQuotaReset.collapseExpirations')
  }
  return t('admin.accounts.openaiQuotaReset.expandExpirations', { count: hiddenResetCreditCount.value })
})

const resetButtonTitle = computed(() => {
  if (isShadow.value) return t('admin.accounts.openaiQuotaReset.resetTooltipShadow')
  if (!data.value) return t('admin.accounts.openaiQuotaReset.resetTooltipNeedQuery')
  if (!canReset.value) return t('admin.accounts.openaiQuotaReset.resetTooltipNoCredits')
  return t('admin.accounts.openaiQuotaReset.resetTooltipReady')
})

// "次数" button doubles as the upstream-query trigger and the count display.
// Tooltip differs between "click to load" (no data yet) and "click to refresh".
const countButtonTitle = computed(() => {
  if (!data.value) return t('admin.accounts.openaiQuotaReset.countTooltipLoad')
  return t('admin.accounts.openaiQuotaReset.countTooltipRefresh')
})

const truncatedError = computed(() => {
  if (!error.value) return ''
  if (error.value === t('admin.accounts.autoResetCredit.pending')) return error.value
  return error.value.length > 80 ? `${error.value.slice(0, 80)}…` : error.value
})

const isPendingError = computed(() => error.value === t('admin.accounts.autoResetCredit.pending'))

const getResetCreditExpiryTime = (value: string): number => {
  const time = new Date(value).getTime()
  return Number.isNaN(time) ? Number.POSITIVE_INFINITY : time
}

const compareResetCreditExpiry = (a: string, b: string): number => {
  const diff = getResetCreditExpiryTime(a) - getResetCreditExpiryTime(b)
  if (diff !== 0) return diff
  return a.localeCompare(b)
}

const formatResetCreditExpiry = (value: string, style: 'short' | 'full'): string => {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value

  const options: Intl.DateTimeFormatOptions = {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit'
  }
  if (style === 'full') {
    options.year = 'numeric'
  }

  return new Intl.DateTimeFormat(undefined, options).format(date)
}

const extractErrorMessage = (e: unknown): string => {
  // The project's axios response interceptor (api/client.ts) flattens server
  // errors into { status, code, message, reason, ... } and re-rejects them, so
  // the message lives at the top level rather than under .response.data. Fall
  // back to the raw axios shape for the cancellation/network branches that
  // bypass the flattening, and finally to the generic i18n string.
  const err = e as {
    code?: string
    message?: string
    reason?: string
    response?: { data?: { code?: string; reason?: string; message?: string; error?: string } }
  }
  const reason = err?.reason || err?.code || err?.response?.data?.reason || err?.response?.data?.code
  if (reason === 'OPENAI_RESET_PENDING') return t('admin.accounts.autoResetCredit.pending')
  if (reason === 'OPENAI_RESET_COOLDOWN') return t('admin.accounts.autoResetCredit.cooldown')
  return (
    err?.message ||
    err?.reason ||
    err?.response?.data?.message ||
    err?.response?.data?.error ||
    t('common.error')
  )
}

const toggleResetCreditDetails = () => {
  if (hiddenResetCreditCount.value <= 0) return
  showResetCreditDetails.value = !showResetCreditDetails.value
}

const applyCodexCreditsFromUsage = (
  usage: OpenAIQuotaUsage | null | undefined,
  persisted: boolean
) => {
  if (!usage) return
  const credits = normalizeCredits(usage.credits)
  liveCodexCredits.value = credits
  if (!persisted) return
  emit('credits-updated', {
    accountId: props.account.id,
    snapshot: {
      credits,
      fetched_at: usage.fetched_at
    }
  })
}

const handleQuery = async () => {
  if (loading.value || resetting.value) return
  const generation = ++requestGeneration
  loading.value = true
  error.value = null
  resetMessage.value = null
  resetWarning.value = null
  showResetCreditDetails.value = false
  try {
    const result = await refreshOpenAIQuota(props.account.id)
    if (generation !== requestGeneration) return
    // The upstream read succeeded even when the snapshot write was rejected, so
    // the live count is always adopted. Only the persisted view is left alone,
    // which keeps the displayed expirations consistent with what is stored.
    data.value = result
    applyCodexCreditsFromUsage(result, result.credits_cache_persisted === true)
    if (result.cache_persisted) {
      cachedData.value = result
    } else {
      resetWarning.value = t('admin.accounts.openaiQuotaReset.refreshCachePersistFailed')
    }
    reportReauthStatus(false, true)
  } catch (e) {
    if (generation === requestGeneration) {
      if (isOpenAIQuotaReauthError(e)) reportReauthStatus(true)
      error.value = extractErrorMessage(e)
    }
  } finally {
    if (generation === requestGeneration) loading.value = false
  }
}

const openResetConfirm = () => {
  if (resetting.value || loading.value) return
  if (!canReset.value) {
    error.value = t('admin.accounts.openaiQuotaReset.noCreditsAvailable')
    return
  }
  showResetConfirm.value = true
}

const confirmReset = async () => {
  showResetConfirm.value = false
  if (resetting.value || loading.value) return
  if (!canReset.value) {
    error.value = t('admin.accounts.openaiQuotaReset.noCreditsAvailable')
    return
  }
  resetting.value = true
  const generation = ++requestGeneration
  error.value = null
  resetMessage.value = null
  resetWarning.value = null
  try {
    const result: OpenAIQuotaResetResult = await resetOpenAIQuota(props.account.id)
    if (generation !== requestGeneration) return
    showResetCreditDetails.value = false
    if (result.cache_refreshed && result.quota) {
      data.value = result.quota
      cachedData.value = result.quota
      applyCodexCreditsFromUsage(result.quota, true)
    } else {
      // A credit was consumed but the post-reset count could not be read back.
      // Whatever we still hold is one generation stale, so report the count as
      // unknown instead of letting a second consumption start from stale data.
      data.value = null
    }
    if (result.account) emit('account-updated', result.account)
    reportReauthStatus(false, true)

    if (result.warning_code === 'reset_credit_cache_refresh_failed') {
      resetWarning.value = t('admin.accounts.openaiQuotaReset.resetCacheRefreshFailed')
    } else if (result.warning_code === 'account_state_recovery_failed') {
      resetWarning.value = t('admin.accounts.openaiQuotaReset.resetAccountRecoveryFailed')
    } else if (result.warning_code === 'account_state_refresh_failed') {
      resetWarning.value = t('admin.accounts.openaiQuotaReset.resetAccountRefreshFailed')
    } else {
      resetMessage.value = t('admin.accounts.openaiQuotaReset.resetSuccess', {
        windows: result.windows_reset
      })
    }
  } catch (e) {
    if (generation === requestGeneration) {
      if (isOpenAIQuotaReauthError(e)) reportReauthStatus(true)
      error.value = extractErrorMessage(e)
    }
  } finally {
    if (generation === requestGeneration) resetting.value = false
  }
}

const handleReconcile = async () => {
  if (resetting.value || loading.value || reconciling.value) return
  reconciling.value = true
  const generation = ++requestGeneration
  error.value = null
  resetMessage.value = null
  resetWarning.value = null
  try {
    const result: OpenAIQuotaResetResult = await reconcileOpenAIQuotaReset(props.account.id)
    if (generation !== requestGeneration) return
    if (result.cache_refreshed && result.quota) {
      data.value = result.quota
      cachedData.value = result.quota
      applyCodexCreditsFromUsage(result.quota, true)
    } else {
      data.value = null
    }
    if (result.account) emit('account-updated', result.account)
    reportReauthStatus(false, true)
    resetMessage.value = t('admin.accounts.autoResetCredit.reconcileSuccess')
  } catch (e) {
    if (generation === requestGeneration) {
      if (isOpenAIQuotaReauthError(e)) reportReauthStatus(true)
      error.value = extractErrorMessage(e)
    }
  } finally {
    if (generation === requestGeneration) reconciling.value = false
  }
}

watch(
  [
    () => props.account.id,
    () => props.account.extra?.codex_reset_credit_snapshot,
    () => props.account.extra?.codex_credits_snapshot,
    () => credentialGenerationKey.value
  ],
  ([accountID, , , generationKey], previous) => {
    requestGeneration++
    const previousAccountID = previous?.[0]
    const previousGenerationKey = previous?.[3]
    if (previousAccountID !== accountID) {
      reportedReauthAccountID = Number(accountID)
      reportedNeedsReauth = false
    } else if (previous && previousGenerationKey !== generationKey) {
      reportReauthStatus(false)
    }
    // Account row may be reused across paginated lists; reset local state.
    cachedData.value = readCachedResetCredits(props.account)
    data.value = cachedData.value
    liveCodexCredits.value = undefined
    error.value = null
    resetMessage.value = null
    resetWarning.value = null
    loading.value = false
    resetting.value = false
    reconciling.value = false
    showResetConfirm.value = false
    showResetCreditDetails.value = false
  },
  { flush: 'sync' }
)

watch(
  resetCreditExpirations,
  () => {
    if (hiddenResetCreditCount.value <= 0) {
      showResetCreditDetails.value = false
    }
  }
)
</script>
