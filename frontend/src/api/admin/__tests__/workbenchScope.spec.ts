import { describe, expect, it, vi } from 'vitest'
import { apiClient } from '@/api/client'
import { createWorkbenchAPI } from '../workbench'
import { createBatchOAuthAPI } from '../openaiBatchOAuth'
import { createOpenAIReauthorizationAPI } from '../openaiReauthorization'
import { workbenchClient } from '../workbenchClient'
import { adminComplianceAPI } from '../compliance'

vi.mock('@/api/client', () => ({ apiClient: {
  get: vi.fn(async () => ({ data: { items: [] } })), post: vi.fn(async () => ({ data: {} })), delete: vi.fn(async () => ({ data: {} })),
} }))

describe('workbench scopes', () => {
  it('keeps grants local to the client, including polls, mutations and blob requests', async () => {
    const one = createBatchOAuthAPI(11)
    const two = createOpenAIReauthorizationAPI(22)
    await createWorkbenchAPI(11).options()
    await two.accounts([1, 2])
    await one.list()
    await one.cancel('abc')
    await two.remove('def')
    await workbenchClient(22).get('/frame', { params: { extra: 1, pool_grant_id: 42 }, responseType: 'blob' })
    expect(vi.mocked(apiClient.get).mock.calls.map(c => c[1]?.params.pool_grant_id)).toEqual([11, 22, 11, 22])
    expect(vi.mocked(apiClient.get).mock.calls[3][1]).toMatchObject({ responseType: 'blob', params: { extra: 1 } })
    expect(vi.mocked(apiClient.post).mock.calls[0][2]?.params.pool_grant_id).toBe(11)
    expect(vi.mocked(apiClient.delete).mock.calls[0][1]?.params.pool_grant_id).toBe(22)
    expect(workbenchClient()).toBe(apiClient)
    expect(() => workbenchClient(0)).toThrow()
  })

  it('scopes both compliance requests to the selected grant', async () => {
    const payload = { phrase: 'test', language: 'zh' }
    await adminComplianceAPI.getStatus(11)
    await adminComplianceAPI.accept(payload, 11)
    expect(apiClient.get).toHaveBeenLastCalledWith('/admin/compliance', { params: { pool_grant_id: 11 } })
    expect(apiClient.post).toHaveBeenLastCalledWith('/admin/compliance/accept', payload, { params: { pool_grant_id: 11 } })
  })
})
