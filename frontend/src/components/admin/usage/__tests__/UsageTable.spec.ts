const ipGeoMocks = vi.hoisted(() => ({
  getEntry: vi.fn(() => ({ status: 'idle' as const })),
  fetchOne: vi.fn(),
  fetchBatch: vi.fn(),
}))

vi.mock('@/utils/ipGeoLookup', () => ipGeoMocks)

import { describe, expect, it, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'

import UsageTable from '../UsageTable.vue'

const messages: Record<string, string> = {
  'admin.usage.userDeletedBadge': 'Deleted',
  'admin.usage.egressLabel': 'Egress',
  'admin.usage.egressDirect': 'Direct',
  'admin.usage.egressProxy': 'Proxy',
  'admin.usage.egressNotRecorded': 'Not recorded',
  'admin.usage.egressIpUnprobed': 'IP not probed',
  'admin.usage.egressPublicIp': 'Public IP',
  'admin.usage.egressProxyName': 'Proxy name',
  'admin.usage.egressProxyAddress': 'Proxy address',
  'admin.usage.egressIpObservedAt': 'Last IP probe',
  'usage.costDetails': 'Cost Breakdown',
  'admin.usage.inputCost': 'Input Cost',
  'admin.usage.outputCost': 'Output Cost',
  'admin.usage.cacheCreationCost': 'Cache Creation Cost',
  'admin.usage.cacheReadCost': 'Cache Read Cost',
  'usage.inputTokenPrice': 'Input price',
  'usage.outputTokenPrice': 'Output price',
  'usage.perMillionTokens': '/ 1M tokens',
  'usage.serviceTier': 'Service tier',
  'usage.serviceTierPriority': 'Fast',
  'usage.serviceTierUltrafast': 'Ultrafast',
  'usage.serviceTierFlex': 'Flex',
  'usage.serviceTierStandard': 'Standard',
  'usage.rate': 'Rate',
  'usage.accountMultiplier': 'Account rate',
  'usage.original': 'Original',
  'usage.userBilled': 'User billed',
  'usage.accountBilled': 'Account billed',
  'usage.imageUnit': ' images',
  'usage.imageCount': 'Image count',
  'usage.imageBillingSize': 'Billing size',
  'usage.imageInputSize': 'Input size',
  'usage.imageOutputSize': 'Output size',
  'usage.imageSizeSource': 'Size source',
  'usage.imageSizeBreakdown': 'Size breakdown',
  'usage.imageSizeSourceOutput': 'Upstream output',
  'usage.imageSizeSourceInput': 'Request input',
  'usage.imageSizeSourceDefault': 'Default billing tier',
  'usage.imageSizeSourceLegacy': 'Legacy record',
  'usage.imageSizeSourceMissing': 'Not recorded',
  'usage.imageSizeNotRecorded': 'not recorded',
  'usage.imageSizeLegacyUnstandardized': 'legacy unstandardized',
  'usage.imageSizeUnknown': 'unknown',
  'usage.imageUnitPrice': 'Per-image price',
  'usage.imageTotalPrice': 'Image total price',
  'usage.videoCount': 'Video count',
  'usage.videoUnit': ' video',
  'usage.videoResolution': 'Video resolution',
  'usage.videoDuration': 'Video duration',
  'usage.videoUnitPrice': 'Price per second',
  'usage.videoTotalPrice': 'Video total price',
  'usage.unknown': 'Unknown',
  'admin.usage.billingModeToken': 'Token',
  'admin.usage.billingModePerRequest': 'Per request',
  'admin.usage.billingModeImage': 'Image',
  'admin.usage.billingModeVideo': 'Video',
  'usage.requestedModel': 'Requested',
  'usage.sentUpstreamModel': 'Sent upstream',
  'usage.upstreamResponseModel': 'Upstream response',
  'usage.modelVariant': 'Possible version variant',
  'usage.modelMismatch': 'Different model',
  'usage.outputSpeed': 'Output speed',
  'usage.outputSpeedNonStream': 'non-stream',
  'usage.latencyFirstToken': 'First',
  'usage.latencyDuration': 'Total',
}

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => messages[key] ?? key,
    }),
  }
})

const DataTableStub = {
  props: ['data'],
  template: `
    <div>
      <div v-for="row in data" :key="row.request_id">
        <slot name="cell-model" :row="row" :value="row.model" />
        <slot name="cell-billing_mode" :row="row" />
        <div data-testid="tokens-cell"><slot name="cell-tokens" :row="row" /></div>
        <slot name="cell-cost" :row="row" />
        <div data-testid="latency-cell"><slot name="cell-latency" :row="row" /></div>
      </div>
    </div>
  `,
}

