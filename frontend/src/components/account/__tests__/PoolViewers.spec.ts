import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import PoolViewers from '../PoolViewers.vue'

const { viewers, grantView, revokeView, search } = vi.hoisted(() => ({
  viewers: vi.fn(), grantView: vi.fn(), revokeView: vi.fn(), search: vi.fn()
}))
vi.mock('@/api/admin/accountPools', () => ({ accountPoolsAPI: { viewers, grantView, revokeView } }))
vi.mock('@/api/admin/groups', () => ({ getAllIncludingInactive: async () => [{ id: 9, name: 'Fast' }] }))
vi.mock('@/api/admin/users', () => ({ list: search }))

const viewer = { id: 7, email: 'example@example.org', role: 'user', status: 'active' }

async function open() {
  const wrapper = mount(PoolViewers, {
    props: { pool: { id: 3, name: 'Plus', proxy_id: null, account_ids: [], account_count: 0 }, disabled: false },
    global: { stubs: { Icon: true, ConfirmDialog: { props: ['show', 'message'], template: '<button v-if="show" class="confirm" @click="$emit(\'confirm\')">{{ message }}</button>' } } }
  })
  expect(viewers).not.toHaveBeenCalled()
  await wrapper.get('button').trigger('click')
  await flushPromises()
  return wrapper
}

afterEach(() => { vi.useRealTimers(); vi.resetAllMocks() })

describe('PoolViewers', () => {
  it('includes the workbench for existing pool and group grants without a separate switch', async () => {
    const grant = { id: 45, user_id: 7, email: viewer.email, group_id: 9, group_name: 'Private' }
    viewers.mockResolvedValueOnce([grant, { ...grant, id: 46, group_id: null }])
    const w = await open()
    expect(w.find('input[type=checkbox]').exists()).toBe(false)
    expect(w.get('fieldset').text().match(/XIASS 工作台/g)).toHaveLength(2)
    expect(grantView).not.toHaveBeenCalled()
    expect(revokeView).not.toHaveBeenCalled()
    w.unmount()
  })

  it('requires both a user and explicit range and confirms the immutable target', async () => {
    vi.useFakeTimers()
    viewers.mockResolvedValue([])
    search.mockResolvedValue({ items: [viewer, { ...viewer, id: 5, role: 'admin' }] })
    const w = await open()
    await w.get('input[type=search]').setValue('example')
    await vi.advanceTimersByTimeAsync(260)
    expect(w.findAll('input[type=radio]')).toHaveLength(1)
    await w.get('input[type=radio]').setValue()
    expect(w.get('.btn-primary').attributes('disabled')).toBeDefined()
    await w.get('select').setValue('9')
    await w.get('.btn-primary').trigger('click')
    expect(grantView).not.toHaveBeenCalled()
    expect(w.get('.confirm').text()).toContain('Fast')
    expect(w.get('.confirm').text()).toContain(viewer.email)
    expect(w.get('.confirm').text()).toContain('XIASS 工作台')
    expect(w.get('.confirm').text()).toContain('所有分组')
    await w.get('.confirm').trigger('click')
    await flushPromises()
    expect(grantView).toHaveBeenCalledWith(3, 7, 9)
    expect(w.emitted('locked')).toEqual([[true], [false]])
    w.unmount()
  })

  it('identifies delegated workbench access before the administrator confirms the grant', async () => {
    vi.useFakeTimers()
    viewers.mockResolvedValue([])
    search.mockResolvedValue({ items: [{ ...viewer, role: 'workbench_admin' }] })
    const w = await open()
    await w.get('input[type=search]').setValue('example')
    await vi.advanceTimersByTimeAsync(260)
    await w.get('input[type=radio]').setValue()
    await w.get('select').setValue('9')
    expect(w.get('.btn-primary').text()).toContain('授权查看和管理')
    await w.get('.btn-primary').trigger('click')
    expect(grantView).not.toHaveBeenCalled()
    expect(w.get('.confirm').text()).toContain('XIASS 工作台')
    expect(w.get('.confirm').text()).toContain('删除')
    expect(w.get('.confirm').text()).toContain('仅「Fast」')
    await w.get('.confirm').trigger('click')
    await flushPromises()
    expect(grantView).toHaveBeenCalledWith(3, 7, 9)
    w.unmount()
  })

  it('revokes by grant ID, not user ID, and reloads the list', async () => {
    viewers.mockResolvedValueOnce([{ id: 45, user_id: 7, email: viewer.email, group_id: null }]).mockResolvedValue([])
    const w = await open()
    await w.get('.btn-secondary').trigger('click')
    expect(revokeView).not.toHaveBeenCalled()
    await w.get('.confirm').trigger('click')
    await flushPromises()
    expect(revokeView).toHaveBeenCalledWith(3, 45)
    expect(w.text()).not.toContain(viewer.email)
    w.unmount()
  })
})
