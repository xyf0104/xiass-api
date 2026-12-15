<template>
  <section class="registration min-w-0 text-gray-900 dark:text-gray-100" data-testid="registration-workspace">
    <div class="registration-flow min-w-0">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <div class="min-w-0">
          <h2 class="text-base font-semibold">账号注册</h2>
          <p class="mt-1 truncate text-xs text-gray-600 dark:text-gray-300" :title="email">{{ email || '尚未选择邮箱' }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <button v-if="active" type="button" class="btn btn-secondary btn-sm" :disabled="busy" data-testid="registration-stop" @click="stop">
            <Icon name="x" size="sm" />停止
          </button>
          <button v-if="active && !armed && job?.status === 'waiting'" type="button" class="btn btn-primary btn-sm" :disabled="busy" @click="resume">
            <Icon name="play" size="sm" />继续验证
          </button>
          <button v-if="!active" type="button" class="btn btn-primary btn-sm" data-testid="registration-start"
            :disabled="!ready || busy || refreshing || selecting || !email || !configured || registered" @click="start">
            <Icon :name="busy ? 'refresh' : registered ? 'check' : 'play'" :class="{ 'animate-spin': busy }" size="sm" />
            {{ registered ? '已注册' : job?.status === 'failed' && job.email === email ? '重新注册' : '开始注册' }}
          </button>
        </div>
      </header>
      <ol class="steps" aria-label="注册进度">
        <li v-for="([first, second], index) in labels" :key="index" :data-status="registered ? 'completed' : nodes[index]?.status || 'pending'"
          :aria-current="active && job?.current_node === nodes[index]?.key ? 'step' : undefined">
          <span class="step-index">
            <Icon v-if="registered || nodes[index]?.status === 'completed'" name="check" size="sm" :stroke-width="2.5" />
            <Icon v-else-if="['failed', 'cancelled'].includes(nodes[index]?.status)" name="x" size="sm" />
            <Icon v-else-if="['running', 'waiting'].includes(nodes[index]?.status)" name="refresh" class="animate-spin" size="sm" />
            <template v-else>{{ index + 1 }}</template>
          </span>
          <span class="step-label">{{ first }}<span>{{ second }}</span></span>
        </li>
      </ol>
      <div class="flex min-h-6 flex-wrap items-center gap-2 text-xs" aria-live="polite">
        <p v-if="error || currentJob?.error" class="break-words text-red-600 dark:text-red-300" role="alert">{{ error || currentJob?.error }}</p>
        <p v-else-if="!ready" class="text-gray-500 dark:text-gray-300">正在读取注册记录</p>
        <p v-else-if="!configured" class="text-amber-700 dark:text-amber-300">邮箱或服务器浏览器尚未配置</p>
        <p v-else-if="registered" class="flex items-center gap-1.5 text-green-700 dark:text-green-300"><Icon name="checkCircle" size="sm" />已加入注册卡台</p>
        <p v-else class="text-gray-600 dark:text-gray-300">{{ message }}</p>
        <button v-if="active && !viewer" type="button" class="btn btn-secondary btn-sm ml-auto" :disabled="viewerLoading" @click="openViewer">
          <Icon name="server" size="sm" />内置浏览器
        </button>
      </div>
      <div v-if="viewer" class="mt-3">
        <button type="button" class="btn btn-secondary btn-sm mb-2" @click="closeViewer"><Icon name="x" size="sm" />收起浏览器</button>
        <iframe :src="viewer.embed_url" class="h-[60vh] w-full rounded-lg border-0" title="账号注册浏览器" referrerpolicy="no-referrer" />
      </div>
    </div>

    <aside class="registration-tools min-w-0" aria-label="邮箱与验证码">
      <TeamMailboxTools
        :mailbox-email="mailbox?.email" :selected-mailbox-email="email" :history-mailboxes="mailboxes"
        :mailbox-configured="mailConfigured" :mailbox-code="code" :mailbox-code-loading="checkingMail"
        :mailbox-code-polling="pollingMail || (armed && job?.status === 'waiting')" :mailbox-selecting="selecting"
        :lock-mailbox="active || busy || refreshing" :mailbox-actions-disabled="busy || active || refreshing" :create-mailbox-disabled="active || busy || selecting || refreshing"
        @select-mailbox="openMailbox($event)" @open-mailbox="openMailbox($event, true)" @create-mailbox="openMailbox('')"
        @poll-mailbox="readMail" @copy-mailbox="copy" @copy-mailbox-code="copy" @open-mailbox-share="shareEmail = $event"
        @open-history="router.push({ name: 'AdminTeamChildCreation', hash: '#team-history' })"
      />
    </aside>

    <div class="registration-ledger min-w-0" data-testid="registration-ledger">
      <header class="flex items-center gap-2">
        <Icon name="inbox" size="sm" class="text-primary-600 dark:text-primary-300" />
        <h3 class="text-sm font-semibold">注册卡台</h3>
        <span class="text-xs tabular-nums text-gray-500 dark:text-gray-300">{{ state.accounts.length }}</span>
        <button type="button" class="btn btn-secondary ml-auto !p-2" title="刷新注册记录" aria-label="刷新注册记录" :disabled="busy || refreshing || selecting" @click="load">
          <Icon name="refresh" size="xs" :class="{ 'animate-spin': refreshing }" />
        </button>
      </header>
      <div class="ledger-row mt-3 text-xs text-gray-500 dark:text-gray-300"><span>账号邮箱</span><span>邮箱接码链接</span></div>
      <p v-if="!state.accounts.length" class="py-8 text-center text-sm text-gray-500 dark:text-gray-300">{{ !ready ? '暂无可显示的记录' : '暂无已注册账号' }}</p>
      <div v-for="row in state.accounts" :key="row.email" class="ledger-row border-t border-gray-300/60 dark:border-gray-600/60" data-testid="registration-row">
        <div class="flex min-w-0 items-center gap-1">
          <button type="button" class="truncate text-left font-mono text-sm hover:underline" :title="row.email" :disabled="active || selecting || busy" @click="openMailbox(row.email)">{{ row.email }}</button>
          <button type="button" class="shrink-0 p-2 text-gray-500 hover:text-primary-600 dark:text-gray-300" title="复制邮箱" :aria-label="`复制邮箱 ${row.email}`" @click="copy(row.email)"><Icon name="copy" size="xs" /></button>
        </div>
        <button type="button" class="inline-flex items-center gap-1.5 whitespace-nowrap py-2 text-xs font-medium text-primary-700 hover:underline dark:text-primary-300" :aria-label="`${row.email} 接码链接`" @click="shareEmail = row.email">
          <Icon name="link" size="xs" />接码链接
        </button>
      </div>
    </div>
    <TeamChildMailboxShareDialog :show="Boolean(shareEmail)" scope="mailbox" :account-id="null" :email="shareEmail" @close="shareEmail = ''" />
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Icon } from '@/components/icons'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'
import { teamChildAPI as api, type MailboxRegistrationState, type TeamChildBrowserSession, type TeamChildMailbox } from '@/api/admin/teamChild'
import TeamMailboxTools from './TeamMailboxTools.vue'
import TeamChildMailboxShareDialog from './TeamChildMailboxShareDialog.vue'

