import { computed, onScopeDispose, ref } from 'vue'
import { batchOAuthAPI as adminBatchAPI, createBatchOAuthAPI, type BatchOAuthConfig, type BatchOAuthLogin, type BatchOAuthTask } from '@/api/admin/openaiBatchOAuth'
import { adsPowerHelperUnavailableMessage, isAdsPowerHelperAvailable } from '@/utils/adspowerHelper'

export interface BatchOAuthQueueCredential {
  account: string
  login: BatchOAuthLogin
}

export interface OAuthQueueRow {
  key: string
  email: string
  task?: BatchOAuthTask
  localStatus?: 'pending' | 'starting' | 'uncertain' | 'canceled'
  retryPending?: boolean
  error?: string
  number?: string
  smsPolling?: boolean
  smsPollSeconds?: number
  smsLeaseChecked?: boolean
  smsNextPollAt?: number
  autoRetryAttempted?: boolean
}

const transientStartupFailures = new Set(['navigation_timeout', 'browser_context_lost', 'openai_route_error', 'proxy_unavailable'])

const operationUnconfirmedMessage = '操作未确认，请刷新状态后重试。'
const noSMSCardKeyMessage = '暂无待用接码卡密，请补充卡密后重试。'

export function batchTaskActive(task?: BatchOAuthTask) {
  return !!task && ['queued', 'running', 'ready'].includes(task.status)
}

export function batchTaskSkipped(task?: BatchOAuthTask) {
  return task?.status === 'completed' && task.reason === 'account_already_exists'
}

export function batchTaskWillAutoRestart(task?: BatchOAuthTask) {
  return task?.status === 'failed' && task.restart_count === 0 && !task.account_id
    && !task.requires_sms_confirmation && task.browser_mode !== 'adspower'
    && ['opening', 'login'].includes(task.stage) && transientStartupFailures.has(task.reason || '')
}

