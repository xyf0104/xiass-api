import { workbenchClient } from './workbenchClient'

export interface AdminComplianceAcknowledgement {
  version: string
  document_zh: string
  document_en: string
  admin_user_id: number
  ip_address?: string
  user_agent?: string
  accepted_at: string
}

export interface AdminComplianceStatus {
  required: boolean
  version: string
  document_path_zh: string
  document_path_en: string
  document_url_zh: string
  document_url_en: string
  ack_phrase_zh: string
  ack_phrase_en: string
  acknowledgement?: AdminComplianceAcknowledgement
}

export interface AcceptAdminComplianceRequest {
  phrase: string
  language: string
}

export const adminComplianceAPI = {
  async getStatus(grantId?: number): Promise<AdminComplianceStatus> {
    const { data } = await workbenchClient(grantId).get<AdminComplianceStatus>('/admin/compliance')
    return data
  },

  async accept(payload: AcceptAdminComplianceRequest, grantId?: number): Promise<AdminComplianceStatus> {
    const { data } = await workbenchClient(grantId).post<AdminComplianceStatus>('/admin/compliance/accept', payload)
    return data
  }
}

export default adminComplianceAPI