const labels = [['新账号', '注册'], ['注册邮箱', '确认'], ['发起', '邮箱验证'], ['等待', '邮箱验证'], ['邮箱验证', '完成']]
const app = useAppStore()
const router = useRouter()
const state = ref<MailboxRegistrationState>({ workflow: null, accounts: [] })
const mailbox = ref<TeamChildMailbox | null>(null)
const history = ref<string[]>([])
const mailConfigured = ref(false)
const configured = ref(false)
const ready = ref(false)
const refreshing = ref(false)
const busy = ref(false)
const selecting = ref(false)
const checkingMail = ref(false)
const pollingMail = ref(false)
const code = ref('')
const error = ref('')
const shareEmail = ref('')
const armedId = ref('')
const viewer = ref<TeamChildBrowserSession | null>(null)
const viewerLoading = ref(false)
const job = computed(() => state.value.workflow)
const active = computed(() => !!job.value && ['running', 'waiting', 'manual_required'].includes(job.value.status))
const armed = computed(() => !!armedId.value && armedId.value === job.value?.id)
const mailboxes = computed(() => [...new Set([mailbox.value?.email, ...history.value, ...state.value.accounts.map(row => row.email)].filter((v): v is string => !!v))])
const email = computed(() => active.value ? job.value!.email : mailbox.value?.email || mailboxes.value[0] || '')
const registered = computed(() => state.value.accounts.some(row => row.email === email.value))
const currentJob = computed(() => job.value?.email === email.value ? job.value : null)
const nodes = computed(() => currentJob.value?.nodes || [])
const message = computed(() => {
  if (job.value?.status === 'waiting' && !armed.value) return '等待继续邮箱验证'
  if (currentJob.value?.status === 'cancelled') return '注册已停止'
  return nodes.value.find(node => node.key === currentJob.value?.current_node)?.message || (email.value ? '待开始' : '等待选择或新建邮箱')
})
let disposed = false
let revision = 0
let mailRevision = 0
let timer: ReturnType<typeof setTimeout> | undefined
let mailTimer: ReturnType<typeof setTimeout> | undefined
let heartbeat: ReturnType<typeof setInterval> | undefined