const baseImageRow = {
  request_id: 'req-admin-image',
  model: 'gpt-image-2',
  actual_cost: 0.4,
  total_cost: 0.4,
  account_rate_multiplier: 1,
  rate_multiplier: 1,
  service_tier: null,
  input_cost: 0,
  output_cost: 0,
  cache_creation_cost: 0,
  cache_read_cost: 0,
  input_tokens: 0,
  output_tokens: 0,
  cache_creation_tokens: 0,
  cache_read_tokens: 0,
  cache_creation_5m_tokens: 0,
  cache_creation_1h_tokens: 0,
  cache_ttl_overridden: false,
  billing_mode: 'image',
  image_count: 2,
  image_size: '2K',
  image_input_size: null,
  image_output_size: null,
  image_size_source: null,
  image_size_breakdown: null,
}

describe('admin UsageTable account pool badges', () => {
  const AccountCellDataTableStub = {
    props: ['data'],
    template: `
      <div>
        <div v-for="row in data" :key="row.request_id">
          <slot name="cell-account" :row="row" :value="row.account?.name" />
        </div>
      </div>
    `,
  }

  it('keeps the account pool badge on one line for historical requests', () => {
    const wrapper = mount(UsageTable, {
      props: {
        data: [{
          ...baseImageRow,
          request_id: 'pooled',
          account_id: 12,
          egress: { route: 'direct' },
          account: { id: 12, name: 'Pool account' } as any
        }],
        columns: [],
        accountPoolLookup: {
          '12': { id: 7, name: '沐念云', proxy_id: null, account_ids: [12], account_count: 1 }
        }
      },
      global: {
        stubs: {
          DataTable: AccountCellDataTableStub,
          Icon: { template: '<i />' }
        }
      }
    })

    const row = wrapper.get('[data-testid="account-affiliation-badges"]')
    expect(row.classes()).toContain('flex-nowrap')
    expect(row.get('[title="号池：沐念云"]').text()).toBe('沐念云')
    expect(row.get('[title="号池：沐念云"]').classes()).not.toContain('mt-1')
    expect(row.get('[title="号池：沐念云"]').element.nextElementSibling).toBe(row.get('[data-testid="account-egress"]').element)
  })
})

