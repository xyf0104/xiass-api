import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

type NavigationGuard = (
  to: Record<string, any>,
  from: Record<string, any>,
  next: ReturnType<typeof vi.fn>
) => Promise<void>

const routerHarness = vi.hoisted(() => ({
  guard: null as NavigationGuard | null,
  routes: [] as Array<Record<string, any>>,
}))

const authStore = vi.hoisted(() => ({
  checkAuth: vi.fn(),
  isAuthenticated: true,
  isAdmin: false,
  isWorkbenchAdmin: false,
  isSimpleMode: false,
  hasPendingAuthSession: false,
}))

const appStore = vi.hoisted(() => ({
  siteName: 'Sub2API',
  backendModeEnabled: false,
  publicSettingsLoaded: false,
  cachedPublicSettings: null as null | {
    payment_enabled?: boolean
    risk_control_enabled?: boolean
    model_pricing_enabled?: boolean
    channel_monitor_enabled?: boolean
    custom_menu_items?: []
  },
  fetchPublicSettings: vi.fn(),
}))

vi.mock('vue-router', () => ({
  createWebHistory: vi.fn(() => ({})),
  createRouter: vi.fn((options: { routes: Array<Record<string, any>> }) => {
    routerHarness.routes = options.routes
    return {
      beforeEach: vi.fn((guard: NavigationGuard) => {
        routerHarness.guard = guard
      }),
      afterEach: vi.fn(),
      onError: vi.fn(),
    }
  }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authStore,
}))

const hasGrant = vi.hoisted(() => vi.fn(async (id: number) => id === 8))
vi.mock('@/stores/poolStatus', () => ({ usePoolStatusStore: () => ({ hasGrant }) }))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStore,
}))

