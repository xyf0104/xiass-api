import { workbenchClient } from './workbenchClient'
import type { Account, AdminGroup, Proxy } from '@/types'
import type { AccountPool } from './accountPools'

const base = '/admin/openai/workbench'

export function createWorkbenchAPI(grantId?: number) {
  const apiClient = workbenchClient(grantId)
  return {
  async options() {
    const { data } = await apiClient.get<{
      groups: AdminGroup[]
      group_id: number | null
      proxies: Proxy[]
      pools: Omit<AccountPool, 'account_ids'>[]
    }>(`${base}/options`)
    return data
  },
  async accounts() {
    return (await apiClient.get<{ items: Account[] }>(`${base}/accounts`)).data.items
  },
  async clearError(id: number) {
    await apiClient.post(`${base}/accounts/${id}/clear-error`)
  },
  async delete(id: number) {
    await apiClient.delete(`${base}/accounts/${id}`)
  },
  }
}
export const workbenchAPI = createWorkbenchAPI()