describe('admin UsageTable per-request egress snapshot', () => {
  const AccountCellDataTableStub = {
    props: ['data'],
    template: `
      <div>
        <div v-for="row in data" :key="row.request_id">
          <slot name="cell-account" :row="row" :value="row.account?.name" />
        </div>
      </div>
    `,
  }

  const mountAccountRows = (data: Record<string, unknown>[], showAccountBilling = true) => mount(UsageTable, {
    props: {
      data: data as any,
      columns: [{ key: 'account', label: 'Account' }],
      showAccountBilling,
    },
    global: {
      stubs: {
        DataTable: AccountCellDataTableStub,
        Icon: { template: '<i />' },
      },
    },
  })

  it.each([
    {
      name: 'proxy IPv4',
      requestId: 'proxy-ipv4',
      egress: {
        route: 'proxy',
        proxy_id: 7,
        proxy_name: 'Tokyo exit',
        proxy_address: '10.0.0.8:1080',
        ip_address: '203.0.113.8',
        ip_observed_at: '2026-10-24T08:30:00Z',
        execution_node_id: 'retired-worker-east',
      },
      display: 'Tokyo exit',
      title: ['Public IP: 203.0.113.8', 'Proxy address: 10.0.0.8:1080', 'Last IP probe:'],
    },
    {
      name: 'proxy IPv6',
      requestId: 'proxy-ipv6',
      egress: {
        route: 'proxy',
        proxy_name: 'IPv6 exit',
        ip_address: '2001:db8:abcd::19',
      },
      display: 'IPv6 exit',
      title: ['Public IP: 2001:db8:abcd::19'],
    },
    {
      name: 'direct IPv4',
      requestId: 'direct-ipv4',
      egress: {
        route: 'direct',
        ip_address: '198.51.100.44',
      },
      display: 'Direct',
      title: ['Egress: Direct', 'Public IP: 198.51.100.44'],
    },
    {
      name: 'direct IPv6',
      requestId: 'direct-ipv6',
      egress: {
        route: 'direct',
        ip_address: '2001:db8::42',
      },
      display: 'Direct',
      title: ['Public IP: 2001:db8::42'],
    },
  ])('renders the persisted $name snapshot', ({ requestId, egress, display, title }) => {
    const wrapper = mountAccountRows([{
      ...baseImageRow,
      request_id: requestId,
      account: { id: 12, name: 'Account 12' },
      egress,
    }])

    const line = wrapper.get(`[data-testid="account-egress"][data-request-id="${requestId}"]`)
    expect(line.text()).toBe(display)
    for (const value of title) expect(line.attributes('title')).toContain(value)
    expect(line.text()).not.toMatch(/api\d*/)
    expect(line.html()).not.toContain('retired-worker-east')
    expect(line.attributes('title')).not.toContain('Execution node')
    expect(line.classes()).toContain('min-w-0')
    expect(line.classes()).toContain('truncate')
  })

  it('shortens only the persisted subscription name and ignores later account proxy changes', async () => {
    const egress = Object.freeze({
      route: 'proxy',
      proxy_id: 7,
      proxy_name: '[Subscription] Historical source / Tokyo / Backup',
      proxy_address: '10.0.0.8:1080',
      ip_address: '203.0.113.8',
      ip_observed_at: '2026-10-24T08:30:00Z',
    })
    const row = {
      ...baseImageRow,
      request_id: 'subscription-snapshot',
      account: { id: 12, name: 'Account 12', proxy: { id: 7, name: 'Renamed current proxy' } },
      egress,
    }
    const wrapper = mountAccountRows([row])
    const line = wrapper.get('[data-testid="account-egress"]')
    expect(line.text()).toContain('Tokyo / Backup')
    expect(line.text()).toBe('Tokyo / Backup')
    expect(line.attributes('title')).toContain('Proxy name: Tokyo / Backup')
    expect(line.attributes('title')).toContain('Proxy address: 10.0.0.8:1080')
    expect(line.attributes('title')).toContain('Last IP probe:')
    expect(line.attributes('title')).not.toContain('[Subscription]')
    expect(line.attributes('title')).not.toContain('Renamed current proxy')
    const originalPresentation = line.html()

    await wrapper.setProps({ data: [{
      ...row,
      account: { id: 12, name: 'Account 12', proxy: { id: 9, name: 'New account exit' } },
    }] as any })

    expect(line.html()).toBe(originalPresentation)
    expect(egress.proxy_name).toBe('[Subscription] Historical source / Tokyo / Backup')
    wrapper.unmount()
  })

  it('shows the selected proxy identity without presenting its listener as a public IP', () => {
    const wrapper = mountAccountRows([{
      ...baseImageRow,
      request_id: 'proxy-unprobed',
      account: { id: 12, name: 'Account 12' },
      egress: {
        route: 'proxy',
        proxy_name: '<b>Private listener</b>',
        proxy_address: '[fd00::12]:1080',
      },
    }])

    const line = wrapper.get('[data-request-id="proxy-unprobed"]')
    expect(line.text()).toContain('<b>Private listener</b>')
    expect(line.text()).not.toContain('IP not probed')
    expect(line.attributes('title')).toContain('Public IP: IP not probed')
    expect(line.attributes('title')).toContain('Proxy address: [fd00::12]:1080')
    expect(line.find('b').exists()).toBe(false)
  })

  it('shows an unobtrusive historical marker instead of inferring current account egress', () => {
    const wrapper = mountAccountRows([{
      ...baseImageRow,
      request_id: 'historical',
      account: {
        id: 12,
        name: 'Current proxy account',
        proxy: { id: 7, name: '[Subscription] Source A / Current exit' },
      },
    }])

    const line = wrapper.get('[data-request-id="historical"]')
    expect(line.text()).toContain('Not recorded')
    expect(line.text()).not.toContain('api9')
    expect(line.text()).not.toContain('Current exit')
    expect(line.classes()).toContain('text-gray-400')
  })

  it('does not expose admin egress snapshots in regular-user table mode', () => {
    const wrapper = mountAccountRows([{
      ...baseImageRow,
      request_id: 'user-mode',
      account: { id: 12, name: 'Account 12' },
      egress: { route: 'direct', ip_address: '198.51.100.9' },
    }], false)

    expect(wrapper.find('[data-testid="account-egress"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('198.51.100.9')
  })

  it('renders the same compact egress line inside the mobile account field', () => {
    const matchMedia = vi.spyOn(window, 'matchMedia').mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }))

    try {
      const wrapper = mount(UsageTable, {
        props: {
          data: [{
            ...baseImageRow,
            request_id: 'mobile-proxy-ipv6',
            account: { id: 12, name: 'Mobile account' },
            egress: {
              route: 'proxy',
              proxy_name: 'Mobile IPv6 exit',
              ip_address: '2001:db8:1234:5678::99',
            },
          }] as any,
          columns: [{ key: 'account', label: 'Account' }],
        },
        global: {
          stubs: {
            Icon: { template: '<i />' },
          },
        },
      })

      const field = wrapper.get('[data-field="account"]')
      const line = field.get('[data-testid="account-egress"]')
      expect(line.attributes('title')).toContain('2001:db8:1234:5678::99')
      expect(line.text()).toBe('Mobile IPv6 exit')
      expect(line.classes()).toContain('max-w-full')
      expect(line.classes()).toContain('truncate')
    } finally {
      matchMedia.mockRestore()
    }
  })
})

