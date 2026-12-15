import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, type EffectScope } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { batchOAuthAPI, type BatchOAuthTask, type BatchOAuthConfig } from '@/api/admin/openaiBatchOAuth'
import { batchTaskWillAutoRestart, useBatchOpenAIOAuth } from '../useBatchOpenAIOAuth'
import { parseAccountCredentials } from '@/features/token-converter/accountCredentials'
import { isAdsPowerHelperAvailable } from '@/utils/adspowerHelper'

vi.mock('@/api/admin/openaiBatchOAuth', () => ({ batchOAuthAPI: { list: vi.fn(), create: vi.fn(), complete: vi.fn(), cancel: vi.fn(), restart: vi.fn(), remove: vi.fn(), sms: vi.fn(), launchAdsPower: vi.fn() } }))
vi.mock('@/utils/adspowerHelper', async importOriginal => ({
  ...(await importOriginal<typeof import('@/utils/adspowerHelper')>()),
  isAdsPowerHelperAvailable: vi.fn(),
}))
const settings: BatchOAuthConfig = { group_ids: [4, 9], proxy_id: 3, pool_id: 2, concurrency: 3, priority: 1, codex_fingerprint_mode: 'off' }
const credentials = parseAccountCredentials(Array.from({ length: 5 }, (_, i) => `person${i}@example.test----password-${i}----JBSWY3DPEHPK3PXP`).join('\n')).rows.map(row => ({
  account: row.account,
  login: { login_method: 'password' as const, password: row.password, totp_secret: row.twoFactor },
}))
function task(id: string, email = 'person0@example.test', status: BatchOAuthTask['status'] = 'running'): BatchOAuthTask {
  return { task_id: id, email, login_method: 'password', status, stage: 'login', restart_count: 0, requires_sms_confirmation: false, created_at: new Date().toISOString(), expires_at: new Date(Date.now() + 600000).toISOString() }
}
let scope: EffectScope
let server: BatchOAuthTask[]
let created: ReturnType<typeof vi.fn>
async function setup() {
  scope = effectScope()
  const controller = scope.run(() => useBatchOpenAIOAuth(created))!
  await flushPromises()
  return controller
}
beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  server = []
  created = vi.fn()
  vi.mocked(isAdsPowerHelperAvailable).mockResolvedValue(true)
  vi.mocked(batchOAuthAPI.list).mockImplementation(async () => ({ items: server.map(t => ({ ...t })), max_concurrency: 3, max_restarts: 2 }))
  vi.mocked(batchOAuthAPI.create).mockImplementation(async input => {
    const result = task(input.idempotency_key, input.email)
    server.push(result)
    return result
  })
  vi.mocked(batchOAuthAPI.cancel).mockImplementation(async id => ({ ...server.find(t => t.task_id === id)!, status: 'canceled', stage: 'canceled' }))
  vi.mocked(batchOAuthAPI.restart).mockImplementation(async id => {
    const index = server.findIndex(t => t.task_id === id)
    const result = { ...server[index], status: 'running' as const, stage: 'login', reason: undefined, restart_count: server[index].restart_count + 1 }
    if (index >= 0) server[index] = result
    return result
  })
})
afterEach(() => { scope?.stop(); vi.restoreAllMocks(); vi.useRealTimers() })

