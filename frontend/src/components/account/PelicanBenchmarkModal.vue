<template>
  <BaseDialog :show="show" :title="t(`${prefix}.title`)" width="extra-wide" @close="close">
    <div v-if="show" class="pelican-benchmark min-w-0 space-y-4">
      <div class="flex border-b border-gray-200 dark:border-dark-600" role="tablist" :aria-label="t(`${prefix}.title`)">
        <button
          v-for="item in tabs" :id="`pelican-tab-${item}`" :key="item" type="button" role="tab"
          :aria-selected="tab === item" :aria-controls="`pelican-panel-${item}`" :tabindex="tab === item ? 0 : -1"
          class="min-h-11 min-w-0 flex-1 border-b-2 px-2 py-2 text-sm font-medium sm:flex-none sm:px-5"
          :class="tab === item ? 'border-primary-500 text-primary-600 dark:text-primary-400' : 'border-transparent text-gray-500 dark:text-gray-400'"
          :data-testid="`tab-${item}`" @click="tab = item" @keydown="navigateTabs($event, item)"
        >{{ t(`${prefix}.tabs.${item}`) }}</button>
      </div>

      <div v-if="error" role="alert" class="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300">{{ error }}</div>
      <div v-if="notice" role="status" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">{{ notice }}</div>
      <p v-if="busy" role="status" class="text-xs text-amber-700 dark:text-amber-300">{{ t(`${prefix}.${waitingForExit ? 'waitingForExit' : 'busy'}`) }}</p>

      <section :id="`pelican-panel-${tab}`" role="tabpanel" :aria-labelledby="`pelican-tab-${tab}`" :aria-busy="loading">
        <div v-if="tab === 'new'" class="mb-4 space-y-3 border-b border-gray-200 pb-4 dark:border-dark-600">
          <fieldset :disabled="busy" class="flex min-w-0 flex-wrap items-center gap-x-6 gap-y-2">
            <legend class="mb-2 text-sm font-medium text-gray-900 dark:text-gray-100">{{ t(`${prefix}.testTypes`) }}</legend>
            <label v-for="kind in testKinds" :key="kind" class="flex min-h-9 items-center gap-2 text-sm">
              <input v-model="selectedTestTypes" type="checkbox" :value="kind" :data-testid="`test-type-${kind}`">
              {{ t(`${prefix}.testNames.${kind}`) }}
            </label>
          </fieldset>
          <div v-if="selectedTestTypes.includes('pelican')" class="space-y-2">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <label for="intelligence-html-prompt" class="text-sm font-medium text-gray-900 dark:text-gray-100">{{ t(`${prefix}.htmlPrompt`) }}</label>
              <div class="flex flex-wrap gap-2">
                <button type="button" class="btn btn-secondary min-h-9 !py-1 text-xs" :disabled="busy" data-testid="prompt-3d" @click="htmlPrompt = DEFAULT_PELICAN_PROMPT">{{ t(`${prefix}.threeDPreset`) }}</button>
                <button type="button" class="btn btn-secondary min-h-9 !py-1 text-xs" :disabled="busy" data-testid="prompt-svg" @click="htmlPrompt = REALISTIC_SVG_PELICAN_PROMPT">{{ t(`${prefix}.svgPreset`) }}</button>
                <button type="button" class="btn btn-secondary min-h-9 !py-1 text-xs" :disabled="busy" data-testid="prompt-reset" @click="htmlPrompt = DEFAULT_PELICAN_PROMPT"><Icon name="refresh" size="sm" />{{ t(`${prefix}.resetPrompt`) }}</button>
              </div>
            </div>
            <textarea id="intelligence-html-prompt" v-model="htmlPrompt" class="input min-h-24 w-full resize-y text-sm" rows="3" :disabled="busy" :aria-invalid="htmlPromptLength > maxPromptCharacters || undefined" aria-describedby="intelligence-prompt-length" data-testid="html-prompt" />
            <p id="intelligence-prompt-length" class="text-right text-xs tabular-nums" :class="htmlPromptLength > maxPromptCharacters ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'" data-testid="prompt-length">{{ t(`${prefix}.promptLength`, { count: htmlPromptLength, max: maxPromptCharacters }) }}</p>
          </div>
          <details v-if="selectedTestTypes.includes('candy')" class="min-w-0 text-sm" data-testid="candy-problem">
            <summary class="cursor-pointer py-1 font-medium text-gray-900 dark:text-gray-100">{{ t(`${prefix}.candyProblemTitle`) }}</summary>
            <p class="mt-2 whitespace-pre-line text-gray-600 [overflow-wrap:anywhere] dark:text-gray-300">{{ t(`${prefix}.candyProblem`) }}</p>
          </details>
          <p v-if="settingsError" class="text-xs text-amber-700 dark:text-amber-300" role="status" data-testid="test-settings-error">{{ t(`${prefix}.${settingsError}`, { count: htmlPromptLength, max: maxPromptCharacters }) }}</p>
        </div>
        <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
          <span class="text-sm text-gray-500 dark:text-gray-400">{{ t(`${prefix}.count`, { count: tab === 'new' ? accounts.length : tab === 'history' ? historyTotal : rows.length }) }}</span>
          <div class="flex flex-wrap items-center gap-2">
            <template v-if="tab === 'new'">
              <label class="flex items-center gap-2 text-sm"><input type="checkbox" data-testid="select-all" :checked="allSelected" :indeterminate="selectedStartable.length > 0 && !allSelected" :disabled="busy || loading || loadingModels.size > 0 || !ready || !startable.length" @change="selectAll(($event.target as HTMLInputElement).checked)">{{ t(`${prefix}.selectAll`) }}</label>
              <button type="button" class="btn btn-primary" data-testid="start-selected" :disabled="!testSettingsValid || !ready || busy || loading || !selectedStartable.length" @click="start(selectedStartable)"><Icon name="play" size="sm" />{{ t(`${prefix}.startSelected`, { count: selectedStartable.length }) }}</button>
            </template>
            <Select v-else-if="tab === 'current'" v-model="filters.current" class="w-32" :options="filterOptions" :aria-label="t(`${prefix}.filter`)" data-testid="result-filter" />
            <button v-if="tab === 'new'" type="button" class="btn btn-primary" data-testid="start-all" :disabled="!testSettingsValid || !ready || busy || loading || loadingModels.size > 0 || !startable.length" @click="start(startable)">
              <Icon name="play" size="sm" />{{ t(`${prefix}.startAll`) }}
            </button>
            <button v-if="tab === 'current'" type="button" class="btn btn-secondary" data-testid="stop-all" :disabled="busy || !stoppable.length" @click="stop(stoppable, true)">
              <Icon name="xCircle" size="sm" />{{ t(`${prefix}.stopAll`) }}
            </button>
            <button type="button" class="btn btn-secondary h-11 w-11 !p-0" :title="t(`${prefix}.refresh`)" :aria-label="t(`${prefix}.refresh`)" :disabled="loading || busy" data-testid="refresh" @click="refresh">
              <Icon name="refresh" size="sm" :class="loading ? 'animate-spin' : ''" />
            </button>
          </div>
        </div>

        <div class="benchmark-row hidden gap-2 border-b border-gray-200 py-2 text-xs font-medium text-gray-500 dark:border-dark-600 dark:text-gray-400 lg:grid" aria-hidden="true">
          <span>{{ t(`${prefix}.name`) }}</span><span>{{ t(`${prefix}.plan`) }}</span><span>{{ t(`${prefix}.statusLabel`) }}</span><span>{{ t(`${prefix}.model`) }}</span><span>{{ t(`${prefix}.date`) }}</span><span>{{ t(`${prefix}.duration`) }}</span><span>{{ t(`${prefix}.result`) }}</span>
        </div>
        <p v-if="loading && !(tab === 'new' ? accounts.length : rows.length)" role="status" class="py-10 text-center text-sm text-gray-500">{{ t('common.loading') }}</p>
        <p v-else-if="!(tab === 'new' ? accounts.length : rows.length)" class="py-10 text-center text-sm text-gray-500 dark:text-gray-400">{{ t(`${prefix}.empty.${tab}`) }}</p>

        <template v-if="tab === 'new'">
          <div v-for="account in sortedAccounts" :key="account.id" class="benchmark-row grid items-center gap-2 border-b border-gray-100 py-2 text-sm dark:border-dark-700" :data-testid="`account-${account.id}`">
            <div class="account-name min-w-0 break-words font-medium text-gray-900 dark:text-gray-100">
              <label class="flex items-center gap-2"><input v-model="selectedIds" type="checkbox" :value="account.id" :disabled="busy || loading || !ready || !canStart(account)" :data-testid="`select-${account.id}`"><span>{{ account.name }}</span></label>
            </div>
            <span class="plan-label text-xs font-semibold text-primary-700 dark:text-primary-300">{{ planLabel(account.plan_type) }}</span>
            <span class="run-status text-xs text-gray-500 dark:text-gray-400">{{ t(`admin.accounts.status.${account.status}`) }}</span>
            <div class="model-select min-w-0">
              <Select v-model="models[account.id]" :options="modelOptions(account)" :loading="loadingModels.has(account.id)"
                :placeholder="loadingModels.has(account.id) ? t('common.loading') : t(`${prefix}.model`)"
                :aria-label="`${account.name}: ${t(`${prefix}.model`)}`"
                :disabled="busy || loading || loadingModels.has(account.id) || !hasAvailableTest(account.id) || !account.can_test"
                :data-testid="`model-${account.id}`" @update:model-value="manualModels.add(account.id)"
                @pointerdown="loadModels(account)" @focusin="loadModels(account)" />
              <button v-if="failedModels.has(account.id)" type="button" class="mt-1 text-left text-xs font-medium text-red-600 hover:underline dark:text-red-400"
                :disabled="busy || loading" :data-testid="`retry-models-${account.id}`" @click="loadModels(account)">
                {{ t(`${prefix}.modelsFailed`) }}
              </button>
            </div>
            <span class="hidden text-gray-400 lg:block">--</span><span class="hidden text-gray-400 lg:block">--</span>
            <button type="button" class="row-action btn btn-secondary h-11 w-11 !p-0" :title="t(`${prefix}.${canStart(account) ? 'start' : 'unavailable'}`)" :aria-label="`${account.name}: ${t(`${prefix}.start`)}`" :disabled="!testSettingsValid || !ready || busy || loading || !canStart(account)" :data-testid="`start-${account.id}`" @click="start([account])"><Icon name="play" size="sm" /></button>
          </div>
        </template>
        <template v-else>
          <div v-for="row in rows" :key="row.id" class="border-b border-gray-100 dark:border-dark-700" data-testid="result-row">
            <div class="benchmark-row grid items-center gap-2 py-2 text-sm">
              <div class="account-name min-w-0 break-words font-medium text-gray-900 dark:text-gray-100">{{ row.main.account_name }}</div>
              <span class="plan-label text-xs font-semibold text-primary-700 dark:text-primary-300">{{ planLabel(accounts.find(account => account.id === row.main.account_id)?.plan_type ?? null) }}</span>
              <span class="run-status min-w-0 text-xs" :class="statusClass(row.state)" :title="row.members.map(run => `${t(`${prefix}.testNames.${testType(run)}`)}: ${run.error_code ? errorLabel(run.error_code) : t(`${prefix}.status.${run.status}`)}`).join('\n')">{{ t(`${prefix}.status.${row.state.status}`) }}</span>
              <span class="model-select min-w-0 break-all text-xs text-gray-700 dark:text-gray-300">{{ row.main.model }}</span>
              <time class="run-date min-w-0 break-words text-xs text-gray-500 dark:text-gray-400" :datetime="row.main.created_at">{{ formatDate(row.main.created_at) }}</time>
              <span class="run-duration text-xs tabular-nums text-gray-500 dark:text-gray-400" :title="row.members.map(run => `${t(`${prefix}.testNames.${testType(run)}`)}: ${formatDuration(run)}`).join('\n')">{{ formatDuration(row.duration) }}</span>
              <div class="row-action paired-results" :class="{ 'has-candy': row.members.some(run => testType(run) === 'candy') }">
                <div v-for="run in row.members" :key="run.id" class="test-result flex min-w-0 flex-col items-center gap-1" :class="`test-result-${testType(run)}`" :data-testid="`run-${run.id}`">
                <button v-if="active(run)" type="button" class="btn btn-secondary h-11 w-11 !p-0" :disabled="busy" :title="t(`${prefix}.stop`)" :aria-label="`${run.account_name}: ${t(`${prefix}.stop`)}`" :data-testid="`stop-${run.id}`" @click="stop([run])"><Icon name="xCircle" size="sm" /></button>
                <CandyResult v-else-if="run.status === 'succeeded' && testType(run) === 'candy'" :run="run" compact />
                <PelicanResultPreview v-else-if="run.status === 'succeeded' && run.html_bytes > 0" :id="run.id" :title="`${run.account_name}: ${t(`${prefix}.preview`)}`" />
                <Icon v-else :name="run.status === 'failed' ? 'exclamationCircle' : 'clock'" size="sm" class="m-3 text-gray-400" :title="(run.error_code ? errorLabel(run.error_code) : '') || t(`${prefix}.status.${run.status}`)" />
                <div v-if="tab === 'current' && followupAction(run)" class="flex items-center gap-1">
                  <button type="button" class="btn btn-primary min-h-10 text-sm font-semibold" :class="testType(run) === 'candy' ? 'h-10 w-10 !p-0' : '!px-4 !py-2'" :title="t(`${prefix}.${followupAction(run)}`)" :aria-label="`${t(`${prefix}.testNames.${testType(run)}`)}: ${t(`${prefix}.${followupAction(run)}`)}`" :disabled="busy || loading" :data-testid="`${followupAction(run)}-${run.id}`" @click="restart(run, followupAction(run)!)"><Icon :name="followupAction(run) === 'continue' ? 'play' : 'refresh'" size="sm" /><template v-if="testType(run) !== 'candy'">{{ t(`${prefix}.${followupAction(run)}`) }}</template></button>
                  <button v-if="canContinuePartial(run)" type="button" class="btn btn-secondary h-10 w-10 !p-0" :disabled="busy || loading" :title="t(`${prefix}.retry`)" :aria-label="`${run.account_name}: ${t(`${prefix}.retry`)}`" :data-testid="`retry-${run.id}`" @click="restart(run, 'retry')"><Icon name="refresh" size="sm" /></button>
                </div>
                </div>
              </div>
            </div>
            <template v-for="run in row.members" :key="`error-${run.id}`"><p v-if="run.error_code" class="pb-2 text-xs text-red-600 [overflow-wrap:anywhere] dark:text-red-400">{{ t(`${prefix}.testNames.${testType(run)}`) }}: {{ errorLabel(run.error_code) }}<span v-if="run.error_message" class="mt-1 block whitespace-pre-wrap">{{ errorDetail(run.error_message) }}</span><span v-else-if="run.error_code.startsWith('upstream_')" class="mt-1 block">{{ t(`${prefix}.errors.no_upstream_detail`) }}</span></p></template>
          </div>
        </template>

        <div v-if="tab === 'history' && historyPages > 1" class="mt-4 flex items-center justify-center gap-3">
          <button type="button" class="btn btn-secondary h-11 w-11 !p-0" :disabled="loading || historyPage <= 1" :title="t(`${prefix}.previous`)" :aria-label="t(`${prefix}.previous`)" data-testid="history-previous" @click="loadHistory(historyPage - 1)"><Icon name="chevronLeft" size="sm" /></button>
          <span class="text-sm tabular-nums text-gray-500">{{ historyPage }} / {{ historyPages }}</span>
          <button type="button" class="btn btn-secondary h-11 w-11 !p-0" :disabled="loading || historyPage >= historyPages" :title="t(`${prefix}.next`)" :aria-label="t(`${prefix}.next`)" data-testid="history-next" @click="loadHistory(historyPage + 1)"><Icon name="chevronRight" size="sm" /></button>
        </div>
      </section>
    </div>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import PelicanResultPreview from './PelicanResultPreview.vue'
