import type { AxiosRequestConfig, AxiosResponse } from 'axios'
import { apiClient } from '../client'

// Capture the grant at mount time. Pending requests must not follow a pool switch.
interface WorkbenchClient {
  get<T = unknown>(url: string, config?: AxiosRequestConfig): Promise<AxiosResponse<T>>
  post<T = unknown>(url: string, data?: unknown, config?: AxiosRequestConfig): Promise<AxiosResponse<T>>
  delete<T = unknown>(url: string, config?: AxiosRequestConfig): Promise<AxiosResponse<T>>
}

export function workbenchClient(grantId?: number): WorkbenchClient {
  if (grantId === undefined) return apiClient
  if (!Number.isSafeInteger(grantId) || grantId <= 0) throw new Error('号池授权无效')
  const scoped = (config?: AxiosRequestConfig) => ({
    ...config, params: { ...config?.params, pool_grant_id: grantId },
  })
  return {
    get: <T = unknown>(url: string, config?: AxiosRequestConfig) => apiClient.get<T>(url, scoped(config)),
    post: <T = unknown>(url: string, data?: unknown, config?: AxiosRequestConfig) => apiClient.post<T>(url, data, scoped(config)),
    delete: <T = unknown>(url: string, config?: AxiosRequestConfig) => apiClient.delete<T>(url, scoped(config)),
  }
}