describe('batch OAuth orchestration', () => {
  function adsTasks() {
    vi.mocked(batchOAuthAPI.create).mockImplementation(async input => {
      const result = { ...task(input.idempotency_key, input.email), browser_mode: 'adspower' as const, stage: 'external_browser' }
      server.push(result)
      return result
    })
  }

  it('starts selected AdsPower tasks automatically from the original start click and only once per attempt', async () => {
    adsTasks()
    const popups = Array.from({ length: 3 }, () => ({ opener: window, closed: false, location: { href: 'about:blank' }, close: vi.fn() }))
    const open = vi.spyOn(window, 'open')
    for (const popup of popups) open.mockReturnValueOnce(popup as unknown as Window)
    vi.mocked(batchOAuthAPI.launchAdsPower).mockImplementation(async id => ({ helper_url: `http://127.0.0.1:34987/launch?ticket=${id}`, expires_at: '' }))
    const c = await setup()
    c.start(credentials, { ...settings, browser_mode: 'adspower' })
    expect(open).toHaveBeenCalledTimes(3)
    await flushPromises()
    await c.refresh()
    expect(batchOAuthAPI.launchAdsPower).toHaveBeenCalledTimes(3)
    for (let index = 0; index < 3; index++) {
      expect(popups[index].opener).toBeNull()
      expect(popups[index].location.href).toBe(`http://127.0.0.1:34987/launch?ticket=${server[index].task_id}`)
    }
    await c.refresh()
    expect(batchOAuthAPI.launchAdsPower).toHaveBeenCalledTimes(3)
    expect(c.activeCount.value).toBe(3)
    expect(c.pendingCount.value).toBe(2)
  })

  it('reuses a released AdsPower window for the fourth queued account', async () => {
    adsTasks()
    const popups = Array.from({ length: 3 }, () => ({ opener: window, closed: false, location: { href: 'about:blank' }, close: vi.fn() }))
    const open = vi.spyOn(window, 'open')
    for (const popup of popups) open.mockReturnValueOnce(popup as unknown as Window)
    vi.mocked(batchOAuthAPI.launchAdsPower).mockImplementation(async id => ({ helper_url: `http://127.0.0.1:34987/launch?ticket=${id}`, expires_at: '' }))
    const c = await setup()
    c.start(credentials, { ...settings, browser_mode: 'adspower' })
    await flushPromises()
    await c.refresh()
    expect(batchOAuthAPI.launchAdsPower).toHaveBeenCalledTimes(3)
    server[0] = { ...server[0], status: 'completed', stage: 'completed', account_id: 100 }
    await c.refresh()
    await flushPromises()
    await c.refresh()
    expect(batchOAuthAPI.create).toHaveBeenCalledTimes(4)
    expect(batchOAuthAPI.launchAdsPower).toHaveBeenCalledTimes(4)
    expect(popups[0].location.href).toContain(`/launch?ticket=${server[3].task_id}`)
    expect(open).toHaveBeenCalledTimes(3)
  })

  it('delivers paired AdsPower tasks remotely and closes unused local placeholders', async () => {
    adsTasks()
    const popup = { opener: window, closed: false, location: { href: 'about:blank' }, close: vi.fn() }
    vi.spyOn(window, 'open').mockReturnValue(popup as unknown as Window)
    vi.mocked(batchOAuthAPI.launchAdsPower).mockResolvedValue({ helper_url: 'http://127.0.0.1:34987/launch?ticket=queued', expires_at: '', delivery: 'queued' })
    const c = await setup()
    c.start(credentials.slice(0, 1), { ...settings, browser_mode: 'adspower' })
    await flushPromises()
    await c.refresh()
    expect(batchOAuthAPI.launchAdsPower).toHaveBeenCalledOnce()
    expect(popup.close).toHaveBeenCalledOnce()
    expect(popup.location.href).toBe('about:blank')
  })

  it('stops a local AdsPower task and exposes the installer state when the helper is unavailable', async () => {
    adsTasks()
    const popup = { opener: window, closed: false, location: { href: 'about:blank' }, close: vi.fn() }
    vi.spyOn(window, 'open').mockReturnValue(popup as unknown as Window)
    vi.mocked(isAdsPowerHelperAvailable).mockResolvedValue(false)
    vi.mocked(batchOAuthAPI.launchAdsPower).mockResolvedValue({ helper_url: 'http://127.0.0.1:34987/launch?ticket=missing', expires_at: '' })
    const c = await setup()
    c.start(credentials.slice(0, 1), { ...settings, browser_mode: 'adspower' })
    await flushPromises()
    await c.refresh()
    expect(batchOAuthAPI.cancel).toHaveBeenCalledOnce()
    expect(c.adsPowerHelperMissing.value).toBe(true)
    expect(c.rows.value[0].error).toContain('未能连接本机 XIASS AdsPower 助手')
    expect(popup.close).toHaveBeenCalled()
  })

  it('reuses an issued launch response after a blocked popup instead of consuming another launch ticket', async () => {
    adsTasks()
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    vi.mocked(batchOAuthAPI.launchAdsPower).mockResolvedValue({ helper_url: 'http://127.0.0.1:34987/launch?ticket=original', expires_at: '' })
    const c = await setup()
    c.start(credentials.slice(0, 1), { ...settings, browser_mode: 'adspower' })
    await flushPromises()
    await c.refresh()
    const row = c.rows.value[0]
    expect(row.error).toContain('浏览器阻止了助手窗口')
    await c.refresh()
    expect(batchOAuthAPI.launchAdsPower).toHaveBeenCalledOnce()
    const popup = { opener: window, closed: false, location: { href: 'about:blank' }, close: vi.fn() }
    open.mockReturnValue(popup as unknown as Window)
    await c.launchAdsPower(row)
    expect(batchOAuthAPI.launchAdsPower).toHaveBeenCalledOnce()
    expect(popup.location.href).toBe('http://127.0.0.1:34987/launch?ticket=original')
    expect(row.error).toBe('')
  })

  it('does not automatically launch historical AdsPower tasks without this browser session login material', async () => {
    server = [{ ...task('historical'), stage: 'external_browser', browser_mode: 'adspower' }]
    const c = await setup()
    await c.refresh()
    expect(batchOAuthAPI.launchAdsPower).not.toHaveBeenCalled()
  })

  it('keeps the original retry click window available for the new AdsPower attempt', async () => {
    adsTasks()
    const open = vi.spyOn(window, 'open')
    const initial = { opener: window, closed: false, location: { href: 'about:blank' }, close: vi.fn() }
    const retried = { opener: window, closed: false, location: { href: 'about:blank' }, close: vi.fn() }
    open.mockReturnValueOnce(initial as unknown as Window).mockReturnValueOnce(retried as unknown as Window)
    vi.mocked(batchOAuthAPI.launchAdsPower).mockResolvedValue({ helper_url: 'http://127.0.0.1:34987/launch?ticket=new', expires_at: '' })
    const c = await setup()
    c.start(credentials.slice(0, 1), { ...settings, browser_mode: 'adspower' })
    await flushPromises()
    await c.refresh()
    server[0] = { ...server[0], status: 'failed', stage: 'failed', reason: 'proxy_unavailable' }
    await c.refresh()
    vi.mocked(batchOAuthAPI.restart).mockImplementationOnce(async () => {
      server[0] = { ...server[0], status: 'running', stage: 'external_browser', reason: undefined, restart_count: 1 }
      return { ...server[0] }
    })
    c.retry(c.rows.value[0])
    await flushPromises()
    await c.refresh()
    expect(initial.close).not.toHaveBeenCalled()
    expect(initial.location.href).toContain('/launch?ticket=new')
    expect(batchOAuthAPI.launchAdsPower).toHaveBeenCalledTimes(2)
  })
  it('never automatically retries an account explicitly restricted by OpenAI', () => {
    expect(batchTaskWillAutoRestart({
      ...task('restricted', 'restricted@example.test', 'blocked'),
      stage: 'totp',
      reason: 'account_blocked',
    })).toBe(false)
  })

  it('never automatically retries an email-code failure', () => {
    expect(batchTaskWillAutoRestart({
      ...task('email-code', 'mail@example.test', 'failed'),
      login_method: 'email_code',
      stage: 'email_code_waiting',
      reason: 'email_code_unavailable',
    })).toBe(false)
  })

  it('does not restart a route failure during verification', () => {
    expect(batchTaskWillAutoRestart({
      ...task('email-code-route', 'mail@example.test', 'failed'),
      login_method: 'email_code',
      stage: 'sms_submitting',
      reason: 'openai_route_error',
    })).toBe(false)
  })

  it.each(['create', 'poll', 'complete'])('immediately retries a confirmed startup failure once on %s', async source => {
    const fail = (item: BatchOAuthTask): BatchOAuthTask => ({ ...item, status: 'failed', stage: 'opening', reason: 'navigation_timeout' })
    if (source === 'create') vi.mocked(batchOAuthAPI.create).mockImplementationOnce(async input => {
      server.push(fail(task(input.idempotency_key, input.email)))
      return server[0]
    })
    const c = await setup()
    c.start(credentials.slice(0, 1), settings)
    await flushPromises()
    if (source === 'poll') {
      server[0] = fail(server[0])
      await c.refresh()
    } else if (source === 'complete') {
      server[0] = { ...server[0], status: 'ready' }
      vi.mocked(batchOAuthAPI.complete).mockImplementationOnce(async () => (server[0] = fail(server[0])))
      await c.refresh()
    }
    expect(batchOAuthAPI.restart).toHaveBeenCalledTimes(1)
    expect(c.activeCount.value).toBe(1)
    server[0] = fail(server[0])
    await c.refresh()
    await vi.advanceTimersByTimeAsync(20_000)
    expect(batchOAuthAPI.restart).toHaveBeenCalledTimes(1)
    expect(batchOAuthAPI.create).toHaveBeenCalledTimes(1)
    expect(c.willAutoRestart(c.rows.value[0])).toBe(false)
  })

  it('does not restart a second time after a lost response or reassign a task by email', async () => {
    const c = await setup()
    c.start(credentials.slice(0, 1), settings)
    await flushPromises()
    server[0] = { ...server[0], status: 'failed', stage: 'opening', reason: 'proxy_unavailable' }
    vi.mocked(batchOAuthAPI.restart).mockRejectedValueOnce(new Error('lost reply'))
    await c.refresh()
    await c.refresh()
    expect(c.rows.value[0].error).toContain('未确认')
    server[0] = { ...server[0], task_id: 'another-window' }
    await c.refresh()
    expect(c.hasSecret(c.rows.value[0])).toBe(false)
    expect(batchOAuthAPI.restart).toHaveBeenCalledTimes(1)
  })

  it.each<Partial<BatchOAuthTask>>([
    { reason: 'account_banned' }, { reason: 'account_deleted_or_disabled' }, { status: 'blocked' },
    { reason: 'invalid_credentials' }, { reason: 'captcha_required' }, { reason: 'manual_challenge' },
    { reason: 'account_creation_requires_review' }, { reason: 'automation_start_failed' },
    { account_id: 23 }, { requires_sms_confirmation: true }, { restart_count: 1 }, { stage: 'password' },
  ])('leaves blocked, uncertain or completed work alone: %j', overrides => {
    expect(batchTaskWillAutoRestart({ ...task('failed'), status: 'failed', stage: 'opening', reason: 'openai_route_error', ...overrides })).toBe(false)
  })

  it('never automatically restarts or claims another number after unconfirmed SMS code delivery', async () => {
    const c = await setup()
    c.start(credentials.slice(0, 1), settings)
    await flushPromises()
    server[0] = { ...server[0], status: 'failed', stage: 'sms_waiting', reason: 'sms_delivery_failed' }
    expect(batchTaskWillAutoRestart(server[0])).toBe(false)
    await c.refresh()
    await vi.advanceTimersByTimeAsync(30_000)
    expect(batchOAuthAPI.restart).not.toHaveBeenCalled()
    expect(batchOAuthAPI.sms).not.toHaveBeenCalled()
    expect(batchOAuthAPI.create).toHaveBeenCalledTimes(1)
  })

  it('starts only three accounts and advances one slot after completion', async () => {
    const c = await setup()
    c.start(credentials, settings)
    await flushPromises()
    expect(batchOAuthAPI.create).toHaveBeenCalledTimes(3)
    expect(c.activeCount.value).toBe(3)
    expect(c.pendingCount.value).toBe(2)
    server[0] = { ...server[0], status: 'completed', account_id: 55 }
    await c.refresh()
    expect(batchOAuthAPI.create).toHaveBeenCalledTimes(4)
    expect(c.activeCount.value).toBe(3)
    expect(created).toHaveBeenCalledTimes(1)
    expect(c.hasSecret(c.rows.value[0])).toBe(false)
  })
  it('sends exact shared config and separate idempotency keys without exposing passwords in UI rows', async () => {
    const c = await setup()
    const config = { ...settings, group_ids: [4, 9] }
    c.start(credentials, config)
    config.group_ids.push(999)
    await flushPromises()
    for (const [input] of vi.mocked(batchOAuthAPI.create).mock.calls) expect(input).toMatchObject(settings)
    expect(new Set(vi.mocked(batchOAuthAPI.create).mock.calls.map(([input]) => input.idempotency_key)).size).toBe(3)
    expect(JSON.stringify(c.rows.value)).not.toContain('password-')
    expect(JSON.stringify(c.rows.value)).not.toContain('JBSWY3')
  })
  it.each([undefined, 'phone_rejected'])('only checks a restored phone_required task and never purchases a number (%s)', async reason => {
    server = [{ ...task('restored'), stage: 'phone_required', reason, requires_sms_confirmation: true }]
    vi.mocked(batchOAuthAPI.sms).mockImplementation(async id => ({ task: server.find(item => item.task_id === id)!, sms: null }))
    await setup()
    await vi.advanceTimersByTimeAsync(5000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledExactlyOnceWith('restored', 'check')
    expect(batchOAuthAPI.sms.mock.calls.every(([, action]) => action === 'check')).toBe(true)
    expect(batchOAuthAPI.create).not.toHaveBeenCalled()

    scope.stop()
    vi.mocked(batchOAuthAPI.sms).mockClear()
    await setup()
    await vi.advanceTimersByTimeAsync(5000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledExactlyOnceWith('restored', 'check')
  })
  it('waits for confirmation when a newly started task reaches the phone node', async () => {
    const c = await setup()
    c.start(credentials.slice(0, 1), settings)
    await flushPromises()
    server[0] = { ...server[0], stage: 'phone_required', requires_sms_confirmation: true }
    await c.refresh()
    await vi.advanceTimersByTimeAsync(5000)
    expect(batchOAuthAPI.sms).not.toHaveBeenCalled()
  })
  it.each(['acquire', 'change', 'cancel'] as const)('does not send an unconfirmed SMS %s', async action => {
    server = [{ ...task('unconfirmed'), stage: 'phone_required' }]
    const c = await setup()
    await c.sms(c.rows.value[0], action)
    await c.sms(c.rows.value[0], action, false)
    expect(batchOAuthAPI.sms).not.toHaveBeenCalled()
  })
  it.each(['reason', 'code'])('shows only a fixed message for the known no-card %s', async field => {
    server = [{ ...task('no-card'), stage: 'phone_required' }]
    vi.mocked(batchOAuthAPI.sms).mockRejectedValueOnce({
      [field]: 'SMS_CARD_KEY_UNAVAILABLE', message: 'secret-provider-payload', metadata: { card_key: 'private-card-key' },
    })
    const c = await setup()
    await c.sms(c.rows.value[0], 'acquire', true)
    expect(c.rows.value[0].error).toBe('暂无待用接码卡密，请补充卡密后重试。')
    expect(JSON.stringify(c.rows.value)).not.toContain('secret-provider-payload')
    expect(JSON.stringify(c.rows.value)).not.toContain('private-card-key')
    await c.refresh()
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(1)
    server[0] = { ...server[0], stage: 'phone_submitting' }
    await c.refresh()
    expect(c.rows.value[0].error).toBe('')
  })
  it('keeps unknown SMS errors generic without leaking their response or request data', async () => {
    server = [{ ...task('sms-error'), stage: 'phone_required' }]
    vi.mocked(batchOAuthAPI.sms).mockRejectedValueOnce({
      reason: 'PRIVATE_PROVIDER_REASON', message: 'secret-provider-payload', config: { data: 'private-card-key' },
    })
    const c = await setup()
    await c.sms(c.rows.value[0], 'acquire', true)
    expect(c.rows.value[0].error).toBe('操作未确认，请刷新状态后重试。')
    expect(JSON.stringify(c.rows.value)).not.toContain('PRIVATE_PROVIDER_REASON')
    expect(JSON.stringify(c.rows.value)).not.toContain('secret-provider-payload')
    expect(JSON.stringify(c.rows.value)).not.toContain('private-card-key')
  })
  it('keeps polling an acquired session when another concurrent task has no card key', async () => {
    server = [
      { ...task('has-card'), stage: 'phone_required' },
      { ...task('no-card', 'other@example.test'), stage: 'phone_required' },
    ]
    vi.mocked(batchOAuthAPI.sms).mockImplementation(async (id) => {
      if (id === 'no-card') throw { code: 404, reason: 'SMS_CARD_KEY_UNAVAILABLE', message: 'unused-server-message' }
      server[0] = { ...server[0], stage: 'sms_waiting' }
      return { task: server[0], sms: { number: '+12025550123', status: 'waiting', expires_at: '' } }
    })
    const c = await setup()
    await Promise.all(c.rows.value.map(row => c.sms(row, 'acquire', true)))
    expect(c.rows.value[0].number).toBe('+12025550123')
    expect(c.rows.value[0].error).toBe('')
    expect(c.rows.value[1].error).toBe('暂无待用接码卡密，请补充卡密后重试。')
    await vi.advanceTimersByTimeAsync(4999)
    expect(vi.mocked(batchOAuthAPI.sms).mock.calls.filter(([, action]) => action === 'check')).toHaveLength(0)
    await vi.advanceTimersByTimeAsync(1)
    expect(batchOAuthAPI.sms).toHaveBeenLastCalledWith('has-card', 'check')
    expect(vi.mocked(batchOAuthAPI.sms).mock.calls.filter(([id]) => id === 'no-card')).toEqual([['no-card', 'acquire', true]])
    expect(c.rows.value[1].error).toBe('暂无待用接码卡密，请补充卡密后重试。')
  })
  it('claims only after confirmation and continues polling each existing SMS session by task', async () => {
    server = [{ ...task('first'), stage: 'phone_required' }, { ...task('second', 'other@example.test'), stage: 'sms_waiting' }]
    vi.mocked(batchOAuthAPI.sms).mockImplementation(async (id, action) => {
      const index = server.findIndex(t => t.task_id === id)
      const current = server[index]
      if (id === 'first' && action === 'check') return { task: current, sms: null }
      const result = { ...current, stage: 'sms_waiting' }
      server[index] = result
      return { task: result, sms: { status: 'waiting', number: id === 'first' ? '+12025550101' : '+12025550102', expires_at: '' } }
    })
    const c = await setup()
    expect(vi.mocked(batchOAuthAPI.sms).mock.calls).toContainEqual(['second', 'check'])
    await vi.advanceTimersByTimeAsync(3000)
    expect(vi.mocked(batchOAuthAPI.sms).mock.calls.every(([id, action]) => id === 'second' && action === 'check')).toBe(true)

    await c.sms(c.rows.value[0], 'acquire', true)
    expect(batchOAuthAPI.sms).toHaveBeenLastCalledWith('first', 'acquire', true)
    expect(c.rows.value[0].number).toBe('+12025550101')
    await vi.advanceTimersByTimeAsync(5000)
    await flushPromises()
    expect(vi.mocked(batchOAuthAPI.sms).mock.calls).toContainEqual(['first', 'check'])
    expect(vi.mocked(batchOAuthAPI.sms).mock.calls.filter(([, action]) => action === 'acquire')).toHaveLength(1)
    expect(batchOAuthAPI.create).not.toHaveBeenCalled()
  })
  it.each(['phone_required', 'sms_waiting'])('waits five seconds between failed SMS checks at %s while refreshing tasks every second', async stage => {
    server = [{ ...task('failed-poll'), stage, requires_sms_confirmation: true }]
    vi.mocked(batchOAuthAPI.sms).mockRejectedValue({
      code: 502, message: 'secret-provider-payload', config: { data: 'private-card-key' },
    })
    const c = await setup()
    const row = c.rows.value[0]
    expect(batchOAuthAPI.sms).toHaveBeenCalledExactlyOnceWith('failed-poll', 'check')

    for (let attempts = 1; attempts <= 3; attempts++) {
      expect(row.error).toBe('操作未确认，请刷新状态后重试。')
      expect(row.smsPollSeconds).toBeUndefined()
      expect(row.smsNextPollAt).toBe(Date.now() + 5000)
      const refreshes = vi.mocked(batchOAuthAPI.list).mock.calls.length
      await vi.advanceTimersByTimeAsync(4000)
      expect(batchOAuthAPI.list).toHaveBeenCalledTimes(refreshes + 4)
      expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(attempts)
      await c.refresh()
      expect(batchOAuthAPI.list).toHaveBeenCalledTimes(refreshes + 5)
      expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(attempts)
      await vi.advanceTimersByTimeAsync(1000)
      expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(attempts + 1)
    }
    expect(vi.mocked(batchOAuthAPI.sms).mock.calls.every(([, action]) => action === 'check')).toBe(true)
    expect(JSON.stringify(c.rows.value)).not.toContain('secret-provider-payload')
    expect(JSON.stringify(c.rows.value)).not.toContain('private-card-key')
  })
  it.each(['phone_required', 'sms_waiting'])('retains the last valid interval after SMS failures and resumes at the new interval at %s', async stage => {
    server = [{ ...task('cached-poll'), stage, requires_sms_confirmation: true }]
    const result = { task: server[0], sms: { number: '+12025550123', status: 'waiting', expires_at: '' } }
    vi.mocked(batchOAuthAPI.sms)
      .mockResolvedValueOnce({ ...result, poll_seconds: 7 })
      .mockRejectedValue({ code: 502 })
    const c = await setup()
    const row = c.rows.value[0]
    expect(row.smsPollSeconds).toBe(7)
    await vi.advanceTimersByTimeAsync(6000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(2)

    for (let attempts = 2; attempts <= 3; attempts++) {
      expect(row.error).toBe('操作未确认，请刷新状态后重试。')
      expect(row.smsPollSeconds).toBe(7)
      expect(row.smsNextPollAt).toBe(Date.now() + 7000)
      await vi.advanceTimersByTimeAsync(6000)
      await c.refresh()
      expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(attempts)
      await vi.advanceTimersByTimeAsync(1000)
      expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(attempts + 1)
    }

    vi.mocked(batchOAuthAPI.sms).mockResolvedValue({ ...result, poll_seconds: 0 })
    await vi.advanceTimersByTimeAsync(7000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(5)
    expect(row.error).toBe('')
    expect(row.smsPollSeconds).toBe(7)
    expect(row.smsNextPollAt).toBe(Date.now() + 7000)

    vi.mocked(batchOAuthAPI.sms).mockResolvedValue({ ...result, poll_seconds: 2 })
    await vi.advanceTimersByTimeAsync(6000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(5)
    await vi.advanceTimersByTimeAsync(1000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(6)
    expect(row.smsPollSeconds).toBe(2)
    await vi.advanceTimersByTimeAsync(1000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(6)
    await vi.advanceTimersByTimeAsync(1000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(7)
  })
  it('continues refreshing and completing another task while a failed SMS check waits to retry', async () => {
    server = [
      { ...task('failed-poll'), stage: 'sms_waiting' },
      task('finishing', 'other@example.test'),
    ]
    vi.mocked(batchOAuthAPI.sms).mockRejectedValue({ code: 502 })
    vi.mocked(batchOAuthAPI.complete).mockImplementationOnce(async () => {
      server[1] = { ...server[1], status: 'completed', stage: 'completed', account_id: 123 }
      return server[1]
    })
    const c = await setup()
    server[1] = { ...server[1], status: 'ready', stage: 'callback_received' }
    await vi.advanceTimersByTimeAsync(1000)
    expect(batchOAuthAPI.list).toHaveBeenCalledTimes(2)
    expect(batchOAuthAPI.complete).toHaveBeenCalledExactlyOnceWith('finishing')
    expect(c.rows.value[1].task?.status).toBe('completed')
    expect(created).toHaveBeenCalledOnce()
    expect(batchOAuthAPI.sms).toHaveBeenCalledExactlyOnceWith('failed-poll', 'check')
  })
  it('clears a stale batch phone while a confirmed provider rotation is still pending', async () => {
    server = [{ ...task('rotation'), stage: 'phone_required' }]
    const c = await setup()
    const row = c.rows.value[0]
    row.number = '+12025550123'
    row.smsPollSeconds = 30
    row.smsNextPollAt = Date.now() + 30_000
    vi.mocked(batchOAuthAPI.sms).mockResolvedValue({
      task: { ...server[0], stage: 'phone_required' },
      sms: { status: 'waiting', number: '', expires_at: '' },
      number_pending: true,
      poll_seconds: 2,
      local_stop: false,
    })

    await c.sms(row, 'change', true)

    expect(row.number).toBeUndefined()
    expect(row.smsPolling).toBe(true)
    expect(row.smsPollSeconds).toBe(2)
    expect(row.smsNextPollAt).toBe(Date.now() + 2000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledExactlyOnceWith('rotation', 'change', true)

    vi.mocked(batchOAuthAPI.sms).mockRejectedValueOnce({ code: 502 })
    await vi.advanceTimersByTimeAsync(1000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1000)
    expect(batchOAuthAPI.sms).toHaveBeenLastCalledWith('rotation', 'check')
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(2)
    expect(row.number).toBeUndefined()
    expect(row.smsPollSeconds).toBe(2)
    expect(row.smsNextPollAt).toBe(Date.now() + 2000)
    await vi.advanceTimersByTimeAsync(1000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(1000)
    expect(batchOAuthAPI.sms).toHaveBeenCalledTimes(3)
  })
  it('keeps ambiguous starts occupying slots and retries with the original idempotency key', async () => {
    vi.mocked(batchOAuthAPI.create).mockRejectedValueOnce(new Error('connection lost'))
    const c = await setup()
    c.start(credentials, settings)
    await flushPromises()
    const row = c.rows.value[0]
    expect(row.localStatus).toBe('uncertain')
    const key = vi.mocked(batchOAuthAPI.create).mock.calls[0][0].idempotency_key
    await c.retry(row)
    expect(vi.mocked(batchOAuthAPI.create).mock.calls[3][0].idempotency_key).toBe(key)
    expect(c.activeCount.value).toBe(3)
  })
  it('clears an ambiguous operation error after authoritative progress and completes the task', async () => {
    const c = await setup()
    c.start(credentials.slice(0, 1), settings)
    await flushPromises()
    const row = c.rows.value[0]
    server[0] = { ...server[0], status: 'failed', stage: 'password', reason: 'page_interaction_failed' }
    await c.refresh()
    vi.mocked(batchOAuthAPI.restart).mockImplementationOnce(async () => {
      server[0] = { ...server[0], status: 'running', stage: 'opening', reason: undefined, restart_count: 1 }
      throw new Error('reply lost after the server accepted restart')
    })
    c.retry(row)
    await flushPromises()
    expect(row.error).toBe('操作未确认，请刷新状态后重试。')

    server[0] = { ...server[0], status: 'ready', stage: 'callback_received' }
    vi.mocked(batchOAuthAPI.complete).mockImplementationOnce(async () => {
      server[0] = { ...server[0], status: 'completed', stage: 'completed', account_id: 777 }
      return { ...server[0] }
    })
    await c.refresh()

    expect(batchOAuthAPI.complete).toHaveBeenCalledWith(row.task?.task_id)
    expect(row.error).toBe('')
    expect(row.task?.status).toBe('completed')
  })
  it('stops pending work without creating it', async () => {
    const c = await setup()
    c.start(credentials, settings)
    await flushPromises()
    await c.cancelAll()
    expect(batchOAuthAPI.create).toHaveBeenCalledTimes(3)
    expect(batchOAuthAPI.cancel).toHaveBeenCalledTimes(3)
    expect(c.hasWork.value).toBe(false)
  })
  it('does not restart a historical blocked task after its login material was cleared', async () => {
    server = [{ ...task('blocked', 'person@example.test', 'blocked'), reason: 'captcha_required' }]
    vi.mocked(batchOAuthAPI.restart).mockImplementation(async id => {
      server[0] = { ...server[0], task_id: id, restart_count: 1 }
      return server[0]
    })
    const c = await setup()
    expect(batchOAuthAPI.restart).not.toHaveBeenCalled()
    expect(c.rows.value).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(9999)
    expect(batchOAuthAPI.restart).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(batchOAuthAPI.restart).not.toHaveBeenCalled()
  })
  it('stops polling and clears secrets on dispose, including a late request result', async () => {
    const c = await setup()
    c.start(credentials, settings)
    await flushPromises()
    const row = c.rows.value[0]
    expect(c.hasSecret(row)).toBe(true)
    scope.stop()
    expect(c.hasSecret(row)).toBe(false)
    const calls = vi.mocked(batchOAuthAPI.list).mock.calls.length
    await vi.advanceTimersByTimeAsync(60000)
    expect(batchOAuthAPI.list).toHaveBeenCalledTimes(calls)
  })
  it('requires fresh login material before retrying historical tasks', async () => {
    const server = Array.from({ length: 4 }, (_, index): BatchOAuthTask => ({
      ...task(`retry-${index}`),
      email: `retry-${index}@example.test`,
      status: 'failed',
      stage: 'opening',
      reason: 'proxy_unavailable',
      restart_count: 1,
    }))
    vi.mocked(batchOAuthAPI.list).mockResolvedValue({ items: server, max_concurrency: 3, max_restarts: 2 })
    vi.mocked(batchOAuthAPI.restart).mockImplementation(async id => {
      const current = server.find(item => item.task_id === id)!
      current.status = 'running'
      current.reason = undefined
      current.restart_count = 2
      return { ...current }
    })
    const c = await setup()
    for (const row of c.rows.value) c.retry(row)
    await flushPromises()
    expect(batchOAuthAPI.restart).not.toHaveBeenCalled()
    expect(c.pendingCount.value).toBe(0)
    await c.cancelAll()
    expect(c.pendingCount.value).toBe(0)
    c.retry(c.rows.value[3])
    expect(c.pendingCount.value).toBe(0)
    expect(c.rows.value[3].error).toContain('登录信息已从浏览器内存清除')
    server[0].status = 'completed'
    server[0].account_id = 100
    await c.refresh()
    expect(batchOAuthAPI.restart).not.toHaveBeenCalled()
    expect(c.pendingCount.value).toBe(0)
  })
  it('does not start any accounts until the initial server status is known', async () => {
    vi.mocked(batchOAuthAPI.list).mockRejectedValueOnce(new Error('offline'))
    const c = await setup()
    c.start(credentials, settings)
    expect(batchOAuthAPI.create).not.toHaveBeenCalled()
    expect(c.started.value).toBe(false)
  })
})
