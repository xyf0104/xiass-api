import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Channel, ChannelModelPricing, CreateChannelRequest, UpdateChannelRequest } from '@/api/admin/channels'
import ChannelsView from '@/views/admin/ChannelsView.vue'

const { listChannels, createChannel, updateChannel, getGroups, showSuccess, showError } = vi.hoisted(() => ({
  listChannels: vi.fn(),
  createChannel: vi.fn(),
  updateChannel: vi.fn(),
  getGroups: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    channels: { list: listChannels, create: createChannel, update: updateChannel },
    groups: { getAll: getGroups },
    settings: { getWebSearchEmulationConfig: vi.fn().mockResolvedValue({ enabled: false }) }
  }
}))

vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess, showError }) }))

vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

function mountView() {
  return mount(ChannelsView, {
    global: {
      stubs: {
        AppLayout: defineComponent({ template: '<main><slot /></main>' }),
        TablePageLayout: defineComponent({
          template: '<section><slot name="filters" /><slot name="table" /><slot name="pagination" /></section>'
        }),
        BaseDialog: defineComponent({
          props: ['show'],
          template: '<section v-if="show"><slot /><slot name="footer" /></section>'
        }),
        DataTable: defineComponent({
          inheritAttrs: false,
          props: ['data'],
          emits: ['sort'],
          template: '<div v-for="row in data" :key="row.id"><slot name="cell-actions" :row="row" /></div>'
        }),
        Pagination: true,
        ConfirmDialog: true,
        EmptyState: true,
        Select: true,
        Icon: true,
        PlatformIcon: true,
        PricingEntryCard: true
      }
    }
  })
}

type View = ReturnType<typeof mountView>

async function clickButton(wrapper: View, text: string) {
  const button = wrapper.findAll('button').find(button => button.text() === text)
  expect(button).toBeDefined()
  await button!.trigger('click')
  await flushPromises()
}

function platformCheckbox(wrapper: View, platform: string) {
  return wrapper.findAll('label')
    .find(label => label.text() === `admin.groups.platforms.${platform}`)!
    .get('input[type="checkbox"]')
}


function makeChannel(features: Record<string, unknown>): Channel {
  return {
    id: 1, name: 'Bedrock relay', description: '', status: 'active',
    billing_model_source: 'channel_mapped', restrict_models: false,
    features_config: features, group_ids: [11, 22], model_pricing: [], model_mapping: {},
    apply_pricing_to_account_stats: false, account_stats_pricing_rules: [],
    created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z'
  }
}

function exposeCheckbox(wrapper: View) {
  return wrapper.get('[data-testid="channel-expose-response-model"]')
}

function makePricing(overrides: Partial<ChannelModelPricing> = {}): ChannelModelPricing {
  return {
    platform: 'openai', models: ['gpt-5.1'], billing_mode: 'token',
    input_price: 0.000002, output_price: 0.000008, cache_write_price: null,
    cache_read_price: null, image_input_price: null, image_output_price: null,
    per_request_price: null, intervals: [], ...overrides
  }
}