async function copy(value: string) {
  try { await navigator.clipboard.writeText(value); app.showSuccess('已复制') } catch { app.showError('复制失败') }
}

function stopReading() {
  ++mailRevision
  clearTimeout(mailTimer)
  checkingMail.value = false
  pollingMail.value = false
  code.value = ''
}

async function readMail() {
  const current = mailbox.value
  if (!current || current.email !== email.value || checkingMail.value) return
  const rev = mailRevision
  clearTimeout(mailTimer)
  checkingMail.value = true
  try {
    const result = await api.pollMailboxCode(current.session_id)
    if (disposed || rev !== mailRevision || current !== mailbox.value || current.email !== email.value) return
    code.value = result.code || ''
    if (code.value) pollingMail.value = false
    if (pollingMail.value) mailTimer = setTimeout(readMail, 3000)
  } catch (err) {
    if (disposed || rev !== mailRevision) return
    pollingMail.value = false
    app.showError(extractApiErrorMessage(err, '检查邮箱失败'))
  } finally { if (rev === mailRevision) checkingMail.value = false }
}

async function openMailbox(address: string, poll = false) {
  if (busy.value || active.value || selecting.value || refreshing.value) return
  selecting.value = true
  stopReading()
  try {
    const selected = address ? await api.selectMailbox(address) : await api.createMailbox()
    if (disposed) return
    mailbox.value = selected
    history.value = [...new Set([selected.email, ...history.value])]
    if (poll) {
      pollingMail.value = true
      void readMail()
    }
  } catch (err) { app.showError(extractApiErrorMessage(err, '打开邮箱失败')) }
  finally { selecting.value = false }
}

async function sessionFor(address: string) {
  const selected = mailbox.value
  if (selected?.email === address && Date.parse(selected.expires_at) > Date.now() + 10000) return selected.session_id
  const fresh = await api.selectMailbox(address)
  if (fresh.email !== address) throw new Error('邮箱不匹配，请重新选择')
  mailbox.value = fresh
  return fresh.session_id
}

function schedule() {
  clearTimeout(timer)
  if (!disposed && active.value) timer = setTimeout(sync, 2000)
}

async function sync() {
  const rev = revision
  try {
    const next = await api.getRegistration()
    if (disposed || rev !== revision) return
    state.value = next
    error.value = ''
    const pending = next.workflow
    if (pending?.status === 'waiting' && armed.value) {
      const session = await sessionFor(pending.email)
      if (disposed || rev !== revision) return
      const result = await api.checkRegistrationEmail(pending.id, session)
      if (disposed || rev !== revision || !result) return
      state.value = result
      void readMail()
    }
  } catch (err) {
    if (!disposed && rev === revision) error.value = extractApiErrorMessage(err, '注册进度读取失败，正在重试')
  } finally { if (rev === revision) schedule() }
}

async function load() {
  if (refreshing.value || busy.value) return
  refreshing.value = true
  const rev = ++revision
  clearTimeout(timer)
  try {
    const [snapshot, config, known, selected] = await Promise.allSettled([
      api.getRegistration(), api.getMailboxStatus(), api.listMailboxes(), api.getActiveMailbox()
    ])
    if (disposed || rev !== revision) return
    mailConfigured.value = config.status === 'fulfilled' && config.value.configured
    configured.value = config.status === 'fulfilled' && config.value.configured && config.value.browser_configured
    if (known.status === 'fulfilled') history.value = known.value
    if (snapshot.status === 'rejected') throw snapshot.reason
    state.value = snapshot.value
    if (selected.status === 'fulfilled') {
      const current = active.value && selected.value?.email !== job.value?.email ? null : selected.value
      if (mailbox.value?.session_id !== current?.session_id) stopReading()
      mailbox.value = current
    }
    ready.value = true
    error.value = ''
  } catch (err) {
    ready.value = false
    error.value = extractApiErrorMessage(err, '无法加载注册记录')
  }
  finally { refreshing.value = false; schedule() }
}

