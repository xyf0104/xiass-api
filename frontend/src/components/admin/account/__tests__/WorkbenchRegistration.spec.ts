import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import WorkbenchRegistration from '../WorkbenchRegistration.vue'

const api = vi.hoisted(() => ({
  getRegistration: vi.fn(), getMailboxStatus: vi.fn(), listMailboxes: vi.fn(), getActiveMailbox: vi.fn(),
  selectMailbox: vi.fn(), createMailbox: vi.fn(), pollMailboxCode: vi.fn(), startRegistration: vi.fn(),
  checkRegistrationEmail: vi.fn(), stopRegistration: vi.fn(), createBrowserSession: vi.fn(),
  releaseTeamChildBrowserControl: vi.fn(), heartbeatTeamChildBrowserControl: vi.fn()
}))
const push = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin/teamChild', () => ({ teamChildAPI: api }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))

const email = 'team1000@example.test'
const fresh = 'team1001@example.test'
const session = (address: string) => ({ email: address, session_id: `session-${address}`, expires_at: new Date(Date.now() + 60000).toISOString() })
function snapshot(status = '', address = email) {
  const nodes = ['signup', 'email', 'mail', 'mailbox', 'email_code'].map((key, i) => ({
    key, number: i + 1, label: key, status: status === 'completed' || i < 3 ? 'completed' : i === 3 ? 'waiting' : 'pending'
  }))
  return {
    workflow: status ? { id: 'test-registration', email: address, status, current_node: status === 'waiting' ? 'mailbox' : 'email_code', nodes } : null,
    accounts: status === 'completed' ? [{ email: address, registered_at: new Date().toISOString() }] : []
  }
}

async function show() {
  const wrapper = mount(WorkbenchRegistration, {
    global: { stubs: {
      Icon: true, Select: true,
      TeamChildMailboxShareDialog: { props: ['show', 'email', 'scope'], template: '<div v-if="show" data-testid="share">{{ scope }}:{{ email }}</div>' }
    } }
  })
  await flushPromises()
  return wrapper
}

describe('registration in XIASS workbench', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.resetAllMocks()
    api.getRegistration.mockResolvedValue(snapshot())
    api.getMailboxStatus.mockResolvedValue({ configured: true, browser_configured: true })
    api.getActiveMailbox.mockResolvedValue(session(email))
    api.listMailboxes.mockResolvedValue([email])
    api.createMailbox.mockResolvedValue(session(fresh))
    api.selectMailbox.mockImplementation(async (address: string) => session(address))
    api.pollMailboxCode.mockResolvedValue({ status: 'received', code: '123456' })
  })
  afterEach(() => vi.useRealTimers())

  it('keeps mailbox history separate and adds a row only when the server confirms the last step', async () => {
    const wrapper = await show()
    expect(wrapper.findAll('.steps li')).toHaveLength(5)
    expect(wrapper.text()).not.toMatch(/邀请|手机号|OAuth|移除成员/)
    await wrapper.get('[data-testid="team-create-mailbox"]').trigger('click')
    await flushPromises()
    expect(api.startRegistration).not.toHaveBeenCalled()
    expect(wrapper.findAll('[data-testid="registration-row"]')).toHaveLength(0)
    api.startRegistration.mockResolvedValue(snapshot('running', fresh))
    await wrapper.get('[data-testid="registration-start"]').trigger('click')
    await flushPromises()
    expect(api.startRegistration).toHaveBeenCalledWith(`session-${fresh}`)
    expect(wrapper.get('[data-testid="team-create-mailbox"]').attributes('disabled')).toBeDefined()
    api.getRegistration.mockResolvedValue(snapshot('waiting', fresh))
    api.checkRegistrationEmail.mockResolvedValue(snapshot('running', fresh))
    await vi.advanceTimersByTimeAsync(2100)
    expect(api.checkRegistrationEmail).toHaveBeenCalledWith('test-registration', `session-${fresh}`)
    expect(wrapper.findAll('[data-testid="registration-row"]')).toHaveLength(0)
    api.getRegistration.mockResolvedValue(snapshot('completed', fresh))
    await vi.advanceTimersByTimeAsync(2100)
    const row = wrapper.get('[data-testid="registration-row"]')
    expect(row.text()).toContain(fresh)
    await row.get(`button[aria-label="${fresh} 接码链接"]`).trigger('click')
    expect(wrapper.get('[data-testid="share"]').text()).toBe(`mailbox:${fresh}`)
    await wrapper.get('[data-testid="team-open-history"]').trigger('click')
    expect(push).toHaveBeenCalledWith({ name: 'AdminTeamChildCreation', hash: '#team-history' })
    wrapper.unmount()
  })

  it('restores progress without automatic verification and reopens the matching inbox only on resume', async () => {
    api.getRegistration.mockResolvedValue(snapshot('waiting', fresh))
    api.checkRegistrationEmail.mockResolvedValue(null)
    const wrapper = await show()
    await vi.advanceTimersByTimeAsync(4100)
    expect(api.startRegistration).not.toHaveBeenCalled()
    expect(api.checkRegistrationEmail).not.toHaveBeenCalled()
    expect(api.selectMailbox).not.toHaveBeenCalled()
    await wrapper.get('.registration-flow .btn-primary').trigger('click')
    await flushPromises()
    expect(api.selectMailbox).toHaveBeenCalledWith(fresh)
    expect(api.checkRegistrationEmail).toHaveBeenCalledWith('test-registration', `session-${fresh}`)
    api.stopRegistration.mockResolvedValue(snapshot('cancelled', fresh))
    await wrapper.get('[data-testid="registration-stop"]').trigger('click')
    await flushPromises()
    await vi.advanceTimersByTimeAsync(5000)
    expect(api.checkRegistrationEmail).toHaveBeenCalledOnce()
    expect(wrapper.text()).toContain('注册已停止')
    wrapper.unmount()
  })

  it('discards late mailbox responses and releases the manual browser on exit', async () => {
    let finish!: (response: { code: string }) => void
    api.pollMailboxCode.mockImplementation(() => new Promise(resolve => { finish = resolve }))
    const wrapper = await show()
    await wrapper.get('[aria-label="立即检查邮箱"]').trigger('click')
    await wrapper.get('[data-testid="team-create-mailbox"]').trigger('click')
    await flushPromises()
    finish({ code: '000000' })
    await flushPromises()
    expect(wrapper.text()).not.toContain('000000')
    api.startRegistration.mockResolvedValue(snapshot('manual_required', fresh))
    api.createBrowserSession.mockResolvedValue({ controller_id: 'control', embed_url: 'about:blank' })
    api.releaseTeamChildBrowserControl.mockResolvedValue({ released: true })
    await wrapper.get('[data-testid="registration-start"]').trigger('click')
    await flushPromises()
    await wrapper.get('[aria-live] button').trigger('click')
    await flushPromises()
    expect(wrapper.find('iframe').exists()).toBe(true)
    wrapper.unmount()
    expect(api.releaseTeamChildBrowserControl).toHaveBeenCalledWith('control')
    await vi.advanceTimersByTimeAsync(60000)
    expect(api.getRegistration).toHaveBeenCalledOnce()
    expect(api.heartbeatTeamChildBrowserControl).not.toHaveBeenCalled()
  })
})
