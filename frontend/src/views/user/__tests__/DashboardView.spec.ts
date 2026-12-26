import { mount, flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import DashboardView from '../DashboardView.vue'

const { stats, query, refreshUser, trend, models } = vi.hoisted(() => ({
  stats: vi.fn(), query: vi.fn(), refreshUser: vi.fn(), trend: vi.fn(), models: vi.fn()
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ refreshUser }) }))
vi.mock('@/api/usage', () => ({
  usageAPI: { getDashboardStats: stats, getDashboardTrend: trend, getDashboardModels: models, query }
}))
vi.mock('@/api/user', () => ({ getMyPlatformQuotas: async () => ({ platform_quotas: [] }) }))
vi.mock('@/components/common/LoadingSpinner.vue', () => ({ default: { template: '<div class="spinner" />' } }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/components/user/dashboard/UserDashboardStats.vue', () => ({ default: { template: '<div class="stats" />' } }))
vi.mock('@/components/user/dashboard/UserDashboardCharts.vue', () => ({
  default: {
    props: ['trend'],
    template: '<button class="refresh" @click="$emit(\'refresh\')">{{ trend[0]?.date }}</button>'
  }
}))
vi.mock('@/components/user/dashboard/UserDashboardRecentUsage.vue', () => ({
  default: { props: ['data'], template: '<div class="recent">{{ data[0]?.id }}</div>' }
}))
vi.mock('@/components/user/dashboard/UserDashboardQuickActions.vue', () => ({ default: { template: '<div />' } }))

describe('user dashboard request lifecycle', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    stats.mockResolvedValue({})
    query.mockResolvedValue({ items: [{ id: 1 }] })
    trend.mockResolvedValue({ trend: [{ date: 'current' }] })
    models.mockResolvedValue({ models: [] })
    refreshUser.mockResolvedValue({})
  })

  it('lets the user retry after a failed first request', async () => {
    stats.mockRejectedValueOnce(new Error('offline'))
    const wrapper = mount(DashboardView, { global: { mocks: { $t: (key: string) => key } } })
    await flushPromises()
    await wrapper.get('[data-test="dashboard-retry"]').trigger('click')
    await flushPromises()
    expect(stats).toHaveBeenCalledTimes(2)
    expect(wrapper.find('.stats').exists()).toBe(true)
    wrapper.unmount()
  })

  it('does not block the dashboard on balance refresh and only asks for five records', async () => {
    refreshUser.mockImplementation(() => new Promise(() => {}))
    const wrapper = mount(DashboardView)
    await flushPromises()
    expect(wrapper.find('.stats').exists()).toBe(true)
    expect(query).toHaveBeenCalledWith(expect.objectContaining({ page: 1, page_size: 5 }), expect.anything())
    const { signal } = query.mock.calls[0][1]
    wrapper.unmount()
    expect(signal.aborted).toBe(true)
  })

  it('keeps the dashboard visible and ignores a previous refresh completing late', async () => {
    let resolveOld!: (value: unknown) => void
    trend.mockReturnValueOnce(new Promise(resolve => { resolveOld = resolve }))
    const wrapper = mount(DashboardView)
    await flushPromises()
    stats.mockReturnValueOnce(new Promise(() => {}))
    await wrapper.get('.refresh').trigger('click')
    expect(query.mock.calls[0][1].signal.aborted).toBe(true)
    resolveOld({ trend: [{ date: 'stale' }] })
    await flushPromises()
    expect(wrapper.get('.refresh').text()).toBe('current')
    expect(wrapper.get('.recent').text()).toBe('1')
    wrapper.unmount()
  })
})
