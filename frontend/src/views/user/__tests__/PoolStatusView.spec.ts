import { createPinia, setActivePinia } from 'pinia'
import { reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import PoolStatusView from '../PoolStatusView.vue'
import { usePoolStatusStore } from '@/stores/poolStatus'

const { scopes, members } = vi.hoisted(() => ({ scopes: vi.fn(), members: vi.fn() }))
const auth = reactive({ isAuthenticated: true, user: { id: 2, role: 'user' } })
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/api/poolStatus', () => ({ poolStatusAPI: { scopes, members } }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<slot />' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
const scope = { id: 7, name: 'Plus', group_name: 'Fast' }
const member = { id: 101, status: 'active', five_hour: { remaining: 0 }, seven_day: { remaining: null } }

beforeEach(() => {
  setActivePinia(createPinia())
  vi.resetAllMocks()
  auth.isAuthenticated = true
  auth.user.id = 2
})

describe('PoolStatusView', () => {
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
    expect(w.text()).toContain('0%')
    expect(w.text()).not.toContain('100%')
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
    expect(rows[1].get('.meter').text()).toContain('5%')
    expect(w.findAll('.pool-head > span')).toHaveLength(7)
    await w.get('button').trigger('click')
    await flushPromises()
    expect(w.findAll('.pool-head > span')).toHaveLength(5)
    expect(w.find('.weekly-note').exists()).toBe(false)
    expect(w.findAll('.reset')).toHaveLength(1)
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