import CandyResult from './CandyResult.vue'
import {
  preferredPelicanModel, DEFAULT_PELICAN_PROMPT, REALISTIC_SVG_PELICAN_PROMPT, getPelicanAccounts, getPelicanCurrent, getPelicanHistory,
  getPelicanModels, isPelicanTextModelCandidate, getPelicanResult, restartPelicanTest, startPelicanTests, stopPelicanTests, stopAllPelicanTests, PelicanPartialStartError,
  type PelicanBenchmarkAccount, type PelicanBenchmarkRun, type PelicanBenchmarkTestType, type PelicanBenchmarkSkipped
} from '@/api/admin/pelicanBenchmark'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ (event: 'close'): void }>()
const { t, locale } = useI18n()
const prefix = 'admin.accounts.pelicanBenchmark'
const settingsKey = 'xiass:intelligence-test:settings:v1'
const testKinds: PelicanBenchmarkTestType[] = ['pelican', 'candy']
const selectedTestTypes = ref<PelicanBenchmarkTestType[]>(['pelican'])
const htmlPrompt = ref(DEFAULT_PELICAN_PROMPT)
// Older versions persisted built-in prompts even when only the test types changed.
const previousPresets = new Set([
  '创建一个HTML，内容是用SVG绘制一个鹈鹕骑自行车的2D动画，你不能进行任何测试，调用skills，网络检索，直接生成',
  '创建一个完整 HTML，展示一只鹈鹕骑自行车的 3D 动画。测试渲染器已提供全局 window.THREE，请直接使用标准 THREE 全局 API。不要使用 import、模块脚本、CDN、外部脚本或外部素材，所有几何、材质、光照、动画和样式都写在 HTML 内。画面应完整、持续运动并自适应窗口大小。你不能进行任何测试、调用 skills 或网络检索，直接输出完整 HTML。',
  'Create a complete HTML document showing a 3D animation of a pelican riding a bicycle. The test renderer already provides the global window.THREE; use the standard THREE global API directly. Do not use imports, module scripts, CDNs, external scripts or external assets. Include all geometry, materials, lighting, animation and styles in the HTML. Keep the scene fully visible, continuously animated and responsive to the window size. Do not run tests, invoke skills or browse the web. Output the complete HTML directly.',
])
try {
  const saved = JSON.parse(localStorage.getItem(settingsKey) || 'null')
  if (saved && Array.isArray(saved.test_types) && saved.test_types.every((kind: unknown) => kind === 'pelican' || kind === 'candy')) {
    selectedTestTypes.value = [...new Set<PelicanBenchmarkTestType>(saved.test_types)]
  }
  if (typeof saved?.prompt === 'string' && !previousPresets.has(saved.prompt)) htmlPrompt.value = saved.prompt
} catch { /* Storage may be unavailable; defaults remain usable. */ }
watch([selectedTestTypes, htmlPrompt], () => {
  try {
    const prompt = htmlPrompt.value === DEFAULT_PELICAN_PROMPT ? undefined : htmlPrompt.value
    localStorage.setItem(settingsKey, JSON.stringify({ test_types: selectedTestTypes.value, prompt }))
  } catch { /* Settings persistence is optional. */ }
}, { deep: true })
const maxPromptCharacters = 8000
// Match the backend's rune count; HTML maxlength counts UTF-16 units instead.
const htmlPromptLength = computed(() => [...htmlPrompt.value].length)
const settingsError = computed(() => {
  if (!selectedTestTypes.value.length) return 'testRequired'
  if (!selectedTestTypes.value.includes('pelican')) return ''
  if (htmlPromptLength.value > maxPromptCharacters) return 'promptTooLong'
  return htmlPrompt.value.trim().length ? '' : 'promptRequired'
})
const testSettingsValid = computed(() => !settingsError.value)
const tabs = ['new', 'current', 'history'] as const
type Tab = typeof tabs[number]
const tab = ref<Tab>('new')
const accounts = ref<PelicanBenchmarkAccount[]>([])
const models = ref<Record<number, string>>({})
const selectedIds = ref<number[]>([])
const filters = ref<{ current: '' | 'succeeded'; history: '' | 'succeeded' }>({ current: '', history: '' })
const filterOptions = computed(() => [{ value: '', label: t(`${prefix}.allResults`) }, { value: 'succeeded', label: t(`${prefix}.passed`) }])
const waitingForExit = ref(false)
const current = ref<PelicanBenchmarkRun[]>([])
const history = ref<PelicanBenchmarkRun[]>([])
const historyPage = ref(1)
const historyPages = ref(0)
const historyTotal = ref(0)
const ready = ref(false)
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const now = ref(Date.now())
let clockTimer: ReturnType<typeof setInterval> | undefined
let session = 0
let controller = new AbortController()
let currentRequest: AbortController | undefined
let readVersion = 0
let currentVersion = 0
let pollTimer: ReturnType<typeof setTimeout> | undefined
const manualModels = new Set<number>()
const loadedModels = new Set<number>()
const failedModels = ref(new Set<number>())
const loadingModels = ref(new Set<number>())
const modelConcurrency = 4
let modelRequest = new AbortController()
let modelQueue: { account: PelicanBenchmarkAccount; selection: string | undefined }[] = []
let activeModelRequests = 0

