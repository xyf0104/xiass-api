import { apiClient } from './client'

export interface PoolScope {
  id: number
  name: string
  group_name: string
}

export interface PoolWindow {
  remaining: number | null
  reset_at: string | null
  reset_passed?: boolean
}

export interface PoolMember {
  id: number
  name?: string
  email?: string
  refreshable: boolean
  refresh_result?: 'updated' | 'recent' | 'failed'
  status: 'active' | 'quota' | 'limited' | 'paused' | 'expired' | 'disabled' | 'error'
  quota_pause_window?: '5h' | '7d'
  schedulable?: boolean
  suspected_rate_limit?: boolean
  concurrency?: number
  current_concurrency?: number
  five_hour: PoolWindow
  seven_day: PoolWindow
  weekly_only?: boolean
  updated_at: string | null
}

const path = '/user/pool-status'
export const poolStatusAPI = {
  async scopes(signal: AbortSignal) {
    return (await apiClient.get<{ items: PoolScope[] }>(path, { signal })).data.items
  },
  async members(grantId: number, signal: AbortSignal) {
    return (await apiClient.get<{ items: PoolMember[] }>(`${path}/${grantId}`, { signal })).data.items
  },
  async setSchedulable(grantId: number, accountId: number, schedulable: boolean, signal: AbortSignal) {
    await apiClient.put(`${path}/${grantId}/accounts/${accountId}/schedulable`, { schedulable }, { signal })
  },
  async refresh(grantId: number, signal: AbortSignal) {
    return (await apiClient.post<{ items: PoolMember[] }>(`${path}/${grantId}/refresh`, null, { signal, timeout: 55000 })).data.items
  }
}
