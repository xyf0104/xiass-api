import { apiClient } from '../client'
import { list as listAccounts } from './accounts'
import type { Account } from '@/types'

export interface AccountPool {
  id: number
  name: string
  proxy_id: number | null
  account_ids: number[]
  account_count: number
}

export type AccountPoolLookup = Record<string, AccountPool>

export interface PoolViewer {
  role?: string
  id: number
  user_id: number
  email: string
  group_id: number | null
  group_name: string
}

export function buildAccountPoolLookup(pools: AccountPool[]): AccountPoolLookup {
  const lookup: AccountPoolLookup = {}
  for (const pool of pools) {
    for (const accountID of pool.account_ids || []) lookup[String(accountID)] = pool
  }
  return lookup
}

const path = '/admin/account-pools'

export const accountPoolsAPI = {
  async viewers(id: number): Promise<PoolViewer[]> {
    return (await apiClient.get<{ items: PoolViewer[] }>(`${path}/${id}/viewers`)).data.items
  },
  async grantView(id: number, userId: number, groupId: number | null): Promise<void> {
    await apiClient.post(`${path}/${id}/viewers`, {
      user_id: userId, scope: groupId === null ? 'pool' : 'group', group_id: groupId
    })
  },
  async revokeView(id: number, grantId: number): Promise<void> {
    await apiClient.delete(`${path}/${id}/viewers/${grantId}`)
  },
  async list(signal?: AbortSignal): Promise<{ items: AccountPool[] }> {
    const { data } = await apiClient.get<{ items: AccountPool[] | null }>(path, { signal })
    return { items: (data.items ?? []).map(pool => ({ ...pool, account_ids: pool.account_ids ?? [] })) }
  },
  async create(input: { name: string; proxy_id: number | null }): Promise<AccountPool> {
    return (await apiClient.post<AccountPool>(path, input)).data
  },
  async rename(id: number, name: string): Promise<AccountPool> {
    return (await apiClient.put<AccountPool>(`${path}/${id}`, { name })).data
  },
  async delete(id: number): Promise<void> {
    await apiClient.delete(`${path}/${id}`)
  },
  async assign(id: number, accountIds: number[], remove = false): Promise<AccountPool> {
    return (await apiClient.post<AccountPool>(`${path}/${id}/accounts`, {
      account_ids: accountIds,
      remove
    })).data
  },
  async setProxy(id: number, proxyId: number | null): Promise<AccountPool> {
    return (await apiClient.put<AccountPool>(`${path}/${id}/proxy`, { proxy_id: proxyId })).data
  },
  async setMemberProxy(id: number, accountIds: number[], proxyId: number | null): Promise<AccountPool> {
    return (await apiClient.put<AccountPool>(`${path}/${id}/accounts/proxy`, { account_ids: accountIds, proxy_id: proxyId })).data
  }
}

/** Read complete, redacted account rows independently of the parent table's filters. */
export async function getAccountPoolAccounts(signal?: AbortSignal): Promise<Account[]> {
  const accounts = new Map<number, Account>()
  let pages = 1
  for (let page = 1; page <= pages; page++) {
    if (signal?.aborted) throw new DOMException('Aborted', 'AbortError')
    const result = await listAccounts(page, 200, {
      sort_by: 'id', sort_order: 'asc', include_scheduler_score: '0'
    }, { signal })
    pages = result.pages ?? Math.ceil(result.total / (result.page_size || 200))
    const previousSize = accounts.size
    for (const account of result.items) accounts.set(account.id, account)
    if ((result.items.length === 0 && page < pages) || (result.items.length > 0 && accounts.size === previousSize)) {
      throw new Error('账号分页数据不完整，请刷新重试。')
    }
  }
  return [...accounts.values()]
}