const active = (run: PelicanBenchmarkRun) => ['queued', 'running', 'canceling'].includes(run.status)
const testType = (run: PelicanBenchmarkRun) => run.test_type ?? 'pelican'
const canContinuePartial = (run: PelicanBenchmarkRun) => testType(run) === 'pelican' && run.html_bytes > 0 && (run.status === 'interrupted' ||
  (run.status === 'failed' && ['upstream_incomplete', 'upstream_stream_error', 'timeout'].includes(run.error_code)))
const followupAction = (run: PelicanBenchmarkRun): 'continue' | 'retry' | undefined => testType(run) === 'candy'
  ? (!active(run) ? 'retry' : undefined)
  : run.status === 'canceled' || canContinuePartial(run) ? 'continue' : run.status === 'failed' || run.status === 'interrupted' ? 'retry' : undefined
const hasAvailableTest = (id: number) => selectedTestTypes.value.some(kind => !current.value.some(run => run.account_id === id && testType(run) === kind && active(run)))
const canStart = (account: PelicanBenchmarkAccount) => account.can_test && hasAvailableTest(account.id) && account.model_ids.includes(models.value[account.id])
const startable = computed(() => accounts.value.filter(canStart))
const selectedStartable = computed(() => startable.value.filter(account => selectedIds.value.includes(account.id)))
const allSelected = computed(() => startable.value.length > 0 && selectedStartable.value.length === startable.value.length)
function selectAll(checked: boolean) { selectedIds.value = checked ? startable.value.map(account => account.id) : [] }
const stoppable = computed(() => current.value.filter(active))
function planRank(plan: string | null | undefined) {
  const normalized = plan?.toLowerCase().replace(/[\s_-]/g, '')
  return ({ pro: 0, prolite: 1, plus: 2, team: 3 } as Record<string, number>)[normalized ?? ''] ?? 4
}
const sortedAccounts = computed(() => [...accounts.value].sort((a, b) => planRank(a.plan_type) - planRank(b.plan_type) || a.id - b.id))
const pairKey = (run: PelicanBenchmarkRun) => JSON.stringify([run.batch_id, run.account_id, run.model])
const rows = computed(() => {
  const groups = new Map<string, PelicanBenchmarkRun[]>()
  for (const run of tab.value === 'history' ? history.value : current.value) {
    const id = pairKey(run)
    const group = groups.get(id) ?? []
    group.push(run)
    groups.set(id, group)
  }
  return [...groups].map(([id, members]) => {
    members.sort((a, b) => Number(testType(a) === 'pelican') - Number(testType(b) === 'pelican'))
    const main = members.find(run => testType(run) === 'pelican') ?? members[0]
    const state = members.find(active) ?? members.find(run => run.status !== 'succeeded' || (testType(run) === 'candy' && run.passed !== true)) ?? main
    const duration = members.find(active) ?? members.reduce((a, b) => (a.duration_ms ?? 0) >= (b.duration_ms ?? 0) ? a : b)
    return { id, members, main, state, duration }
  }).filter(row => tab.value !== 'current' || !filters.value.current || row.members.every(run => run.status === 'succeeded' && (testType(run) !== 'candy' || run.passed === true)))
    .sort((a, b) => planRank(accounts.value.find(item => item.id === a.main.account_id)?.plan_type) - planRank(accounts.value.find(item => item.id === b.main.account_id)?.plan_type))
})
const planLabel = (plan: string | null) => plan?.trim().toUpperCase() || '--'

