import { describe, expect, it, vi } from 'vitest'
import { getPublicSettings } from '../auth'

const get = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ apiClient: { get } }))

describe('public settings during startup', () => {
  it('shares only concurrent reads; failed reads are retried and later reads are fresh', async () => {
    get.mockRejectedValueOnce(new Error('network'))
    const failing = getPublicSettings()
    expect(getPublicSettings()).toBe(failing)
    await expect(failing).rejects.toThrow('network')
    get.mockResolvedValueOnce({ data: { site_name: 'initial' } })
    const [login, app] = await Promise.all([getPublicSettings(), getPublicSettings()])
    expect(login.site_name).toBe('initial')
    expect(app).toEqual(login)
    get.mockResolvedValueOnce({ data: { site_name: 'changed' } })
    expect((await getPublicSettings()).site_name).toBe('changed')
    expect(get).toHaveBeenCalledTimes(3)
  })
})