describe('admin UsageTable tooltip', () => {
  beforeEach(() => {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      x: 0,
      y: 0,
      top: 20,
      left: 20,
      right: 120,
      bottom: 40,
      width: 100,
      height: 20,
      toJSON: () => ({}),
    } as DOMRect)
  })

  it('marks only usage rows that actually applied long-context billing', () => {
    const wrapper = mount(UsageTable, {
      props: {
        data: [
          {
            ...baseImageRow,
            request_id: 'req-long-context-enabled',
            long_context_billing_applied: true,
          },
          {
            ...baseImageRow,
            request_id: 'req-long-context-disabled',
            long_context_billing_applied: false,
          },
        ],
        loading: false,
        columns: [],
      },
      global: {
        stubs: {
          DataTable: DataTableStub,
          EmptyState: true,
          Icon: true,
          Teleport: true,
        },
      },
    })

    expect(wrapper.findAll('[data-testid="long-context-billing-marker"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="long-context-billing-marker"]').text()).toBe('x2')
  })

  it('places output speed below total duration in the latency cell', () => {
    const wrapper = mount(UsageTable, {
      props: {
        data: [{
          request_id: 'req-output-speed-placement',
          model: 'gpt-6-astra',
          input_tokens: 761,
          output_tokens: 942,
          duration_ms: 52060,
          first_token_ms: 14000,
          stream: true,
        }],
        columns: [],
      },
      global: {
        stubs: {
          DataTable: DataTableStub,
          EmptyState: true,
          Icon: true,
          Teleport: true,
        },
      },
    })

    const speedLabel = wrapper.get('[data-testid="output-token-speed-label"]')
    expect(wrapper.get('[data-testid="tokens-cell"]').find('[data-testid="output-token-speed"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="latency-cell"]').find('[data-testid="output-token-speed"]').exists()).toBe(true)
    const latency = speedLabel.element.parentElement
    expect(latency).not.toBeNull()
    expect(latency?.querySelector('[data-testid="output-token-speed"]')?.textContent?.trim()).toBe('24.75 t/s')
    expect(latency?.textContent?.indexOf('Total')).toBeLessThan(latency?.textContent?.indexOf('Output speed'))
  })

  it('keeps the cost tooltip inside a narrow mobile viewport', async () => {
    const originalWidth = window.innerWidth
    const rectSpy = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      // 浮层宽 260，触发图标贴在 375px 视口右侧
      if (this.classList.contains('fixed')) return { left: 0, top: 0, right: 260, bottom: 200, width: 260, height: 200 } as DOMRect
      return { left: 340, top: 100, right: 356, bottom: 116, width: 16, height: 16 } as DOMRect
    })
    Object.defineProperty(window, 'innerWidth', { configurable: true, value: 375 })
    const wrapper = mount(UsageTable, {
      props: { data: [{ ...baseImageRow, billing_mode: 'token', image_count: 0, input_cost: 0.01, input_tokens: 100 }], loading: false, columns: [] },
      global: { stubs: { DataTable: DataTableStub, EmptyState: true, Icon: true, Teleport: true } },
    })
    try {
      const triggers = wrapper.findAll('.group.relative')
      await triggers[triggers.length - 1].trigger('mouseenter')
      await nextTick()
      await nextTick()
      const style = wrapper.get('.fixed').attributes('style') ?? ''
      const left = Number(style.match(/left:\s*([\d.]+)px/)?.[1])
      const top = Number(style.match(/top:\s*([\d.]+)px/)?.[1])
      expect(left).toBe(340 - 8 - 260)
      expect(left + 260).toBeLessThanOrEqual(375)
      // 与图标垂直居中（108 - 100），再夹到视口上边距 8
      expect(top).toBe(8)
    } finally {
      wrapper.unmount()
      rectSpy.mockRestore()
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: originalWidth })
    }
  })

  it('shows service tier and billing breakdown in cost tooltip', async () => {
    const row = {
      request_id: 'req-admin-1',
      actual_cost: 0.092883,
      total_cost: 0.092883,
      account_rate_multiplier: 1,
      rate_multiplier: 1,
      service_tier: 'ultrafast',
      input_cost: 0.020285,
      output_cost: 0.00303,
      cache_creation_cost: 0,
      cache_read_cost: 0.069568,
      input_tokens: 4057,
      output_tokens: 101,
    }

    const wrapper = mount(UsageTable, {
      props: {
        data: [row],
        loading: false,
        columns: [],
      },
      global: {
        stubs: {
          DataTable: DataTableStub,
          EmptyState: true,
          Icon: true,
          Teleport: true,
        },
      },
    })

    const tooltipTriggers = wrapper.findAll('.group.relative')
    await tooltipTriggers[tooltipTriggers.length - 1].trigger('mouseenter')
    await nextTick()

    const text = wrapper.text()
    expect(text).toContain('Service tier')
    expect(text).toContain('Ultrafast')
    expect(text).toContain('Rate')
    expect(text).toContain('1.00x')
    expect(text).toContain('Account rate')
    expect(text).toContain('User billed')
    expect(text).toContain('Account billed')
    expect(text).toContain('¥0.092883')
    expect(text).toContain('$5.0000 / 1M tokens')
    expect(text).toContain('$30.0000 / 1M tokens')
    expect(text).toContain('$0.069568')
    expect(text).toContain('A $0.092883')
  })

  it('shows Grok video metadata without misclassifying the legacy image counter', async () => {
    const row = {
      ...baseImageRow,
      request_id: 'req-admin-video',
      model: 'grok-imagine-video-1.5',
      billing_mode: 'video',
      image_count: 1,
      video_count: 1,
      video_resolution: '720p',
      video_duration_seconds: 8,
      actual_cost: 1.12,
      total_cost: 1.12,
    }

    const wrapper = mount(UsageTable, {
      props: { data: [row], loading: false, columns: [] },
      global: {
        stubs: { DataTable: DataTableStub, EmptyState: true, Icon: true, Teleport: true },
      },
    })

    expect(wrapper.text()).toContain('Video')
    expect(wrapper.text()).toContain('1 video')
    expect(wrapper.text()).toContain('720p · 8s')
    expect(wrapper.find('[data-testid="output-token-speed"]').exists()).toBe(false)

    const tooltipTriggers = wrapper.findAll('.group.relative')
    await tooltipTriggers[tooltipTriggers.length - 1].trigger('mouseenter')
    await nextTick()

    const text = wrapper.text()
    expect(text).toContain('Video resolution')
    expect(text).toContain('Video duration')
    expect(text).toContain('Price per second')
    expect(text).toContain('$0.140000')
  })

  it('shows requested and upstream models separately for admin rows', () => {
    const row = {
      request_id: 'req-admin-model-1',
      model: 'claude-sonnet-4',
      upstream_model: 'claude-sonnet-4-20250514',
      actual_cost: 0,
      total_cost: 0,
      account_rate_multiplier: 1,
      rate_multiplier: 1,
      input_cost: 0,
      output_cost: 0,
      cache_creation_cost: 0,
      cache_read_cost: 0,
      input_tokens: 0,
      output_tokens: 0,
    }

    const wrapper = mount(UsageTable, {
      props: {
        data: [row],
        loading: false,
        columns: [],
      },
      global: {
        stubs: {
          DataTable: DataTableStub,
          EmptyState: true,
          Icon: true,
          Teleport: true,
        },
      },
    })

    const text = wrapper.text()
    expect(text).toContain('claude-sonnet-4')
    expect(text).toContain('claude-sonnet-4-20250514')
  })

	it.each([
		{
			name: 'possible version variant',
			responseModel: 'gpt-5.5-2026-08-01',
			expectedBadge: 'Possible version variant',
		},
		{
			name: 'different upstream model',
			responseModel: 'gpt-5.4',
			expectedBadge: 'Different model',
		},
	])('shows a compact upstream response audit marker for $name', ({ responseModel, expectedBadge }) => {
		const wrapper = mount(UsageTable, {
			props: {
				data: [{
					request_id: `req-${responseModel}`,
					model: 'gpt-5.6-sol',
					upstream_model: 'gpt-5.5',
					model_mapping_chain: 'gpt-5.6-sol→gpt-5.5',
					upstream_response_model: responseModel,
					upstream_model_mismatch: true,
				}],
				loading: false,
				columns: [],
			},
			global: {
				stubs: {
					DataTable: DataTableStub,
					EmptyState: true,
					Icon: true,
					Teleport: true,
				},
			},
		})

		const text = wrapper.text()
		expect(text).toContain('gpt-5.6-sol')
		expect(text).toContain('gpt-5.5')
		expect(text).toContain(responseModel)
		expect(text).toContain(expectedBadge)
	})

  it.each([
    {
      name: 'defaulted row',
      row: {
        ...baseImageRow,
        request_id: 'req-admin-default-image',
        image_size: '2K',
        image_input_size: 'auto',
        image_output_size: null,
        image_size_source: 'default',
      },
      expected: ['2K', 'Default billing tier', 'auto', 'unknown'],
    },
    {
      name: 'output-sourced row',
      row: {
        ...baseImageRow,
        request_id: 'req-admin-output-image',
        image_size: '4K',
        image_input_size: '1024x1024',
        image_output_size: '3840x2160',
        image_size_source: 'output',
        image_size_breakdown: { '4K': 1 },
      },
      expected: ['4K', 'Upstream output', '1024x1024', '3840x2160', '4K x 1'],
    },
    {
      name: 'input-sourced row',
      row: {
        ...baseImageRow,
        request_id: 'req-admin-input-image',
        image_size: '1K',
        image_input_size: '1024x1024',
        image_output_size: null,
        image_size_source: 'input',
      },
      expected: ['1K', 'Request input', '1024x1024', 'unknown'],
    },
    {
      name: 'legacy unstandardized row',
      row: {
        ...baseImageRow,
        request_id: 'req-admin-legacy-unstandardized-image',
        image_size: '512x512',
        image_input_size: null,
        image_output_size: null,
        image_size_source: null,
      },
      expected: ['legacy unstandardized: 512x512', 'Legacy record', 'unknown'],
    },
  ])('shows image usage metadata for $name', async ({ row, expected }) => {
    const wrapper = mount(UsageTable, {
      props: {
        data: [row],
        loading: false,
        columns: [],
      },
      global: {
        stubs: {
          DataTable: DataTableStub,
          EmptyState: true,
          Icon: true,
          Teleport: true,
        },
      },
    })

    await wrapper.find('.group.relative').trigger('mouseenter')
    await nextTick()

    const text = wrapper.text()
    expect(text).toContain('Image count')
    expect(text).toContain('Billing size')
    expect(text).toContain('Size source')
    expect(text).toContain('Input size')
    expect(text).toContain('Output size')
    expect(text).toContain('Per-image price')
    expect(wrapper.find('[data-testid="output-token-speed"]').exists()).toBe(false)
    expect(text).toContain('Image total price')
    for (const value of expected) {
      expect(text).toContain(value)
    }
  })

  it('displays historical image rows with missing billing_mode as image usage without a 2K fallback', async () => {
    const wrapper = mount(UsageTable, {
      props: {
        data: [
          {
            ...baseImageRow,
            request_id: 'req-admin-legacy-missing-image',
            billing_mode: null,
            image_size: null,
            image_input_size: null,
            image_output_size: null,
            image_size_source: null,
            image_size_breakdown: null,
          },
        ],
        loading: false,
        columns: [],
      },
      global: {
        stubs: {
          DataTable: DataTableStub,
          EmptyState: true,
          Icon: true,
          Teleport: true,
        },
      },
    })

    await wrapper.find('.group.relative').trigger('mouseenter')
    await nextTick()

    const text = wrapper.text()
    expect(text).toContain('Image')
    expect(text).toContain('Image count')
    expect(text).toContain('Per-image price')
    expect(text).toContain('not recorded')
    expect(text).not.toContain('(2K)')
  })
})