function errorLabel(code: string) {
  const http = /^upstream_http_(\d{3})$/.exec(code)
  const known = ['account_unavailable', 'ineligible', 'free_plan', 'unknown_plan', 'unsupported_auth_mode', 'model_not_supported', 'upstream_failed', 'html_too_large', 'invalid_html', 'timeout', 'runner_interrupted', 'runner_panic', 'account_access_denied', 'account_not_found']
  const upstream = ['upstream_http_400', 'upstream_http_401', 'upstream_http_403', 'upstream_http_404', 'upstream_http_408', 'upstream_http_429', 'upstream_http_500', 'upstream_http_502', 'upstream_http_503', 'upstream_http_504', 'upstream_network_error', 'upstream_stream_error', 'upstream_incomplete']
  const continuation = ['upstream_client_upgrade_required', 'continuation_source_unavailable', 'invalid_continuation_source']
  const label = t(`${prefix}.errors.${known.includes(code) || upstream.includes(code) || continuation.includes(code) ? code : 'unknown'}`)
  return http ? `HTTP ${http[1]} · ${label}` : label
}

function errorDetail(message: string) {
  const cause = /^cause=([a-z_]+);(?: protocol=[a-z]+; (?:status|stop_reason|finish_reason|finishReason)=[A-Za-z_]+;)? terminal=(?:missing|received)$/.exec(message)?.[1]
  const known = ['output_limit', 'html_incomplete', 'terminal_missing', 'stop_reason_missing', 'stream_error']
  return cause && known.includes(cause) ? t(`${prefix}.errors.${cause}`) : message
}

