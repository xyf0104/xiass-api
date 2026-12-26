import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

const complianceApiMocks = vi.hoisted(() => ({
  getStatus: vi.fn(),
  accept: vi.fn(),
}))

vi.mock('@/api/admin/compliance', () => ({
  default: {
    getStatus: complianceApiMocks.getStatus,
    accept: complianceApiMocks.accept,
  },
  adminComplianceAPI: {
    getStatus: complianceApiMocks.getStatus,
    accept: complianceApiMocks.accept,
  },
}))

import { useAdminComplianceStore } from '@/stores/adminCompliance'

describe('admin compliance status', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    complianceApiMocks.getStatus.mockReset()
    complianceApiMocks.accept.mockReset()
  })

  it('defers first admin reads until acknowledgement, without dropping drafts on a later check', async () => {
    const store = useAdminComplianceStore()
    complianceApiMocks.getStatus.mockResolvedValue({ required: true })
    const checking = store.fetchStatus()
    expect(store.deferInitialReads).toBe(true)
    await checking
    expect(store.deferInitialReads).toBe(true)
    complianceApiMocks.accept.mockRejectedValueOnce(new Error('not accepted'))
    await expect(store.accept('test')).rejects.toThrow('not accepted')
    expect(store.deferInitialReads).toBe(true)
    complianceApiMocks.accept.mockResolvedValue({ required: false })
    await store.accept('test')
    expect(store.deferInitialReads).toBe(false)
    store.requireAcknowledgement()
    expect(store.shouldShow).toBe(true)
    expect(store.deferInitialReads).toBe(false)
    store.reset()
    await store.fetchStatus()
    expect(store.deferInitialReads).toBe(true)
  })

  it('does not leave a permanent loading screen after a failed status check', async () => {
    const store = useAdminComplianceStore()
    complianceApiMocks.getStatus.mockRejectedValueOnce(new Error('offline'))
    await expect(store.fetchStatus()).rejects.toThrow('offline')
    expect(store.deferInitialReads).toBe(false)
  })

  it('coalesces concurrent status checks into one request', async () => {
    let resolveStatus: ((value: {
      required: boolean
      version: string
      document_path_zh: string
      document_path_en: string
      document_url_zh: string
      document_url_en: string
      ack_phrase_zh: string
      ack_phrase_en: string
    }) => void) | undefined
    complianceApiMocks.getStatus.mockImplementation(() => new Promise((resolve) => {
      resolveStatus = resolve
    }))

    const store = useAdminComplianceStore()
    const first = store.fetchStatus()
    const second = store.fetchStatus()

    expect(complianceApiMocks.getStatus).toHaveBeenCalledTimes(1)
    expect(store.loading).toBe(true)

    resolveStatus?.({
      required: false,
      version: '1',
      document_path_zh: 'zh.md',
      document_path_en: 'en.md',
      document_url_zh: 'https://example.com/zh.md',
      document_url_en: 'https://example.com/en.md',
      ack_phrase_zh: '确认',
      ack_phrase_en: 'confirm',
    })

    await expect(first).resolves.toEqual(await second)
    expect(store.loading).toBe(false)
    expect(store.initialized).toBe(true)
    expect(store.deferInitialReads).toBe(false)
  })
})
