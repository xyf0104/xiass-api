import { createPinia, setActivePinia } from 'pinia'
import { reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import PoolStatusView from '../PoolStatusView.vue'
import Icon from '@/components/icons/Icon.vue'
import { usePoolStatusStore } from '@/stores/poolStatus'

const { scopes, members, refresh, setSchedulable } = vi.hoisted(() => ({
  scopes: vi.fn(), members: vi.fn(), refresh: vi.fn(), setSchedulable: vi.fn()
}))
const auth = reactive({
  isAuthenticated: true, user: { id: 2, role: 'user' },
  get isAdmin() { return this.user.role === 'admin' },
  get isWorkbenchAdmin() { return this.user.role === 'workbench_admin' }
})
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/api/poolStatus', () => ({ poolStatusAPI: { scopes, members, refresh, setSchedulable } }))
vi.mock('vue-router', () => ({ RouterLink: { props: ['to'], template: '<a :data-route="to.name" :data-grant="to.params?.grantID"><slot /></a>' } }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<slot />' } }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))
const scope = { id: 7, name: 'Plus', group_name: 'Fast' }
const member = { id: 101, status: 'active', five_hour: { remaining: 0 }, seven_day: { remaining: null } }

beforeEach(() => {
  setActivePinia(createPinia())
  vi.resetAllMocks()
  auth.isAuthenticated = true
  auth.user.id = 2
  auth.user.role = 'user'
})

afterEach(() => { vi.useRealTimers() })

describe('PoolStatusView', () => {
  it('shows concurrency for all statuses, including requests finishing after a pause', async () => {
    scopes.mockResolvedValue([scope])
    const base = { ...member, refreshable: true, schedulable: true, concurrency: 5 }
    const slow = { ...base, id: 107, suspected_rate_limit: true, current_concurrency: 2 }
    const quota = { ...base, status: 'quota', current_concurrency: 0 }
    const limited = { ...slow, id: 102, status: 'limited' }
    const idle = { ...base, id: 103, current_concurrency: 0 }
    members.mockResolvedValue([quota, slow, limited, idle, { ...base, id: 109 }])
    refresh.mockResolvedValue([quota, { ...idle, current_concurrency: 5 }])
    const w = mount(PoolStatusView)
    await flushPromises()
    const rows = () => w.findAll('.pool-row')
    expect(rows().map(r => r.get('.state').text())).toEqual(['suspected', 'active', 'active', 'quota', 'limited'].map(s => `poolStatus.states.${s}`))
    expect(rows().map(r => r.get('.capacity').text())).toEqual(['2/5', '0/5', '--/5', '0/5', '2/5'])
    expect(w.get('.capacity .bg-yellow-100').attributes('title')).toBe('poolStatus.capacityHint')
    expect(w.text()).toContain('poolStatus.suspectedCount')
    expect(w.find('[role=switch]').exists()).toBe(false)
    await w.get('button').trigger('click')
    await flushPromises()
    expect(rows()[0].get('.capacity .bg-red-100').text()).toBe('5/5')
    expect(w.text()).not.toContain('poolStatus.suspectedCount')
    w.unmount()
  })

  it('ranks available, other stops, 5h then 7d pauses and reorders after refresh', async () => {
    scopes.mockResolvedValue([scope])
    const base = { ...member, refreshable: true, schedulable: true, concurrency: 5, current_concurrency: 0 }
    const week = { ...base, id: 110, status: 'limited', quota_pause_window: '7d' }
    const short = { ...base, id: 111, status: 'quota', quota_pause_window: '5h' }
    const paused = { ...base, id: 112, status: 'paused', schedulable: false }
    const active = { ...base, id: 113, current_concurrency: 2 }
    const weekOnly = { ...week, id: 114, status: 'quota', weekly_only: true }
    const limited = { ...short, id: 115, status: 'limited' }
    members.mockResolvedValue([week, short, paused, active, weekOnly, limited])
    refresh.mockResolvedValue([week, short, paused, active, { ...base, id: 114 }, limited])
    const w = mount(PoolStatusView)
    await flushPromises()
    const ids = () => w.findAll('.pool-row .account').map(r => r.text().split('#').pop())
    expect(ids()).toEqual(['113', '112', '111', '115', '110', '114'])
    expect(w.findAll('.capacity').map(b => b.text())).toEqual(['2/5', '0/5', '0/5', '0/5', '0/5', '0/5'])
    await w.get('button').trigger('click')
    await flushPromises()
    expect(ids()).toEqual(['113', '114', '112', '111', '115', '110'])
    w.unmount()
  })

  it('clears global occupancy before showing personal counts for the same pool and account', async () => {
    auth.user.role = 'admin'
    scopes.mockResolvedValue([{ ...scope, group_name: '' }])
    const base = { ...member, concurrency: 5, schedulable: true, refreshable: true }
    members.mockResolvedValueOnce([{ ...base, current_concurrency: 5 }])
      .mockResolvedValueOnce([{ ...base, current_concurrency: 2 }])
      .mockResolvedValueOnce([{ ...base, current_concurrency: 0 }])
    refresh.mockResolvedValueOnce([{ ...base, current_concurrency: 1 }])
    const w = mount(PoolStatusView)
    await flushPromises()
    const badge = () => w.get('.capacity > span')
    expect(badge().text()).toBe('5/5')
    expect(badge().attributes('title')).toBe('poolStatus.capacityHint')
    auth.user.role = 'workbench_admin'
    await flushPromises()
    expect(badge().text()).toBe('2/5')
    expect(badge().attributes('title')).toBe('poolStatus.capacityHint')
    expect(w.find('.capacity .bg-red-100').exists()).toBe(false)
    await w.get('button').trigger('click')
    await flushPromises()
    expect(badge().text()).toBe('1/5')
    auth.user.id = 3
    await flushPromises()
    expect(badge().text()).toBe('0/5')
    w.unmount()
  })

  it.each(['admin', 'workbench_admin'])('persists a single switch, re-reads the actual status and never refreshes upstream for %s', async role => {
    auth.user.role = role
    const on = { ...member, schedulable: true, refreshable: true }
    const other = { ...on, id: 102 }
    scopes.mockResolvedValue([scope])
    members.mockResolvedValueOnce([on, other])
      .mockResolvedValueOnce([{ ...on, schedulable: false, status: 'paused' }, other])
      .mockResolvedValueOnce([{ ...on, status: 'quota' }, other])
    const w = mount(PoolStatusView)
    await flushPromises()
    const target = () => w.findAll('.pool-row').find(r => r.text().includes('#101'))!
    const toggle = () => target().get('[role=switch]')
    expect(toggle().attributes('aria-checked')).toBe('true')
    await toggle().trigger('click')
    await flushPromises()
    expect(setSchedulable).toHaveBeenCalledWith(7, 101, false, expect.any(AbortSignal))
    expect(toggle().attributes('aria-checked')).toBe('false')
    expect(w.get('.pool-row').text()).toContain('#102')
    expect(target().get('.state').text()).toBe('poolStatus.states.paused')
    await toggle().trigger('click')
    await flushPromises()
    expect(setSchedulable).toHaveBeenLastCalledWith(7, 101, true, expect.any(AbortSignal))
    expect(toggle().attributes('aria-checked')).toBe('true')
    expect(target().get('.state').text()).toBe('poolStatus.states.quota')
    expect(refresh).not.toHaveBeenCalled()
    w.unmount()
  })

  it('retains the switch on error, blocks duplicate actions and ignores changes after switching pools', async () => {
    auth.user.role = 'workbench_admin'
    scopes.mockResolvedValue([scope, { ...scope, id: 9 }])
    members.mockResolvedValueOnce([{ ...member, schedulable: true }]).mockResolvedValue([{ ...member, id: 202 }])
    let finish!: () => void
    setSchedulable.mockRejectedValueOnce({ status: 503 }).mockReturnValueOnce(new Promise<void>(resolve => { finish = resolve }))
    const w = mount(PoolStatusView)
    await flushPromises()
    const toggle = w.get('[role=switch]')
    await toggle.trigger('click')
    await flushPromises()
    expect(toggle.attributes('aria-checked')).toBe('true')
    expect(w.text()).toContain('poolStatus.toggleFailed')
    await toggle.trigger('click')
    expect(toggle.attributes('disabled')).toBeDefined()
    await w.get('select').setValue('9')
    expect(setSchedulable.mock.calls[1][3].aborted).toBe(true)
    finish()
    await flushPromises()
    expect(members).toHaveBeenCalledTimes(2)
    expect(w.text()).toContain('#202')
    expect(w.text()).not.toContain('#101')
    w.unmount()
  })

  it('links administrators to the same workbench as account management', async () => {
    auth.user.role = 'admin'
    scopes.mockResolvedValue([scope])
    members.mockResolvedValue([])
    const w = mount(PoolStatusView)
    await flushPromises()
    const link = w.get('[data-testid="pool-workbench"]')
    expect(link.attributes('data-route')).toBe('AdminOpenAIReauthorization')
    expect(link.attributes('data-grant')).toBeUndefined()
    expect(link.getComponent(Icon).props('name')).toBe('userPlus')
    expect(link.classes()).toContain('btn-secondary')
    w.unmount()
  })

  it('opens the workbench for the selected grant, even for an empty pool', async () => {
    scopes.mockResolvedValue([scope, { ...scope, id: 8, name: 'Second' }])
    members.mockResolvedValue([])
    const w = mount(PoolStatusView)
    await flushPromises()
    const link = () => w.get('[data-testid="pool-workbench"]')
    expect(link().attributes('data-route')).toBe('PoolWorkbench')
    expect(link().getComponent(Icon).props('name')).toBe('userPlus')
    expect(link().attributes('data-grant')).toBe('7')
    await w.get('select').setValue('8')
    await flushPromises()
    expect(link().attributes('data-grant')).toBe('8')
    expect(w.find('button.btn-primary').exists()).toBe(false)
    w.unmount()
  })

  it('adds and revokes workbench access in the same user session', async () => {
    scopes.mockResolvedValueOnce([]).mockResolvedValueOnce([scope]).mockResolvedValue([])
    members.mockResolvedValue([member])
    const w = mount(PoolStatusView)
    await flushPromises()
    const hasLink = () => w.find('[data-testid="pool-workbench"]').exists()
    expect(hasLink()).toBe(false)
    expect(await usePoolStatusStore().hasGrant(7)).toBe(true)
    await flushPromises()
    expect(hasLink()).toBe(true)
    expect(await usePoolStatusStore().hasGrant(7)).toBe(false)
    await flushPromises()
    expect(hasLink()).toBe(false)
    expect(w.text()).not.toContain('#101')
    expect(auth.user.role).toBe('user')
    w.unmount()
  })

  it('refreshes only on demand, keeps rows visible and distinguishes partial failures from unused quotas', async () => {
    auth.user.role = 'admin'
    const a = { ...member, refreshable: true, name: 'Plus 01', five_hour: { remaining: null, reset_passed: true }, seven_day: { remaining: 60 } }
    const b = { ...member, id: 102, refreshable: true, name: 'Plus 02', weekly_only: true, seven_day: { remaining: 19 } }
    scopes.mockResolvedValue([scope])
    members.mockResolvedValue([a, b])
    let finish!: (items: unknown[]) => void
    refresh.mockReturnValue(new Promise(resolve => { finish = resolve }))
    const w = mount(PoolStatusView)
    await flushPromises()
    expect(refresh).not.toHaveBeenCalled()
    expect(w.get('.pool-row .account + .account-name').text()).toBe('Plus 01')
    expect(w.get('.meter').attributes('title')).toBe('poolStatus.resetPassed')
    expect(w.get('.meter').text()).toContain('poolStatus.pending')
    expect(w.text()).toContain('poolStatus.pendingCount')
    await w.get('button').trigger('click')
    await flushPromises()
    expect(refresh).toHaveBeenCalledWith(scope.id, expect.any(AbortSignal))
    expect(w.get('button').attributes('disabled')).toBeDefined()
    expect(w.text()).toContain('40%')
    finish([{ ...a, five_hour: { remaining: 100 }, refresh_result: 'updated' }, { ...b, refresh_result: 'failed' }])
    await flushPromises()
    expect(w.get('[data-test="usage-progress-row"]').text()).toBe('5h0%')
    expect(w.text()).toContain('81%')
    expect(w.text()).toContain('poolStatus.refreshed')
    expect(w.text()).toContain('poolStatus.refreshFailures')
    expect(w.get('.refresh-error').text()).toBe('poolStatus.refreshFailed')
    expect(w.findAll('[data-test="usage-progress-row"]')).toHaveLength(3)
    expect(w.get('button').attributes('disabled')).toBeUndefined()
    w.unmount()
  })

  it.each([[0, 84], [100, 100]])('keeps each countdown next to its own used percentage (%i/%i remaining)', async (five, week) => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    vi.setSystemTime(new Date('2026-12-14T00:00:00Z'))
    scopes.mockResolvedValue([scope])
    members.mockResolvedValue([{ ...member,
      five_hour: { remaining: five, reset_at: '2026-12-14T00:55:00Z' },
      seven_day: { remaining: week, reset_at: '2026-12-20T07:00:00Z' }
    }])
    const w = mount(PoolStatusView)
    await flushPromises()
    const meters = () => w.findAll('[data-test="usage-progress-row"]').map(row => row.findAll('span').map(s => s.text()))
    expect(meters()).toEqual([['5h', `${100 - five}%`, '55m'], ['7d', `${100 - week}%`, '6d 7h']])
    await vi.advanceTimersByTimeAsync(60_000)
    await flushPromises()
    expect(meters()).toEqual([['5h', `${100 - five}%`, '54m'], ['7d', `${100 - week}%`, '6d 6h']])
    expect(refresh).not.toHaveBeenCalled()
    w.unmount()
  })

  it.each(['user', 'admin'])('shows each email once and account management utilization bars for %s', async role => {
    auth.user.role = role
    scopes.mockResolvedValue([scope])
    members.mockResolvedValue([{ ...member, name: 'Plus 01 - admin@example.org', email: 'admin@example.org',
      five_hour: { remaining: 0, reset_at: new Date(Date.now() + 3900000).toISOString() },
      seven_day: { remaining: 84, reset_at: new Date(Date.now() + 540000000).toISOString() } }])
    const w = mount(PoolStatusView)
    await flushPromises()
    expect(w.get('.account + .account-name').text()).toBe('Plus 01')
    expect(w.get('.account-name + .account-email').text()).toBe('admin@example.org')
    expect(w.text().match(/admin@example.org/g)).toHaveLength(1)
    expect(w.text()).not.toContain('poolStatus.remaining')
    const bars = w.findAll('[data-test="usage-progress-row"]')
    expect(bars[0].text()).toContain('100%')
    expect(bars[0].get('.bg-red-500').attributes('style')).toContain('100%')
    expect(bars[1].text()).toContain('16%')
    expect(bars[1].get('.bg-green-500').attributes('style')).toContain('16%')
    expect(bars[1].text()).toContain('6d')
    w.unmount()
  })

  it('does not apply in-flight upstream results to another scope or query API keys as OAuth', async () => {
    scopes.mockResolvedValue([scope, { ...scope, id: 8, name: 'Second' }])
    members.mockResolvedValueOnce([{ ...member, refreshable: true }]).mockResolvedValue([
      { ...member, id: 203, refreshable: false, five_hour: { remaining: null } }
    ])
    let finish!: (items: unknown[]) => void
    refresh.mockReturnValue(new Promise(resolve => { finish = resolve }))
    const w = mount(PoolStatusView)
    await flushPromises()
    await w.get('button').trigger('click')
    await flushPromises()
    await w.get('select').setValue('8')
    await flushPromises()
    expect(refresh.mock.calls[0][1].aborted).toBe(true)
    finish([{ ...member, name: 'Private', refresh_result: 'updated' }])
    await flushPromises()
    expect(w.text()).not.toContain('Private')
    expect(w.text()).toContain('#203')
    expect(w.text()).toContain('poolStatus.notReported')
    expect(w.find('.meter').exists()).toBe(false)
    await w.get('button').trigger('click')
    await flushPromises()
    expect(refresh).toHaveBeenCalledTimes(1)
    w.unmount()
  })

  it('preserves the last read on a transient error and drops revoked access', async () => {
    scopes.mockResolvedValue([scope])
    members.mockResolvedValue([{ ...member, refreshable: true, name: 'Plus 01', email: 'plus01@example.org' }])
    refresh.mockRejectedValueOnce({ status: 503 }).mockRejectedValueOnce({ status: 404 })
    const w = mount(PoolStatusView)
    await flushPromises()
    await w.get('button').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('poolStatus.retained')
    expect(w.text()).toContain('#101')
    expect(w.text()).toContain('plus01@example.org')
    scopes.mockResolvedValueOnce([scope]).mockResolvedValue([])
    await w.get('button').trigger('click')
    await flushPromises()
    expect(w.text()).not.toContain('#101')
    expect(w.text()).not.toContain('plus01@example.org')
    expect(w.text()).toContain('poolStatus.denied')
    w.unmount()
  })

  it('lets admins switch pools and clears members immediately on a role change', async () => {
    auth.user.role = 'admin'
    scopes.mockResolvedValueOnce([{ ...scope, group_name: '' }, { id: 8, name: 'Second', group_name: '' }]).mockResolvedValue([])
    members.mockResolvedValueOnce([member]).mockResolvedValue([{ ...member, id: 202 }])
    const w = mount(PoolStatusView)
    await flushPromises()
    expect(w.findAll('option').map(o => o.text())).toEqual(['Plus', 'Second'])
    expect(w.text()).toContain('#101')
    await w.get('select').setValue('8')
    await flushPromises()
    expect(w.text()).toContain('#202')
    auth.user.role = 'user'
    expect(usePoolStatusStore().scopes).toEqual([])
    await flushPromises()
    expect(w.text()).not.toContain('#202')
    expect(w.text()).toContain('poolStatus.denied')
    w.unmount()
  })

  it('never requests accounts when the viewer has no grants', async () => {
    scopes.mockResolvedValue([])
    const w = mount(PoolStatusView)
    await flushPromises()
    expect(members).not.toHaveBeenCalled()
    expect(w.text()).toContain('poolStatus.denied')
    w.unmount()
  })

  it('distinguishes missing and zero quotas, clears on revocation and hides the menu', async () => {
    scopes.mockResolvedValueOnce([scope]).mockResolvedValue([])
    members.mockResolvedValue([member])
    const w = mount(PoolStatusView)
    await flushPromises()
    expect(w.text()).toContain('Plus · Fast')
    expect(w.text()).toContain('#101')
    expect(w.text()).toContain('100%')
    expect(w.get('.pending').text()).toContain('poolStatus.missing')
    expect(w.findAll('[data-test="usage-progress-row"]')).toHaveLength(1)
    await w.get('button').trigger('click')
    await flushPromises()
    expect(usePoolStatusStore().scopes).toHaveLength(0)
    expect(w.text()).not.toContain('#101')
    w.unmount()
  })

  it('shows only the weekly meter for weekly-only members and drops unused columns for a whole pool', async () => {
    const weekly = { ...member, id: 202, weekly_only: true, five_hour: { remaining: null }, seven_day: { remaining: 5 } }
    scopes.mockResolvedValue([scope])
    members.mockResolvedValueOnce([member, weekly]).mockResolvedValue([weekly])
    const w = mount(PoolStatusView)
    await flushPromises()
    const rows = w.findAll('.pool-row')
    expect(rows[0].findAll('.meter')).toHaveLength(2)
    expect(rows[1].findAll('.meter')).toHaveLength(1)
    expect(rows[1].get('.weekly-note').text()).toBe('poolStatus.weeklyOnly')
    expect(rows[1].get('.meter').text()).toContain('95%')
    expect(w.findAll('.pool-head > span')).toHaveLength(6)
    await w.get('button').trigger('click')
    await flushPromises()
    expect(w.findAll('.pool-head > span')).toHaveLength(5)
    expect(w.find('.weekly-note').exists()).toBe(false)
    expect(w.findAll('[data-test="usage-progress-row"]')).toHaveLength(1)
    w.unmount()
  })

  it('ignores late responses when switching grants or signing out', async () => {
    scopes.mockResolvedValue([scope, { ...scope, id: 8, name: 'New' }])
    let resolve!: (rows: typeof member[]) => void
    members.mockReturnValueOnce(new Promise(done => { resolve = done })).mockResolvedValue([{ ...member, id: 202 }])
    const w = mount(PoolStatusView)
    await flushPromises()
    await w.get('select').setValue('8')
    resolve([member])
    await flushPromises()
    expect(w.text()).toContain('#202')
    expect(w.text()).not.toContain('#101')
    auth.isAuthenticated = false
    await flushPromises()
    expect(w.text()).not.toContain('#202')
    expect(usePoolStatusStore().scopes).toEqual([])
    w.unmount()
  })
})