function cancelModelLoads() {
  modelRequest.abort()
  modelQueue = []
  activeModelRequests = 0
  loadingModels.value.clear()
  loadedModels.clear()
  failedModels.value.clear()
}

function loadModels(account: PelicanBenchmarkAccount, selection = models.value[account.id]) {
  if (!props.show || tab.value !== 'new' || modelRequest.signal.aborted || busy.value || !account.can_test || loadedModels.has(account.id) || loadingModels.value.has(account.id)) return
  account.model_ids = []
  models.value[account.id] = ''
  failedModels.value.delete(account.id)
  loadingModels.value.add(account.id)
  modelQueue.push({ account, selection })
  drainModelQueue()
}

function drainModelQueue() {
  while (!modelRequest.signal.aborted && activeModelRequests < modelConcurrency && modelQueue.length) {
    const job = modelQueue.shift()!
    ++activeModelRequests
    void fetchModels(job.account, job.selection, modelRequest.signal)
  }
}

async function fetchModels(account: PelicanBenchmarkAccount, selection: string | undefined, signal: AbortSignal) {
  try {
    const ids = (await getPelicanModels(account.id, signal)).filter(isPelicanTextModelCandidate)
    if (signal.aborted) return
    account.model_ids = [...new Set(ids)]
    if (manualModels.has(account.id) && selection && ids.includes(selection)) {
      models.value[account.id] = selection
    } else {
      manualModels.delete(account.id)
      models.value[account.id] = preferredPelicanModel(account.model_ids, account.platform)
    }
    loadedModels.add(account.id)
  } catch {
    if (!signal.aborted) failedModels.value.add(account.id)
  } finally {
    if (!signal.aborted) {
      loadingModels.value.delete(account.id)
      --activeModelRequests
      drainModelQueue()
    }
  }
}