describe('admin UsageTable IP geolocation batch toolbar', () => {
  const DataTableStubWithIp = {
    props: ['data'],
    template: `
      <div>
        <div v-for="row in data" :key="row.request_id">
          <slot name="cell-ip_address" :row="row" />
        </div>
      </div>
    `,
  }

  beforeEach(() => {
    ipGeoMocks.getEntry.mockReset()
    ipGeoMocks.fetchOne.mockReset()
    ipGeoMocks.fetchBatch.mockReset()
    ipGeoMocks.getEntry.mockReturnValue({ status: 'idle' })
  })

  it('does not render the batch toolbar when the ip_address column is not visible', () => {
    const wrapper = mount(UsageTable, {
      props: {
        data: [{ request_id: 'r1', ip_address: '8.8.8.8' }],
        loading: false,
        columns: [],
      },
      global: { stubs: { DataTable: DataTableStubWithIp, EmptyState: true, Teleport: true } },
    })
    expect(wrapper.text()).not.toContain('usage.ipGeo.batchFetch')
  })

  it('renders the batch toolbar with a pending count when the ip_address column is visible', () => {
    const wrapper = mount(UsageTable, {
      props: {
        data: [
          { request_id: 'r1', ip_address: '8.8.8.8' },
          { request_id: 'r2', ip_address: '8.8.8.8' },
          { request_id: 'r3', ip_address: '1.1.1.1' },
        ],
        loading: false,
        columns: [{ key: 'ip_address', label: 'IP' }],
      },
      global: { stubs: { DataTable: DataTableStubWithIp, EmptyState: true, Teleport: true } },
    })
    expect(wrapper.text()).toContain('usage.ipGeo.pending')
    const button = wrapper.find('button')
    expect(button.exists()).toBe(true)
    expect((button.element as HTMLButtonElement).disabled).toBe(false)
  })

  it('fetches deduplicated IPs from the current page when the batch button is clicked', async () => {
    ipGeoMocks.fetchBatch.mockResolvedValue(true)
    const wrapper = mount(UsageTable, {
      props: {
        data: [
          { request_id: 'r1', ip_address: '8.8.8.8' },
          { request_id: 'r2', ip_address: '8.8.8.8' },
          { request_id: 'r3', ip_address: '1.1.1.1' },
        ],
        loading: false,
        columns: [{ key: 'ip_address', label: 'IP' }],
      },
      global: { stubs: { DataTable: DataTableStubWithIp, EmptyState: true, Teleport: true } },
    })
    await wrapper.find('button').trigger('click')
    expect(ipGeoMocks.fetchBatch).toHaveBeenCalledWith(['8.8.8.8', '1.1.1.1'])
    expect(wrapper.emitted('ipGeoBatchFailed')).toBeUndefined()
  })

  it('emits ipGeoBatchFailed when the batch request reports a network-level failure', async () => {
    ipGeoMocks.fetchBatch.mockResolvedValue(false)
    const wrapper = mount(UsageTable, {
      props: {
        data: [{ request_id: 'r1', ip_address: '8.8.8.8' }],
        loading: false,
        columns: [{ key: 'ip_address', label: 'IP' }],
      },
      global: { stubs: { DataTable: DataTableStubWithIp, EmptyState: true, Teleport: true } },
    })
    await wrapper.find('button').trigger('click')
    expect(wrapper.emitted('ipGeoBatchFailed')).toHaveLength(1)
  })

  it('renders IpGeoCell content for ip_address cells', () => {
    ipGeoMocks.getEntry.mockReturnValue({ status: 'success', label: 'CN · Guangdong · Shenzhen', detail: {} })
    const wrapper = mount(UsageTable, {
      props: {
        data: [{ request_id: 'r1', ip_address: '121.35.47.43' }],
        loading: false,
        columns: [{ key: 'ip_address', label: 'IP' }],
      },
      global: { stubs: { DataTable: DataTableStubWithIp, EmptyState: true, Teleport: true } },
    })
    expect(wrapper.text()).toContain('121.35.47.43')
    expect(wrapper.text()).toContain('CN · Guangdong · Shenzhen')
  })
})