describe('ChannelsView expose response model', () => {
  let stored: Channel[]

  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    stored = []
    listChannels.mockImplementation(async () => ({ items: stored, total: stored.length }))
    getGroups.mockResolvedValue([
      { id: 11, name: 'Anthropic group', platform: 'anthropic', rate_multiplier: 1 },
      { id: 22, name: 'OpenAI group', platform: 'openai', rate_multiplier: 1 }
    ])
    createChannel.mockImplementation(async (request: CreateChannelRequest) => {
      const channel = makeChannel(request.features_config || {})
      channel.group_ids = request.group_ids || []
      stored = [channel]
      return channel
    })
    updateChannel.mockImplementation(async (_id: number, request: UpdateChannelRequest) => {
      stored = [{ ...stored[0], ...request } as Channel]
      return stored[0]
    })
  })

  it.each([true, false])('creates and reopens a channel with expose_response_model %s', async enabled => {
    const wrapper = mountView()
    await flushPromises()
    await clickButton(wrapper, 'admin.channels.createChannel')
    expect((exposeCheckbox(wrapper).element as HTMLInputElement).checked).toBe(false)
    await wrapper.get('input[required]').setValue('Relay')
    await platformCheckbox(wrapper, 'anthropic').setValue(true)
    await clickButton(wrapper, 'admin.groups.platforms.anthropic')
    await wrapper.findAll('label').find(label => label.text().includes('Anthropic group'))!
      .get('input[type="checkbox"]').setValue(true)
    if (enabled) await exposeCheckbox(wrapper).setValue(true)

    await wrapper.get('#channel-form').trigger('submit')
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
    expect(createChannel).toHaveBeenCalledOnce()
    expect(createChannel.mock.calls[0][0].features_config.expose_response_model).toBe(enabled)

    await clickButton(wrapper, 'common.edit')
    expect((exposeCheckbox(wrapper).element as HTMLInputElement).checked).toBe(enabled)
    wrapper.unmount()
  })

  it('turns the toggle off on update while preserving other features', async () => {
    stored = [makeChannel({ expose_response_model: true, future_feature: { enabled: true } })]
    const wrapper = mountView()
    await flushPromises()
    await clickButton(wrapper, 'common.edit')
    expect((exposeCheckbox(wrapper).element as HTMLInputElement).checked).toBe(true)
    await exposeCheckbox(wrapper).setValue(false)

    await wrapper.get('#channel-form').trigger('submit')
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
    expect(updateChannel).toHaveBeenCalledOnce()
    const features = updateChannel.mock.calls[0][1].features_config
    expect(features.expose_response_model).toBe(false)
    expect(features.future_feature).toEqual({ enabled: true })
    wrapper.unmount()
  })

  it.each([
    undefined,
    null,
    {},
    { none: 1, low: 0.75, high: 1.5, xhigh: 2, future_effort: 3.25 }
  ])('round-trips reasoning maps %j in channel and account-stat pricing', async multipliers => {
    const channel = makeChannel({})
    channel.group_ids = [22]
    channel.model_pricing = [makePricing({
      max_reasoning_effort_multiplier: 2.5,
      reasoning_effort_multipliers: multipliers
    })]
    channel.account_stats_pricing_rules = [{
      name: 'Upstream cost', group_ids: [22], account_ids: [],
      pricing: [makePricing({
        max_reasoning_effort_multiplier: 9,
        reasoning_effort_multipliers: multipliers
      })]
    }]
    stored = [channel]
    const wrapper = mountView()
    await flushPromises()
    await clickButton(wrapper, 'common.edit')

    const cards = wrapper.findAllComponents({ name: 'PricingEntryCard' })
    expect(cards).toHaveLength(2)
    expect(cards[0].props('entry').max_reasoning_effort_multiplier).toBe(2.5)
    expect(cards[0].props('entry').reasoning_effort_multipliers).toEqual(multipliers)
    expect(cards[1].props('entry').reasoning_effort_multipliers).toEqual(multipliers)
    expect(cards[1].props('entry').max_reasoning_effort_multiplier).toBeUndefined()

    await wrapper.get('input[required]').setValue('Renamed channel')
    await wrapper.get('#channel-form').trigger('submit')
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
    expect(updateChannel).toHaveBeenCalledOnce()
    const request = updateChannel.mock.calls[0][1] as UpdateChannelRequest
    expect(request.model_pricing![0].max_reasoning_effort_multiplier).toBe(2.5)
    expect(request.model_pricing![0].reasoning_effort_multipliers).toEqual(multipliers)
    expect(request.account_stats_pricing_rules![0].pricing[0].reasoning_effort_multipliers).toEqual(multipliers)
    expect(request.account_stats_pricing_rules![0].pricing[0].max_reasoning_effort_multiplier).toBeUndefined()

    await clickButton(wrapper, 'common.edit')
    const reopened = wrapper.findAllComponents({ name: 'PricingEntryCard' })
    expect(reopened[0].props('entry').max_reasoning_effort_multiplier).toBe(2.5)
    expect(reopened[0].props('entry').reasoning_effort_multipliers).toEqual(multipliers)
    expect(reopened[1].props('entry').reasoning_effort_multipliers).toEqual(multipliers)
    wrapper.unmount()
  })

  it.each(['3.25', '', null])('saves an edited legacy reasoning multiplier %j without dropping maps', async scalar => {
    const channel = makeChannel({})
    channel.group_ids = [22]
    channel.model_pricing = [makePricing({
      max_reasoning_effort_multiplier: 2,
      reasoning_effort_multipliers: { high: 1.5 }
    })]
    channel.account_stats_pricing_rules = [{
      name: 'Upstream cost', group_ids: [22], account_ids: [],
      pricing: [makePricing({ reasoning_effort_multipliers: { high: 1.25 } })]
    }]
    stored = [channel]
    const wrapper = mountView()
    await flushPromises()
    await clickButton(wrapper, 'common.edit')
    const cards = wrapper.findAllComponents({ name: 'PricingEntryCard' })
    cards[0].vm.$emit('update', {
      ...cards[0].props('entry'), input_price: '4', max_reasoning_effort_multiplier: scalar
    })
    cards[1].vm.$emit('update', { ...cards[1].props('entry'), input_price: '6' })

    await wrapper.get('#channel-form').trigger('submit')
    await flushPromises()
    expect(showError).not.toHaveBeenCalled()
    expect(updateChannel).toHaveBeenCalledOnce()
    const request = updateChannel.mock.calls[0][1] as UpdateChannelRequest
    expect(request.model_pricing![0]).toMatchObject({
      input_price: 0.000004,
      max_reasoning_effort_multiplier: scalar ? 3.25 : null,
      reasoning_effort_multipliers: { high: 1.5 }
    })
    expect(request.account_stats_pricing_rules![0].pricing[0]).toMatchObject({
      input_price: 0.000006, reasoning_effort_multipliers: { high: 1.25 }
    })
    wrapper.unmount()
  })

  it.each(['0', '-1', 'NaN', 'Infinity'])('rejects invalid legacy reasoning multiplier %s', async scalar => {
    const channel = makeChannel({})
    channel.group_ids = [22]
    channel.model_pricing = [makePricing()]
    stored = [channel]
    const wrapper = mountView()
    await flushPromises()
    await clickButton(wrapper, 'common.edit')
    const card = wrapper.findComponent({ name: 'PricingEntryCard' })
    card.vm.$emit('update', { ...card.props('entry'), max_reasoning_effort_multiplier: scalar })

    await wrapper.get('#channel-form').trigger('submit')
    await flushPromises()
    expect(updateChannel).not.toHaveBeenCalled()
    expect(showError).toHaveBeenCalledWith(expect.stringContaining('admin.channels.form.multiplierPositive'))
    wrapper.unmount()
  })
})