function mergeCurrent(items: PelicanBenchmarkRun[]) {
  current.value = uniqueAccountTests([...current.value, ...items])
}

function uniqueAccountTests(items: PelicanBenchmarkRun[]) {
  const selected = new Map<string, PelicanBenchmarkRun>()
  for (const run of items) {
    const identity = `${run.account_id}:${testType(run)}`
    const old = selected.get(identity)
    if (!old || old.id === run.id || run.source_id === old.id || (active(run) && !active(old)) ||
      (active(run) === active(old) && old.source_id !== run.id && run.created_at > old.created_at)) selected.set(identity, run)
  }
  return [...selected.values()]
}

function statusClass(run: PelicanBenchmarkRun) {
  const status = run.status
  if (status === 'succeeded' && testType(run) === 'candy' && run.passed !== true) return run.passed === false ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'
  if (status === 'succeeded') return 'text-emerald-700 dark:text-emerald-400'
  if (status === 'failed') return 'text-red-600 dark:text-red-400'
  if (status === 'running') return 'text-primary-600 dark:text-primary-400'
  if (status === 'queued' || status === 'canceling') return 'text-amber-700 dark:text-amber-400'
  return 'text-gray-500 dark:text-gray-400'
}

function modelOptions(account: PelicanBenchmarkAccount) {
  return account.model_ids.map(value => ({ value, label: value }))
}