async function start() {
  if (!email.value || active.value || busy.value || refreshing.value || registered.value) return
  busy.value = true
  error.value = ''
  stopReading()
  try {
    const session = await sessionFor(email.value)
    if (disposed) return
    state.value = await api.startRegistration(session)
    armedId.value = job.value?.id || ''
  } catch (err) { error.value = extractApiErrorMessage(err, '无法开始注册') }
  finally { busy.value = false; schedule() }
}

function resume() {
  if (!job.value || job.value.status !== 'waiting') return
  armedId.value = job.value.id
  ++revision
  clearTimeout(timer)
  void sync()
}

async function stop() {
  if (!job.value || busy.value) return
  ++revision
  clearTimeout(timer)
  armedId.value = ''
  busy.value = true
  try {
    state.value = await api.stopRegistration(job.value.id)
    error.value = ''
  } catch (err) { error.value = extractApiErrorMessage(err, '停止失败，请刷新进度') }
  finally { busy.value = false; schedule() }
}

function closeViewer() {
  clearInterval(heartbeat)
  const id = viewer.value?.controller_id
  viewer.value = null
  if (id) void api.releaseTeamChildBrowserControl(id).catch(() => undefined)
}

async function openViewer() {
  if (viewerLoading.value || !active.value) return
  viewerLoading.value = true
  try {
    const session = await api.createBrowserSession()
    if (disposed || !active.value) { await api.releaseTeamChildBrowserControl(session.controller_id); return }
    viewer.value = session
    heartbeat = setInterval(() => {
      void api.heartbeatTeamChildBrowserControl(session.controller_id).catch(() => {
        if (viewer.value?.controller_id === session.controller_id) closeViewer()
      })
    }, 45000)
  } catch (err) { app.showError(extractApiErrorMessage(err, '无法打开内置浏览器')) }
  finally { viewerLoading.value = false }
}

watch(active, value => { if (!value) { armedId.value = ''; closeViewer() } })
onMounted(load)
onBeforeUnmount(() => {
  disposed = true
  ++revision
  clearTimeout(timer)
  stopReading()
  closeViewer()
})
</script>

<style scoped>
.registration {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 21rem;
  grid-template-areas: 'flow tools' 'ledger tools';
  grid-template-rows: auto 1fr;
}
.registration-flow { grid-area: flow; padding: 1.25rem; }
.registration-tools { grid-area: tools; padding: 1rem; border-left: 1px solid rgb(148 163 184 / 28%); }
.registration-ledger { grid-area: ledger; padding: 1rem 1.25rem; border-top: 1px solid rgb(148 163 184 / 28%); }
.ledger-row { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; gap: 0.5rem; min-height: 2.6rem; }
.steps { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); margin: 1.5rem 0 1rem; }
.steps li { position: relative; display: flex; flex-direction: column; align-items: center; gap: 0.55rem; font-size: 0.8rem; font-weight: 500; }
.steps li:not(:first-child)::before { content: ''; position: absolute; height: 2px; background: rgb(148 163 184 / 40%); width: calc(100% - 2.75rem); right: calc(50% + 1.375rem); top: 1rem; }
.step-index { display: inline-flex; align-items: center; justify-content: center; width: 2rem; height: 2rem; border-radius: 50%; background: rgb(148 163 184 / 20%); font-weight: 600; }
.steps [data-status='completed'] .step-index, .steps li[data-status='completed']::before { background: #078463; color: white; }
.steps [aria-current='step'] .step-index { background: #047da1; color: white; }
.steps [data-status='failed'] .step-index { background: #ba3545; color: white; }
@media (max-width: 840px) {
  .registration { grid-template-columns: minmax(0, 1fr); grid-template-areas: 'flow' 'tools' 'ledger'; grid-template-rows: auto; }
  .registration-flow, .registration-tools, .registration-ledger { padding: 0.85rem; border-left: none; }
  .registration-tools { padding-top: 0; }
}
@media (max-width: 540px) {
  .steps { margin: 1rem 0 0.75rem; }
  .steps li { font-size: 0.72rem; text-align: center; }
  .step-label span { display: block; }
  .registration-flow header > div:first-child { flex: 1; }
}
</style>