export function useBatchOpenAIOAuth(onCreated: () => void, grantId?: number) {
  const batchOAuthAPI = grantId === undefined ? adminBatchAPI : createBatchOAuthAPI(grantId)
  const rows = ref<OAuthQueueRow[]>([])
  const error = ref('')
  const adsPowerHelperMissing = ref(false)
  const loading = ref(true)
  const started = ref(false)
  const busyKeys = ref(new Set<string>())
  // Login material never enters a reactive store, URL or browser persistence.
  const secrets = new Map<string, BatchOAuthLogin>()
  const announced = new Set<number>()
  const adsLaunchAttempts = new Set<string>()
  const adsLaunches = new Map<string, Awaited<ReturnType<typeof batchOAuthAPI.launchAdsPower>>>()
  const helperWindows = new Map<string, Window>()
  const freeHelperWindows: Window[] = []
  let config: BatchOAuthConfig | undefined
  let timer: ReturnType<typeof setTimeout> | undefined
  let disposed = false
  let syncing = false
  let stopping = false
  const activeCount = computed(() => rows.value.filter(r => batchTaskActive(r.task) || r.localStatus === 'starting' || r.localStatus === 'uncertain').length)
  const pendingCount = computed(() => rows.value.filter(r => r.localStatus === 'pending' || r.retryPending).length)
  const hasWork = computed(() => activeCount.value > 0 || pendingCount.value > 0 || busyKeys.value.size > 0 || rows.value.some(row => row.task?.requires_sms_confirmation))

  function update(row: OAuthQueueRow, task: BatchOAuthTask) {
    if (disposed) return
    const previous = row.task
    const progressed = !previous || previous.task_id !== task.task_id || previous.status !== task.status
      || previous.stage !== task.stage || previous.restart_count !== task.restart_count
    row.task = task
    row.localStatus = undefined
    if (progressed && (row.error === operationUnconfirmedMessage || row.error === noSMSCardKeyMessage)) row.error = ''
    if (task.account_id && !batchTaskSkipped(task) && !announced.has(task.account_id)) {
      announced.add(task.account_id)
      onCreated()
    }
    if (['completed', 'canceled'].includes(task.status)) secrets.delete(row.key)
    if (task.stage !== 'external_browser' && !row.retryPending) {
      const popup = helperWindows.get(row.key)
      if (popup) {
        helperWindows.delete(row.key)
        if (!popup.closed) freeHelperWindows.push(popup)
      }
    }
  }

  function adsLaunchKey(row: OAuthQueueRow) {
    return `${row.task?.task_id}:${row.task?.restart_count}`
  }

  function prepareHelperWindow(row: OAuthQueueRow) {
    if (helperWindows.has(row.key)) return
    let popup: Window | null = null
    while (freeHelperWindows.length > 0 && !popup) {
      const candidate = freeHelperWindows.pop()!
      if (!candidate.closed) popup = candidate
    }
    popup ||= window.open('about:blank', '_blank')
    if (popup) {
      popup.opener = null
      helperWindows.set(row.key, popup)
    }
  }

  async function operation(row: OAuthQueueRow, action: () => Promise<void>) {
    if (disposed || busyKeys.value.has(row.key)) return
    busyKeys.value.add(row.key)
    row.error = ''
    try { await action() } catch (failure) {
      // Never surface an HTTP client's request payload or external login page.
      const noCardKey = typeof failure === 'object' && failure !== null
        && (('reason' in failure && failure.reason === 'SMS_CARD_KEY_UNAVAILABLE')
          || ('code' in failure && failure.code === 'SMS_CARD_KEY_UNAVAILABLE'))
      row.error = noCardKey ? noSMSCardKeyMessage : operationUnconfirmedMessage
    } finally { busyKeys.value.delete(row.key) }
  }

  function willAutoRestart(row: OAuthQueueRow) {
    return !row.autoRetryAttempted && !row.error && !row.localStatus && !row.retryPending
      && secrets.has(row.key) && batchTaskWillAutoRestart(row.task)
  }

  async function retryStartup(row: OAuthQueueRow) {
    if (disposed || stopping || busyKeys.value.has(row.key) || activeCount.value >= 3 || !willAutoRestart(row)) return
    // Mark before dispatch: a lost response must not trigger another restart on the next poll.
    row.autoRetryAttempted = true
    await restart(row)
  }

  async function create(row: OAuthQueueRow) {
    const login = secrets.get(row.key)
    if (!config || !login || disposed) return
    row.localStatus = 'starting'
    await operation(row, async () => {
      try {
        const task = await batchOAuthAPI.create({ ...config!, group_ids: [...config!.group_ids], ...login, email: row.email, idempotency_key: row.key })
        update(row, task)
      } catch {
        // Ambiguous delivery keeps its slot; explicit retry reuses the same key.
        row.localStatus = 'uncertain'
        throw new Error('unconfirmed')
      }
    })
  }

  async function sync() {
    if (disposed || syncing) return
    syncing = true
    try {
      const result = await batchOAuthAPI.list()
      if (disposed) return
      error.value = ''
      const latestByEmail = new Map<string, BatchOAuthTask>()
      for (const task of result.items) latestByEmail.set(task.email.trim().toLowerCase(), task)
      const latestTasks = [...latestByEmail.values()]
      for (const task of latestTasks) {
        let row = rows.value.find(r => r.task?.task_id === task.task_id)
        if (!row) {
          // Do not infer identity from email after a lost create response.
          if (rows.value.some(r => r.email === task.email && ['starting', 'uncertain'].includes(r.localStatus || ''))) continue
          row = rows.value.find(r => r.email.trim().toLowerCase() === task.email.trim().toLowerCase() && !r.localStatus && !secrets.has(r.key))
          if (!row) {
            row = { key: task.task_id, email: task.email, task }
            rows.value.push(row)
          }
        }
        if (!busyKeys.value.has(row.key)) update(row, task)
      }
      const visibleTaskIDs = new Set(latestTasks.map(task => task.task_id))
      rows.value = rows.value.filter(row => !row.task || Boolean(row.localStatus) || visibleTaskIDs.has(row.task.task_id))
      for (const row of rows.value) {
        if (disposed || stopping) break
        if (!row.task || busyKeys.value.has(row.key)) continue
        if (row.task.browser_mode === 'adspower' && row.task.status === 'running' && row.task.stage === 'external_browser'
          && secrets.has(row.key) && !adsLaunchAttempts.has(adsLaunchKey(row)) && !row.error) {
          await launchAdsPower(row)
        } else if (row.task.status === 'ready' && !row.error) {
          await operation(row, async () => update(row, await batchOAuthAPI.complete(row.task!.task_id)))
        } else if (row.task.browser_mode !== 'adspower' && row.task.status === 'running'
          && (row.task.stage === 'sms_waiting' || (row.task.stage === 'phone_required' && shouldPollSMS(row)))) {
          await pollSMS(row)
        }
        if (row.task.status === 'failed') await retryStartup(row)
      }
      if (!stopping) {
        for (const row of rows.value) {
          if (disposed || stopping) break
          if (!row.retryPending) continue
          if (row.localStatus !== 'uncertain' && activeCount.value >= 3) break
          row.retryPending = false
          if (row.localStatus === 'uncertain') await create(row)
          else await restart(row)
        }
        for (const row of rows.value) {
          if (disposed || stopping || activeCount.value >= 3) break
          if (row.localStatus === 'pending') {
            await create(row)
            await retryStartup(row)
          }
        }
      }
    } catch {
      if (!disposed) error.value = '暂时无法获取授权状态，未自动重建或重复添加账号。'
    } finally {
      loading.value = false
      syncing = false
      if (!disposed) timer = setTimeout(() => void sync(), hasWork.value ? 1000 : 10000)
    }
  }

  function start(credentials: BatchOAuthQueueCredential[], settings: BatchOAuthConfig) {
    if (started.value || disposed || loading.value || error.value || hasWork.value) return
    config = { ...settings, group_ids: [...settings.group_ids] }
    const existing = new Set(rows.value.filter(r => batchTaskActive(r.task)).map(r => r.email.toLowerCase()))
    for (const credential of credentials) {
      const email = credential.account.toLowerCase()
      if (existing.has(email)) continue
      existing.add(email)
      const key = crypto.randomUUID()
      secrets.set(key, credential.login)
      rows.value.push({ key, email, localStatus: 'pending' })
    }
    started.value = true
    if (settings.browser_mode === 'adspower') {
      // Reserve local helper windows while the start click still carries a
      // user gesture. Paired remote delivery closes these unused placeholders.
      for (const row of rows.value.filter(row => row.localStatus === 'pending').slice(0, 3)) prepareHelperWindow(row)
    }
    clearTimeout(timer)
    void sync()
  }

  async function pollSMS(row: OAuthQueueRow) {
    if (row.smsNextPollAt && row.smsNextPollAt > Date.now()) return
    await operation(row, async () => {
      try {
        const result = await batchOAuthAPI.sms(row.task!.task_id, 'check')
        update(row, result.task)
        const returnedPollSeconds = validPollSeconds(result.poll_seconds)
        if (returnedPollSeconds !== undefined) row.smsPollSeconds = returnedPollSeconds
        row.smsLeaseChecked = true
        if (result.local_stop === true) row.smsPolling = false
        else row.smsPolling = Boolean(result.sms)
        if (result.number_pending === true) row.number = undefined
        else row.number = result.sms?.number || row.number
      } finally {
        row.smsNextPollAt = Date.now() + (row.smsPollSeconds || 5) * 1_000
      }
    })
  }

  async function sms(row: OAuthQueueRow, action: 'acquire' | 'change' | 'cancel', confirmed = false) {
    if (!row.task || !confirmed) return
    await operation(row, async () => {
      const result = await batchOAuthAPI.sms(row.task!.task_id, action, confirmed)
      update(row, result.task)
      if (action === 'acquire' || action === 'change') {
        row.smsLeaseChecked = true
        row.smsPolling = result.local_stop !== true
      }
      const returnedPollSeconds = validPollSeconds(result.poll_seconds)
      if (returnedPollSeconds !== undefined) row.smsPollSeconds = returnedPollSeconds
      row.smsNextPollAt = Date.now() + (row.smsPollSeconds || 5) * 1_000
      if (result.number_pending === true) row.number = undefined
      else row.number = result.sms?.number || row.number
    })
  }

  function validPollSeconds(value: unknown): number | undefined {
    return typeof value === 'number' && Number.isFinite(value) && value >= 1 ? Math.trunc(value) : undefined
  }

  function shouldPollSMS(row: OAuthQueueRow): boolean {
    if (row.smsNextPollAt && row.smsNextPollAt > Date.now()) return false
    if (row.smsPolling || row.number) return true
    // A restored task has no browser login material. A read-only check can
    // discover an already-owned server lease; the server returns null when
    // there is no lease. Never turn this recovery check into a purchase.
    return !row.smsLeaseChecked && !secrets.has(row.key) && Boolean(row.task?.requires_sms_confirmation)
  }

  async function cancel(row: OAuthQueueRow) {
    if (row.retryPending) {
      row.retryPending = false
      return
    }
    if (row.localStatus === 'pending') {
      row.localStatus = 'canceled'
      secrets.delete(row.key)
      helperWindows.get(row.key)?.close()
      helperWindows.delete(row.key)
      return
    }
    if (row.localStatus === 'uncertain') await create(row)
    if (!row.task || busyKeys.value.has(row.key)) return
    await operation(row, async () => {
      update(row, await batchOAuthAPI.cancel(row.task!.task_id))
      secrets.delete(row.key)
    })
  }

  async function cancelAll() {
    stopping = true
    try {
      for (const row of rows.value) {
        if (row.retryPending || row.localStatus || batchTaskActive(row.task) || row.task?.requires_sms_confirmation) await cancel(row)
      }
    } finally { stopping = false }
  }

  async function restart(row: OAuthQueueRow, login?: BatchOAuthLogin) {
    if (!row.task || row.task.account_id || row.task.restart_count >= 2) return
    const retryLogin = login || secrets.get(row.key)
    if (!retryLogin) {
      row.error = row.task?.login_method === 'email_code'
        ? '邮箱验证码 Token 已从浏览器内存清除，请删除记录后在邮箱验证码模式重新粘贴。'
        : '登录信息已从浏览器内存清除，请删除记录后重新粘贴账号、密码和 2FA。'
      return
    }
    await operation(row, async () => {
      update(row, await batchOAuthAPI.restart(row.task!.task_id, retryLogin))
      row.number = undefined
    })
  }

  async function launchAdsPower(row: OAuthQueueRow) {
    if (!row.task || row.task.browser_mode !== 'adspower' || row.task.stage !== 'external_browser') return
    const key = adsLaunchKey(row)
    if (!helperWindows.has(row.key)) prepareHelperWindow(row)
    adsLaunchAttempts.add(key)
    await operation(row, async () => {
      const result = adsLaunches.get(key) || await batchOAuthAPI.launchAdsPower(row.task!.task_id)
      if (disposed) return
      adsLaunches.set(key, result)
      const popup = helperWindows.get(row.key)
      if (result.delivery === 'queued') {
        adsPowerHelperMissing.value = false
        popup?.close()
        helperWindows.delete(row.key)
      } else {
        if (!await isAdsPowerHelperAvailable()) {
          adsPowerHelperMissing.value = true
          row.error = adsPowerHelperUnavailableMessage
          popup?.close()
          helperWindows.delete(row.key)
          update(row, await batchOAuthAPI.cancel(row.task!.task_id))
          return
        }
        adsPowerHelperMissing.value = false
        if (popup && !popup.closed) popup.location.href = result.helper_url
        else row.error = '浏览器阻止了助手窗口，请点击“打开固定环境”。'
      }
    })
    if (row.error) {
      helperWindows.get(row.key)?.close()
      helperWindows.delete(row.key)
    }
  }

  function retry(row: OAuthQueueRow) {
    if (disposed || row.retryPending) return
    if (!secrets.has(row.key)) {
      row.error = row.task?.login_method === 'email_code'
        ? '邮箱验证码 Token 已从浏览器内存清除，请删除记录后在邮箱验证码模式重新粘贴。'
        : '登录信息已从浏览器内存清除，请删除记录后重新粘贴账号、密码和 2FA。'
      return
    }
    if (row.localStatus !== 'uncertain' && (!row.task || row.task.account_id || row.task.restart_count >= 2)) return
    row.error = ''
    row.retryPending = true
    if (row.task?.browser_mode === 'adspower') prepareHelperWindow(row)
    clearTimeout(timer)
    if (!syncing) void sync()
  }

  async function complete(row: OAuthQueueRow) {
    if (!row.task) return
    await operation(row, async () => update(row, await batchOAuthAPI.complete(row.task!.task_id)))
    await retryStartup(row)
  }

  async function remove(row: OAuthQueueRow) {
    if (!row.task || !['completed', 'failed', 'blocked', 'canceled'].includes(row.task.status)) return
    await operation(row, async () => {
      await batchOAuthAPI.remove(row.task!.task_id)
      secrets.delete(row.key)
      rows.value = rows.value.filter(candidate => candidate !== row)
      if (rows.value.length === 0) {
        started.value = false
        config = undefined
      }
    })
  }

  function prepareNextBatch() {
    if (hasWork.value) return
    started.value = false
    config = undefined
    adsLaunches.clear()
    adsLaunchAttempts.clear()
  }

  function dispose() {
    disposed = true
    clearTimeout(timer)
    secrets.clear()
    for (const popup of helperWindows.values()) popup.close()
    for (const popup of freeHelperWindows) popup.close()
    helperWindows.clear()
    freeHelperWindows.length = 0
    adsLaunches.clear()
    adsLaunchAttempts.clear()
    config = undefined
  }
  onScopeDispose(dispose)
  void sync()
  return { rows, error, adsPowerHelperMissing, loading, started, busyKeys, activeCount, pendingCount, hasWork, start, sms, cancel, cancelAll, retry, complete, remove, prepareNextBatch, launchAdsPower,
    willAutoRestart, hasSecret: (row: OAuthQueueRow) => secrets.has(row.key),
    emailCodeToken: (row: OAuthQueueRow) => {
      const login = secrets.get(row.key)
      return login?.login_method === 'email_code' ? login.email_code_token : ''
    },
    refresh: async () => { clearTimeout(timer); await sync() } }
}