// A DataTable stub that also renders cell-user, so the deleted badge can be asserted.
const DataTableStubWithUser = {
  props: ['data'],
  template: `
    <div>
      <div v-for="row in data" :key="row.request_id">
        <slot name="cell-user" :row="row" />
        <slot name="cell-model" :row="row" :value="row.model" />
        <slot name="cell-billing_mode" :row="row" />
        <slot name="cell-tokens" :row="row" />
        <slot name="cell-cost" :row="row" />
      </div>
    </div>
  `,
}

describe('admin UsageTable deleted-user badge', () => {
  it('renders deleted badge for a soft-deleted user row', () => {
    const row = {
      request_id: 'req-deleted-user-1',
      model: 'claude-3',
      user_id: 2,
      user: { id: 2, email: 'd@test.com', deleted_at: '2026-05-28T00:00:00Z' },
      actual_cost: 0,
      total_cost: 0,
      input_cost: 0,
      output_cost: 0,
      rate_multiplier: 1,
      input_tokens: 1,
      output_tokens: 1,
    }

    const wrapper = mount(UsageTable, {
      props: {
        data: [row],
        loading: false,
        columns: [{ key: 'user', label: 'User' }],
      },
      global: {
        stubs: {
          DataTable: DataTableStubWithUser,
          EmptyState: true,
          Icon: true,
          Teleport: true,
        },
      },
    })

    expect(wrapper.text()).toContain('Deleted')
    expect(wrapper.text()).toContain('d@test.com')
  })

  it('does NOT render deleted badge for an active user row', () => {
    const row = {
      request_id: 'req-active-user-1',
      model: 'claude-3',
      user_id: 3,
      user: { id: 3, email: 'active@test.com', deleted_at: null },
      actual_cost: 0,
      total_cost: 0,
      input_cost: 0,
      output_cost: 0,
      rate_multiplier: 1,
      input_tokens: 1,
      output_tokens: 1,
    }

    const wrapper = mount(UsageTable, {
      props: {
        data: [row],
        loading: false,
        columns: [{ key: 'user', label: 'User' }],
      },
      global: {
        stubs: {
          DataTable: DataTableStubWithUser,
          EmptyState: true,
          Icon: true,
          Teleport: true,
        },
      },
    })

    expect(wrapper.text()).not.toContain('Deleted')
    expect(wrapper.text()).toContain('active@test.com')
  })
})