vi.mock('@/stores/adminSettings', () => ({
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))

vi.mock('@/stores/adminCompliance', () => ({
  useAdminComplianceStore: () => ({
    initialized: true,
    fetchStatus: vi.fn(),
    requireAcknowledgement: vi.fn(),
  }),
}))

vi.mock('@/composables/useNavigationLoading', () => ({
  useNavigationLoadingState: () => ({
    startNavigation: vi.fn(),
    endNavigation: vi.fn(),
    isLoading: { value: false },
  }),
}))

vi.mock('@/composables/useRoutePrefetch', () => ({
  useRoutePrefetch: () => ({
    triggerPrefetch: vi.fn(),
    cancelPendingPrefetch: vi.fn(),
    resetPrefetchState: vi.fn(),
  }),
}))

function createDeferred<T>() {
  let resolve!: (value: T | PromiseLike<T>) => void
  const promise = new Promise<T>((resolvePromise) => {
    resolve = resolvePromise
  })
  return { promise, resolve }
}

function runGuard(meta: Record<string, unknown>, path: string) {
  if (!routerHarness.guard) {
    throw new Error('router guard was not registered')
  }

  const next = vi.fn()
  const pool = /^\/pool-status\/(\d+)\/workbench$/.exec(path)
  const navigation = routerHarness.guard(
    {
      path,
      fullPath: path,
      name: pool ? 'PoolWorkbench' : routerHarness.routes.find(route => route.path === path)?.name ?? 'FeatureRoute',
      params: pool ? { grantID: pool[1] } : {},
      meta: { requiresAuth: true, ...meta },
    },
    {},
    next
  )
  return { navigation, next }
}

describe('feature route guard', () => {
  beforeAll(async () => {
    await import('@/router')
  })

  beforeEach(() => {
    authStore.isAuthenticated = true
    authStore.isAdmin = false
    authStore.isWorkbenchAdmin = false
    appStore.backendModeEnabled = false
    authStore.isSimpleMode = false
    appStore.publicSettingsLoaded = false
    appStore.cachedPublicSettings = null
    appStore.fetchPublicSettings.mockReset()
  })

  it('checks the selected grant on every visit, without promoting the user', async () => {
    const allowed = runGuard({ requiresAdmin: true }, '/pool-status/8/workbench')
    await allowed.navigation
    expect(allowed.next).toHaveBeenCalledWith()
    const other = runGuard({ requiresAdmin: true }, '/pool-status/9/workbench')
    await other.navigation
    expect(other.next).toHaveBeenCalledWith({ name: 'PoolStatus' })
    hasGrant.mockResolvedValueOnce(false)
    const revoked = runGuard({ requiresAdmin: true }, '/pool-status/8/workbench')
    await revoked.navigation
    expect(revoked.next).toHaveBeenCalledWith({ name: 'PoolStatus' })
    const admin = runGuard({ requiresAdmin: true }, '/admin/accounts')
    await admin.navigation
    expect(admin.next).toHaveBeenCalledWith('/dashboard')
  })

  it('limits delegated management to the workbench even on direct navigation', async () => {
    const path = '/admin/openai-reauthorization'
    const meta = { requiresAdmin: true }
    const denied = runGuard(meta, path)
    await denied.navigation
    expect(denied.next).toHaveBeenCalledWith('/dashboard')
    authStore.isWorkbenchAdmin = true
    for (const backendOnly of [false, true]) {
      appStore.backendModeEnabled = backendOnly
      const allowed = runGuard(meta, '/pool-status/8/workbench')
      await allowed.navigation
      expect(allowed.next).toHaveBeenCalledWith()
      const invalid = runGuard(meta, '/pool-status/0/workbench')
      await invalid.navigation
      expect(invalid.next).toHaveBeenCalledWith({ name: 'PoolStatus' })
      for (const other of [path, '/admin/users', '/admin/team-child-creation', '/admin/accounts', '/admin/settings']) {
        const blocked = runGuard(meta, other)
        await blocked.navigation
        expect(blocked.next).toHaveBeenCalledWith('/pool-status')
      }
    }
  })

  it('keeps XIASS model pricing and channel status as separate user-facing pages', () => {
    const pricing = routerHarness.routes.find((route) => route.path === '/pricing')
    const monitor = routerHarness.routes.find((route) => route.path === '/monitor')
    const availableChannels = routerHarness.routes.find((route) => route.path === '/available-channels')

    expect(pricing?.meta?.requiresModelPricing).toBe(true)
    expect(monitor?.name).toBe('ChannelStatus')
    expect(monitor?.alias).toBe('/pricing/monitor')
    expect(monitor?.meta?.requiresChannelMonitor).toBe(true)
    expect(monitor?.redirect).toBeUndefined()
    expect(availableChannels?.redirect).toEqual({ name: 'UserPricing' })
  })

  it('waits for the first public-settings request before deciding payment access', async () => {
    const deferred = createDeferred<{ payment_enabled: boolean }>()
    appStore.fetchPublicSettings.mockImplementation(async () => {
      const settings = await deferred.promise
      appStore.cachedPublicSettings = settings
      appStore.publicSettingsLoaded = true
      return settings
    })

    const { navigation, next } = runGuard({ requiresPayment: true }, '/purchase')

    await vi.waitFor(() => expect(appStore.fetchPublicSettings).toHaveBeenCalledTimes(1))
    expect(next).not.toHaveBeenCalled()

    deferred.resolve({ payment_enabled: true })
    await navigation
    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith()
  })

  it.each([
    ['payment', { requiresPayment: true }, '/purchase'],
    ['risk control', { requiresRiskControl: true }, '/admin/risk-control'],
    ['model pricing', { requiresModelPricing: true }, '/pricing'],
  ])('does not treat a failed %s settings load as explicitly disabled', async (_name, meta, path) => {
    authStore.isAdmin = meta.requiresRiskControl === true
    appStore.fetchPublicSettings.mockResolvedValue(null)

    const { navigation, next } = runGuard(meta, path)
    await navigation

    expect(appStore.publicSettingsLoaded).toBe(false)
    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith()
  })

  it.each([
    ['payment', { requiresPayment: true }, { payment_enabled: false }, '/dashboard'],
    [
      'risk control',
      { requiresRiskControl: true },
      { risk_control_enabled: false },
      '/admin/settings',
    ],
    [
      'model pricing',
      { requiresModelPricing: true },
      { model_pricing_enabled: false },
      '/dashboard',
    ],
  ])('redirects when loaded settings explicitly disable %s', async (_name, meta, settings, target) => {
    authStore.isAdmin = meta.requiresRiskControl === true
    appStore.cachedPublicSettings = settings
    appStore.publicSettingsLoaded = true

    const { navigation, next } = runGuard(meta, '/feature')
    await navigation

    expect(appStore.fetchPublicSettings).not.toHaveBeenCalled()
    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith(target)
  })
})
