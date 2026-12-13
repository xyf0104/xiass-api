import { apiClient } from './client'

export interface PoolScope {
  id: number
  name: string
  group_name: string
}

export interface PoolWindow {
  remaining: number | null
  reset_at: string | null
}

export interface PoolMember {
  id: number
  status: 'active' | 'quota' | 'limited' | 'paused' | 'expired' | 'disabled' | 'error'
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
  }
}