describe('admin UsageTable cache hit rate', () => {
  it('shows reported TTL buckets without counting them twice in cache hit rate', async () => {
    const wrapper = mount(UsageTable, {
      props: {
        data: [{ ...baseImageRow, billing_mode: 'token', image_count: 0,
          input_tokens: 170, output_tokens: 13, cache_creation_tokens: 170,
          cache_creation_30m_tokens: 70, cache_creation_12h_tokens: 100, cache_read_tokens: 1700 }],
        loading: false, columns: []
      },
      global: { stubs: { DataTable: DataTableStub, EmptyState: true, Icon: true, Teleport: true } }
    })
    expect(wrapper.get('[data-testid="cache-summary"]').text()).toContain('12h')
    expect(wrapper.get('[data-testid="cache-hit-rate"]').text()).toBe('83.3%')
    await wrapper.find('.group.relative').trigger('mouseenter')
    await nextTick()
    expect(wrapper.text()).toContain('30m')
    expect(wrapper.text()).toContain('70')
    expect(wrapper.text()).toContain('100')
    wrapper.unmount()
  })

  it.each([
    { input: 170, creation: 0, read: 1700, expected: '90.9%' },
    { input: 170, creation: 170, read: 1700, expected: '83.3%' },
    { input: 170, creation: 0, read: 0, expected: '0.0%' },
    { input: 0, creation: 0, read: 0, expected: '-' },
  ])('shows $expected beside cache reads for $input input / $creation creation / $read read, excluding output', ({ input, creation, read, expected }) => {
    const wrapper = mount(UsageTable, {
      props: {
        data: [{
          request_id: 'req-cache-hit-rate', model: 'gpt-5.4', actual_cost: 0, total_cost: 0,
          input_tokens: input, cache_creation_tokens: creation, cache_read_tokens: read, output_tokens: 13,
        }],
        loading: false,
        columns: [],
      },
      global: {
        stubs: { DataTable: DataTableStub, EmptyState: true, Icon: true, Teleport: true },
      },
    })

    const tokens = wrapper.get('[data-testid="tokens-cell"]')
    const cacheRead = tokens.get('[data-testid="cache-read-tokens"]')
    const hitRate = tokens.get('[data-testid="cache-hit-rate"]')
    expect(cacheRead.text()).toBe(read > 0 ? '1.7K' : '0')
    expect(hitRate.text()).toBe(expected)
    expect(cacheRead.element.nextElementSibling).toBe(hitRate.element)
    expect(cacheRead.element.parentElement?.classList.contains('inline-flex')).toBe(true)
    expect(cacheRead.classes()).toEqual(expect.arrayContaining(['text-sky-600', 'dark:text-sky-400']))
    expect(hitRate.classes()).toEqual(expect.arrayContaining(['text-violet-600', 'dark:text-violet-400']))
  })
})

