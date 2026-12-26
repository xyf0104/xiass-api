import { defineComponent, ref, nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useGroupUserSearch } from '../useGroupUserSearch'

const list = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin', () => ({ adminAPI: { users: { list } } }))

describe('group user picker lifecycle', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  it('only listens while open and aborts work on dismissal or navigation', async () => {
    vi.useFakeTimers()
    const visible = ref(true)
    const add = vi.spyOn(document, 'addEventListener')
    const remove = vi.spyOn(document, 'removeEventListener')
    const wrapper = mount(defineComponent({
      setup: () => useGroupUserSearch(() => visible.value),
      template: '<div ref="searchContainer"><input v-model="searchQuery" @input="handleSearchUsers" /></div>'
    }))
    expect(add.mock.calls.filter(([name]) => name === 'click')).toHaveLength(0)
    list.mockImplementation(() => new Promise(() => {}))
    await wrapper.get('input').setValue('old')
    await vi.advanceTimersByTimeAsync(305)
    const signal = list.mock.calls[0][3].signal
    const click = add.mock.calls.find(([name]) => name === 'click')?.[1]
    expect(click).toBeTypeOf('function')
    expect(signal.aborted).toBe(false)
    visible.value = false
    await nextTick()
    expect(signal.aborted).toBe(true)
    expect(remove).toHaveBeenCalledWith('click', click)
    expect(wrapper.vm.searchQuery).toBe('')
    visible.value = true
    await nextTick()
    await wrapper.get('input').setValue('new')
    const lastClick = add.mock.calls.filter(([name]) => name === 'click').at(-1)?.[1]
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(350)
    expect(remove).toHaveBeenCalledWith('click', lastClick)
    expect(list).toHaveBeenCalledTimes(1)
  })
})