function formatDate(value: string) {
  const date = new Date(value)
  return Number.isFinite(date.getTime()) ? date.toLocaleString(locale.value, { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' }) : '--'
}

function formatDuration(run: PelicanBenchmarkRun) {
  const ms = (run.status === 'running' || run.status === 'canceling') && run.started_at
    ? Math.max(0, now.value - Date.parse(run.started_at)) : run.duration_ms
  return ms !== null && Number.isFinite(ms) && ms >= 0 ? t(`${prefix}.seconds`, { seconds: (ms / 1000).toFixed(1) }) : '--'
}

function message(cause: unknown, key = 'loadFailed') {
  const status = (cause as { status?: number; response?: { status?: number } })?.status ?? (cause as { response?: { status?: number } })?.response?.status
  return t(`${prefix}.${status === 404 || status === 501 ? 'notConnected' : key}`)
}

function cancelPoll() {
  clearTimeout(pollTimer)
  pollTimer = undefined
}

function schedulePoll() {
  cancelPoll()
  if (!props.show || controller.signal.aborted || tab.value !== 'current' || document.hidden || busy.value || !current.value.some(active)) return
  pollTimer = setTimeout(() => void loadCurrent(), 3_000)
}

async function loadCurrent(discover = false) {
  cancelPoll()
  currentRequest?.abort()
  const request = new AbortController()
  currentRequest = request
  const version = ++currentVersion
  const ownSession = session
  try {
    const result = await getPelicanCurrent(request.signal, [...new Set(current.value.map(run => run.batch_id))], discover)
    if (session !== ownSession || request.signal.aborted || version !== currentVersion) return false
    current.value = uniqueAccountTests(result.items)
    schedulePoll()
    return true
  } catch (cause) {
    if (session === ownSession && !request.signal.aborted && version === currentVersion) error.value = message(cause)
    return false
  }
}

async function refresh() {
  if (busy.value) return
  if (tab.value === 'history') return loadHistory(historyPage.value)
  const version = ++readVersion
  const ownSession = session
  const signal = controller.signal
  loading.value = true
  error.value = ''
  try {
    if (tab.value === 'new') {
      ready.value = false
      cancelModelLoads()
      const previousModels = models.value
      models.value = {}
      for (const account of accounts.value) account.model_ids = []
      const result = await getPelicanAccounts(signal)
      if (ownSession !== session || version !== readVersion || signal.aborted) return
      accounts.value = result.items.map(account => ({ ...account, model_ids: [] }))
      modelRequest = new AbortController()
      for (const account of accounts.value) loadModels(account, previousModels[account.id])
    }
    const success = await loadCurrent(true)
    if (ownSession === session && version === readVersion && !signal.aborted) ready.value = success === true
  } catch (cause) {
    if (ownSession === session && version === readVersion && !signal.aborted) error.value = message(cause)
  } finally {
    if (ownSession === session && version === readVersion) loading.value = false
  }
}

async function loadHistory(page: number) {
  const version = ++readVersion
  const ownSession = session
  const signal = controller.signal
  loading.value = true
  error.value = ''
  try {
    const result = await getPelicanHistory(page, signal, 'succeeded')
    if (ownSession !== session || version !== readVersion || signal.aborted) return
    const completedPairs = new Set(result.items.filter(run => run.status === 'succeeded').map(pairKey))
    history.value = result.items.filter(run => completedPairs.has(pairKey(run)))
    historyPage.value = result.page
    historyPages.value = result.pages
    historyTotal.value = result.total
  } catch (cause) {
    if (ownSession === session && version === readVersion && !signal.aborted) error.value = message(cause)
  } finally {
    if (ownSession === session && version === readVersion) loading.value = false
  }
}

async function mutate(operation: (signal: AbortSignal) => Promise<{ items: PelicanBenchmarkRun[]; skipped?: PelicanBenchmarkSkipped[] }>, failureKey: string) {
  if (busy.value || controller.signal.aborted) return
  const ownSession = session
  const signal = controller.signal
  busy.value = true
  error.value = ''
  cancelPoll()
  currentRequest?.abort()
  ++currentVersion
  try {
    const result = await operation(signal)
    if (ownSession !== session || signal.aborted) return
    mergeCurrent(result.items)
    notice.value = result.skipped?.length ? t(`${prefix}.skipped`, { count: result.skipped.length }) : ''
    if (result.items.length) tab.value = 'current'
  } catch (cause) {
    if (ownSession === session && !signal.aborted) {
      if (cause instanceof PelicanPartialStartError) {
        mergeCurrent(cause.items)
        if (cause.items.length) tab.value = 'current'
        error.value = message(cause.cause, cause.items.length ? 'partialStart' : failureKey)
      } else error.value = cause instanceof Error && cause.message === 'pelican_stop_wait_timeout' ? t(`${prefix}.stopWaitTimeout`) : message(cause, failureKey)
      ready.value = false
    }
  } finally {
    if (ownSession === session && !signal.aborted) {
      busy.value = false
      schedulePoll()
    }
  }
}

async function start(selected: PelicanBenchmarkAccount[]) {
  if (!ready.value || busy.value || loading.value || !testSettingsValid.value) return
  const tests = selected.filter(canStart).map(account => ({ account_id: account.id, model: models.value[account.id] }))
  if (!tests.length) return
  const test_types = testKinds.filter(kind => selectedTestTypes.value.includes(kind))
  const prompt = test_types.includes('pelican') && htmlPrompt.value !== DEFAULT_PELICAN_PROMPT ? htmlPrompt.value : undefined
  const legacyDefaults = test_types.length === 1 && test_types[0] === 'pelican' && prompt === undefined
  await mutate(signal => legacyDefaults ? startPelicanTests(tests, signal) : startPelicanTests(tests, signal, { test_types, ...(prompt === undefined ? {} : { prompt }) }), 'startFailed')
}

async function stop(selected: PelicanBenchmarkRun[], all = false) {
  const ids = selected.filter(active).map(run => run.id)
  if (!ids.length) return
  await mutate(async signal => {
    if (!all) return stopPelicanTests(ids, signal)
    await stopAllPelicanTests(signal)
    return getPelicanCurrent(signal, [...new Set(current.value.map(run => run.batch_id))])
  }, 'stopFailed')
}

function waitForPoll(signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    const abort = () => { clearTimeout(timer); reject(new DOMException('Aborted', 'AbortError')) }
    const timer = setTimeout(() => { signal.removeEventListener('abort', abort); resolve() }, 1000)
    if (signal.aborted) abort()
    else signal.addEventListener('abort', abort, { once: true })
  })
}

async function restart(run: PelicanBenchmarkRun, action: 'continue' | 'retry') {
  await mutate(async parentSignal => {
    const waiting = new AbortController()
    const signal = waiting.signal
    const abort = () => waiting.abort()
    parentSignal.addEventListener('abort', abort, { once: true })
    let timer: ReturnType<typeof setTimeout> | undefined
    waitingForExit.value = true
    try {
      const deadline = new Promise<never>((_, reject) => {
        timer = setTimeout(() => {
          reject(new Error('pelican_stop_wait_timeout'))
          waiting.abort()
        }, 30_000)
      })
      await Promise.race([deadline, (async () => {
      // Discover other batches too: the selected source may already have an active successor.
      const snapshot = await getPelicanCurrent(signal, [...new Set(current.value.map(item => item.batch_id))], true)
      if (signal.aborted) throw new DOMException('Aborted', 'AbortError')
      mergeCurrent(snapshot.items)
      const pending = new Map(snapshot.items.filter(item => item.account_id === run.account_id && testType(item) === testType(run) && active(item)).map(item => [item.id, item]))
      const source = await getPelicanResult(run.id, signal)
      if (signal.aborted) throw new DOMException('Aborted', 'AbortError')
      if (active(source)) pending.set(source.id, source)
      const stopIds = [...pending.values()].filter(item => item.status !== 'canceling').map(item => item.id)
      if (stopIds.length) {
        const stopped = await stopPelicanTests(stopIds, signal)
        if (signal.aborted) throw new DOMException('Aborted', 'AbortError')
        mergeCurrent(stopped.items)
        for (const item of stopped.items) if (!active(item)) pending.delete(item.id)
      }
      while (pending.size) {
        await waitForPoll(signal)
        const results = await Promise.all([...pending.keys()].map(id => getPelicanResult(id, signal)))
        if (signal.aborted) throw new DOMException('Aborted', 'AbortError')
        mergeCurrent(results)
        for (const item of results) if (!active(item)) pending.delete(item.id)
      }
      if (signal.aborted) throw new DOMException('Aborted', 'AbortError')
      })()])
      clearTimeout(timer)
      if (parentSignal.aborted) throw new DOMException('Aborted', 'AbortError')
      waitingForExit.value = false
      return await restartPelicanTest(run.id, action, parentSignal)
    } finally {
      clearTimeout(timer)
      parentSignal.removeEventListener('abort', abort)
      waiting.abort()
      if (!parentSignal.aborted) waitingForExit.value = false
    }
  }, 'startFailed')
}