describe('admin UsageTable output token speed', () => {
  it('shows streamed output speed and an explicit non-stream fallback label', () => {
    const wrapper = mount(UsageTable, {
      props: {
        data: [
          {
            request_id: 'req-stream-speed', output_tokens: 900, input_tokens: 0, cache_creation_tokens: 0, cache_read_tokens: 0,
            first_token_ms: 500, duration_ms: 3500, stream: true, model: 'gpt-5.4', actual_cost: 0, total_cost: 0,
          },
          {
            request_id: 'req-sync-speed', output_tokens: 120, input_tokens: 0, cache_creation_tokens: 0, cache_read_tokens: 0,
            first_token_ms: null, duration_ms: 2000, stream: false, model: 'gpt-5.4', actual_cost: 0, total_cost: 0,
          },
          {
            request_id: 'req-invalid-speed', output_tokens: 100, input_tokens: 0, cache_creation_tokens: 0, cache_read_tokens: 0,
            first_token_ms: 1000, duration_ms: 1000, stream: true, model: 'gpt-5.4', actual_cost: 0, total_cost: 0,
          },
        ],
        loading: false,
        columns: [],
      },
      global: {
        stubs: { DataTable: DataTableStub, EmptyState: true, Icon: true, Teleport: true },
      },
    })

    const speedRows = wrapper.findAll('[data-testid="output-token-speed"]')
    expect(speedRows[0].text()).toContain('300.00 t/s')
    expect(speedRows[0].text()).not.toContain('non-stream')
    expect(speedRows[1].text()).toContain('60.00 t/s')
    expect(speedRows[1].text()).toContain('non-stream')
    expect(speedRows[2].text()).toContain('-')
    for (const speed of speedRows) {
      expect(speed.classes()).toEqual(expect.arrayContaining(['text-violet-600', 'dark:text-violet-400']))
    }
  })
})