function dispose() {
  ++session
  ++readVersion
  ++currentVersion
  controller.abort()
  cancelModelLoads()
  currentRequest?.abort()
  cancelPoll()
  clearInterval(clockTimer)
  current.value = []
  history.value = []
}

function close() {
  dispose()
  emit('close')
}

function navigateTabs(event: KeyboardEvent, item: Tab) {
  const index = tabs.indexOf(item)
  const next = event.key === 'ArrowRight' ? (index + 1) % tabs.length : event.key === 'ArrowLeft' ? (index + tabs.length - 1) % tabs.length : event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 : -1
  if (next < 0) return
  event.preventDefault()
  tab.value = tabs[next]
  ;(event.currentTarget as HTMLElement).parentElement?.querySelectorAll<HTMLButtonElement>('[role="tab"]')[next]?.focus()
}

watch(tab, () => {
  cancelPoll()
  cancelModelLoads()
  currentRequest?.abort()
  ++currentVersion
  ++readVersion
  loading.value = false
  if (props.show && !controller.signal.aborted && !busy.value) void refresh()
}, { flush: 'sync' })

watch(() => filters.value.history, () => {
  history.value = []
  historyPage.value = 1
  historyPages.value = 0
  historyTotal.value = 0
  if (props.show && tab.value === 'history') void loadHistory(1)
})

watch(() => props.show, show => {
  dispose()
  if (!show) return
  controller = new AbortController()
  now.value = Date.now()
  clockTimer = setInterval(() => { if (!document.hidden) now.value = Date.now() }, 1000)
  accounts.value = []
  current.value = []
  history.value = []
  models.value = {}
  manualModels.clear()
  selectedIds.value = []
  filters.value = { current: '', history: '' }
  waitingForExit.value = false
  notice.value = ''
  ready.value = false
  busy.value = false
  historyPage.value = 1
  historyPages.value = 0
  historyTotal.value = 0
  error.value = ''
  if (tab.value === 'new') void refresh()
  else tab.value = 'new'
}, { immediate: true })

function onVisibilityChange() {
  cancelPoll()
  if (document.hidden) {
    currentRequest?.abort()
  } else if (props.show && !controller.signal.aborted && tab.value === 'current' && !busy.value && current.value.some(active)) {
    void refresh()
  }
}

onMounted(() => document.addEventListener('visibilitychange', onVisibilityChange))
onUnmounted(() => {
  dispose()
  document.removeEventListener('visibilitychange', onVisibilityChange)
})
</script>

<style scoped>
.benchmark-row {
  grid-template-columns: minmax(0, 1fr) 64px 44px;
  grid-template-areas: 'name name plan' 'model model model' 'status duration duration' 'date date date' 'action action action';
}
.account-name { grid-area: name; overflow-wrap: anywhere; }
.plan-label { grid-area: plan; text-align: right; }
.model-select { grid-area: model; }
.run-status { grid-area: status; }
.run-date { grid-area: date; }
.run-duration { grid-area: duration; }
.row-action { grid-area: action; }
.paired-results { display: flex; align-items: center; justify-content: flex-end; gap: 12px; min-width: 0; }
.test-result-candy { flex: 0 1 auto; max-width: 156px; overflow-wrap: anywhere; }
.test-result-pelican { min-width: 0; max-width: 220px; }
.paired-results.has-candy .test-result-pelican { flex: 1 0 132px; container-type: inline-size; }
.paired-results.has-candy :deep(.preview-shell) { width: 100%; height: auto; aspect-ratio: 1100 / 690; }
.paired-results.has-candy :deep(.thumbnail-frame) { transform: scale(min(.2, calc(100cqw / 1100px))); }
.pelican-benchmark :deep(.select-trigger) { min-height: 44px; border-radius: 8px; }
.pelican-benchmark button:focus-visible { outline: 2px solid var(--color-primary-500, #0ea5e9); outline-offset: 2px; }
@media (min-width: 1024px) {
  .benchmark-row { grid-template-columns: minmax(0, 1.5fr) 64px 64px minmax(0, 1fr) minmax(0, 1fr) 64px minmax(280px, 34%); grid-template-areas: none; }
  .account-name, .plan-label, .model-select, .row-action, .run-status, .run-date, .run-duration { grid-area: auto; }
  .plan-label { text-align: left; }
}
</style>
