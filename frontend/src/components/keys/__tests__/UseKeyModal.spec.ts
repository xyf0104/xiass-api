import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string) => key
  })
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard: vi.fn().mockResolvedValue(true)
  })
}))

import UseKeyModal from '../UseKeyModal.vue'

describe('UseKeyModal', () => {
  it('switches client setup across all selected key platforms and resets when reopened', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-multi-group',
        baseUrl: 'https://example.com',
        platform: 'openai',
        groups: [
          { platform: 'openai' },
          { platform: 'openai' },
          { platform: 'anthropic' },
          { platform: 'gemini' },
          { platform: 'antigravity' },
          { platform: 'grok' }
        ]
      },
      global: {
        stubs: {
          BaseDialog: { template: '<div><slot /></div>' },
          Icon: true
        }
      }
    })
    try {
      const selector = wrapper.get('select')
      const code = () => wrapper.findAll('pre code').map(block => block.text()).join('\n')
      expect(wrapper.findAll('select option').map(option => option.attributes('value')))
        .toEqual(['openai', 'anthropic', 'gemini', 'antigravity', 'grok'])
      expect((selector.element as HTMLSelectElement).value).toBe('openai')
      expect(code()).toContain('[model_providers.OpenAI]')

      await selector.setValue('anthropic')
      expect(code()).toContain('ANTHROPIC_BASE_URL="https://example.com"')
      expect(code()).toContain('ANTHROPIC_AUTH_TOKEN="sk-multi-group"')
      await selector.setValue('gemini')
      expect(code()).toContain('GOOGLE_GEMINI_BASE_URL="https://example.com"')
      await selector.setValue('antigravity')
      expect(code()).toContain('ANTHROPIC_BASE_URL="https://example.com/antigravity"')
      await wrapper.findAll('button').find(button => button.text().includes('cliTabs.geminiCli'))!.trigger('click')
      expect(code()).toContain('GOOGLE_GEMINI_BASE_URL="https://example.com/antigravity"')
      await selector.setValue('grok')
      expect(code()).toContain('[model."xiass-grok"]')

      await wrapper.setProps({ show: false })
      await wrapper.setProps({ show: true })
      expect((selector.element as HTMLSelectElement).value).toBe('openai')
      expect(code()).toContain('[model_providers.OpenAI]')
    } finally {
      wrapper.unmount()
    }
  })

  it('supports groups-only keys and messages dispatch from a secondary OpenAI group', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-groups-only',
        baseUrl: 'https://example.com',
        platform: null,
        groups: [{ platform: 'anthropic' }, { platform: 'openai', allow_messages_dispatch: true }]
      },
      global: {
        stubs: {
          BaseDialog: { template: '<div><slot /></div>' },
          Icon: true
        }
      }
    })
    try {
      expect(wrapper.text()).not.toContain('keys.useKeyModal.noGroupTitle')
      await wrapper.get('select').setValue('openai')
      const claudeTab = wrapper.findAll('button').find(button => button.text().includes('cliTabs.claudeCode'))!
      await claudeTab.trigger('click')
      expect(wrapper.find('pre code').text()).toContain('ANTHROPIC_AUTH_TOKEN="sk-groups-only"')

      await wrapper.setProps({ groups: [{ platform: 'gemini' }] })
      expect(wrapper.find('select').exists()).toBe(false)
      expect(wrapper.find('pre code').text()).toContain('GEMINI_API_KEY="sk-groups-only"')
    } finally {
      wrapper.unmount()
    }
  })

  it('renders Grok Build and OpenCode setup for Grok groups', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-grok-test',
        baseUrl: 'https://example.com/v1',
        platform: 'grok'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const grokTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.grokCli')
    )
    expect(grokTab).toBeDefined()

    const grokConfig = wrapper.findAll('pre code')
      .map((code) => code.text())
      .find((content) => content.includes('[model."xiass-grok"]'))
    expect(grokConfig).toBeDefined()
    expect(grokConfig).toContain('model = "grok-4.5"')
    expect(grokConfig).toContain('base_url = "https://example.com/v1"')
    expect(grokConfig).toContain('api_key = "sk-grok-test"')
    expect(grokConfig).toContain('api_backend = "responses"')

    const windowsTab = wrapper.findAll('button').find(
      (button) => button.text().trim() === 'Windows'
    )
    expect(windowsTab).toBeDefined()
    await windowsTab!.trigger('click')
    await nextTick()
    expect(wrapper.text()).toContain('%userprofile%\\.grok/config.toml')

    const opencodeTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.opencode')
    )
    expect(opencodeTab).toBeDefined()
    await opencodeTab!.trigger('click')
    await nextTick()

    const parsed = JSON.parse(wrapper.find('pre code').text())
    expect(parsed.provider.grok.npm).toBe('@ai-sdk/openai')
    expect(parsed.provider.grok.options).toEqual({
      baseURL: 'https://example.com/v1',
      apiKey: 'sk-grok-test'
    })
    expect(parsed.provider.grok.models['grok-4.7']).toEqual({
      name: 'Grok 4.7',
      modalities: {
        input: ['text', 'image'],
        output: ['text']
      },
      options: {
        reasoningEffort: 'high'
      },
      variants: {
        low: { reasoningEffort: 'low' },
        medium: { reasoningEffort: 'medium' },
        high: { reasoningEffort: 'high' },
        xhigh: { reasoningEffort: 'xhigh' }
      }
    })
    expect(parsed.provider.grok.models['grok-4.7'].limit).toBeUndefined()
    expect(parsed.provider.grok.models['grok-4.5']).toBeDefined()
    expect(parsed.provider.grok.models['grok-build-0.1']).toBeDefined()
    expect(parsed.provider.grok.models['grok-composer-2.5-fast']).toBeDefined()
    expect(parsed.provider.grok.models['gpt-5.6']).toBeUndefined()
  })

  it('renders XIASS Grok Codex config with WebSocket v2 and high reasoning', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-grok-codex-test',
        baseUrl: 'https://example.com/v1',
        platform: 'grok'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const codexTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.codexCli')
    )
    expect(codexTab).toBeDefined()
    await codexTab!.trigger('click')
    await nextTick()

    let codeBlocks = wrapper.findAll('pre code').map((code) => code.text())
    const configToml = codeBlocks.find((content) =>
      content.includes('[model_providers.xiass_grok]')
    )
    expect(configToml).toBeDefined()
    expect(configToml).toContain('model_provider = "xiass_grok"')
    expect(configToml).toContain('name = "XIASS Grok"')
    expect(configToml).toContain('model_reasoning_effort = "high"')
    expect(configToml).toContain('supports_websockets = true')
    expect(configToml).toContain('[features]\nresponses_websockets_v2 = true')
    expect(configToml).toContain('env_key = "XIASS_API_KEY"')
    expect(configToml).not.toMatch(/Sub2API|NoWind/i)
    expect(codeBlocks).toContain('export XIASS_API_KEY="sk-grok-codex-test"')

    const windowsTab = wrapper.findAll('button').find(
      (button) => button.text().trim() === 'Windows'
    )
    expect(windowsTab).toBeDefined()
    await windowsTab!.trigger('click')
    await nextTick()

    codeBlocks = wrapper.findAll('pre code').map((code) => code.text())
    expect(wrapper.text()).toContain('%USERPROFILE%\\.codex\\config.toml')
    expect(codeBlocks).toContain('$env:XIASS_API_KEY="sk-grok-codex-test"')
  })

  it('renders Claude Code setup through the Grok Messages gateway', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-grok-claude-test',
        baseUrl: 'https://example.com/v1',
        platform: 'grok'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const claudeTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.claudeCode')
    )
    expect(claudeTab).toBeDefined()
    await claudeTab!.trigger('click')
    await nextTick()

    let codeBlocks = wrapper.findAll('pre code').map((code) => code.text())
    expect(codeBlocks.join('\n')).toContain('ANTHROPIC_BASE_URL="https://example.com"')
    expect(codeBlocks.join('\n')).toContain('ANTHROPIC_AUTH_TOKEN="sk-grok-claude-test"')
    expect(codeBlocks.join('\n')).toContain('ANTHROPIC_DEFAULT_FABLE_MODEL="grok-4.5"')
    expect(codeBlocks.join('\n')).toContain('CLAUDE_CODE_SUBAGENT_MODEL="grok-4.5"')
    const settings = codeBlocks.find((content) => content.includes('"$schema"'))
    expect(settings).toBeDefined()
    expect(JSON.parse(settings!).env.ANTHROPIC_MODEL).toBe('grok-4.5')
    expect(wrapper.text()).toContain('keys.useKeyModal.grok.claudeNote')

    const powershellTab = wrapper.findAll('button').find(
      (button) => button.text().trim() === 'PowerShell'
    )
    expect(powershellTab).toBeDefined()
    await powershellTab!.trigger('click')
    await nextTick()
    codeBlocks = wrapper.findAll('pre code').map((code) => code.text())
    expect(codeBlocks.join('\n')).toContain('$env:ANTHROPIC_MODEL="grok-4.5"')
    expect(wrapper.text()).toContain('%USERPROFILE%\\.claude\\settings.json')
  })

  it('renders GPT-5.5 and goals feature in OpenAI Codex config', () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-test',
        baseUrl: 'https://example.com/v1',
        platform: 'openai'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const codeBlocks = wrapper.findAll('pre code').map((code) => code.text())
    const configToml = codeBlocks.find((content) => content.includes('model_provider = "OpenAI"'))

    expect(configToml).toBeDefined()
    expect(configToml).toContain('model = "gpt-5.5"')
    expect(configToml).toContain('review_model = "gpt-5.5"')
    expect(configToml).not.toContain('model = "gpt-5.4"')
    expect(configToml).not.toContain('model_context_window')
    expect(configToml).not.toContain('model_auto_compact_token_limit')
    expect(configToml).toContain('[features]\ngoals = true')

    const helperDownloads = wrapper.findAll('a').map((link) => link.attributes('href'))
    expect(helperDownloads).toContain(
      'https://github.com/xyf0104/xiass-api/releases/download/codex-helper-latest/xiass-codex-helper-macos-universal.zip'
    )
    expect(helperDownloads).toContain(
      'https://github.com/xyf0104/xiass-api/releases/download/codex-helper-latest/xiass-codex-helper-windows-x64.exe'
    )
  })

  it('renders GPT-5.5 and goals feature in OpenAI Codex WebSocket config', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-test',
        baseUrl: 'https://example.com/v1',
        platform: 'openai'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const wsTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.codexCliWs')
    )

    expect(wsTab).toBeDefined()
    await wsTab!.trigger('click')
    await nextTick()

    const codeBlocks = wrapper.findAll('pre code').map((code) => code.text())
    const configToml = codeBlocks.find((content) => content.includes('supports_websockets = true'))

    expect(configToml).toBeDefined()
    expect(configToml).toContain('model = "gpt-5.5"')
    expect(configToml).toContain('review_model = "gpt-5.5"')
    expect(configToml).not.toContain('model = "gpt-5.4"')
    expect(configToml).not.toContain('model_context_window')
    expect(configToml).not.toContain('model_auto_compact_token_limit')
    expect(configToml).toContain('[features]\nresponses_websockets_v2 = true\ngoals = true')
  })

  it('renders GPT-5.4 mini entry in OpenCode config', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-test',
        baseUrl: 'https://example.com/v1',
        platform: 'openai'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const opencodeTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.opencode')
    )

    expect(opencodeTab).toBeDefined()
    await opencodeTab!.trigger('click')
    await nextTick()

    const codeBlock = wrapper.find('pre code')
    expect(codeBlock.exists()).toBe(true)
    expect(codeBlock.text()).toContain('"name": "GPT-5.4 Mini"')
    expect(codeBlock.text()).not.toContain('"name": "GPT-5.4 Nano"')
  })

  it('renders GPT-6.2 and existing GPT aliases with upstream reasoning variants in OpenCode config', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-test',
        baseUrl: 'https://example.com/v1',
        platform: 'openai'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const opencodeTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.opencode')
    )
    expect(opencodeTab).toBeDefined()
    await opencodeTab!.trigger('click')
    await nextTick()

    const parsed = JSON.parse(wrapper.find('pre code').text())
    const models = parsed.provider.openai.models
    for (const model of ['gpt-5.6', 'gpt-5.6-sol', 'gpt-5.6-terra', 'gpt-5.6-luna']) {
      expect(models[model]).toBeDefined()
      expect(models[model].variants).toHaveProperty('max')
      expect(models[model].variants).toHaveProperty('xhigh')
    }
    expect(models['gpt-5.6'].name).toBe('GPT-5.6 (Sol)')
    for (const model of ['gpt-6', 'gpt-6-sol', 'gpt-6-astra', 'gpt-6-luna']) {
      expect(models[model]).toBeDefined()
      expect(models[model].limit).toEqual({ context: 1050000, output: 128000 })
      expect(models[model].variants).toHaveProperty('max')
      expect(models[model].variants).toHaveProperty('xhigh')
    }
    expect(models['gpt-6'].name).toBe('GPT-6 (Astra)')
    expect(models['gpt-6-astra'].name).toBe('GPT-6 Astra')
    expect(models['gpt-6-sol'].name).toBe('GPT-6 Sol')
    expect(models['gpt-6-luna'].name).toBe('GPT-6 Luna')
    for (const [model, name] of [['gpt-6.2-sol', 'GPT-6.2 Sol'], ['gpt-6.2-astra', 'GPT-6.2 Astra']]) {
      expect(models[model]).toEqual({
        name,
        limit: { context: 1050000, output: 128000 },
        options: { store: false },
        variants: { low: {}, medium: {}, high: {}, xhigh: {}, max: {} }
      })
      expect(models[model].variants).not.toHaveProperty('none')
      expect(models[model].variants).not.toHaveProperty('minimal')
    }
    expect(parsed.provider.openai.options).toEqual({ baseURL: 'https://example.com/v1', apiKey: 'sk-test' })
  })

  it('exports Claude 5.5 models on the Anthropic provider', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-claude-test',
        baseUrl: 'https://example.com/v1',
        platform: 'anthropic'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const opencodeTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.opencode')
    )
    expect(opencodeTab).toBeDefined()
    await opencodeTab!.trigger('click')
    await nextTick()

    const models = JSON.parse(wrapper.find('pre code').text()).provider.anthropic.models
    for (const model of ['claude-opus-5-5', 'claude-sonnet-5-5', 'claude-haiku-5-5']) {
      expect(models[model]).toBeDefined()
      expect(models[model].limit).toEqual({ context: 1000000, output: 128000 })
      expect(models[model].options.thinking).toEqual({ type: 'adaptive' })
      expect(models[model].variants).toHaveProperty('xhigh')
    }
  })

  it('exports Gemini 4 Argon tiers for Antigravity Gemini', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-antigravity-test',
        baseUrl: 'https://example.com/v1',
        platform: 'antigravity'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const opencodeTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.opencode')
    )
    expect(opencodeTab).toBeDefined()
    await opencodeTab!.trigger('click')
    await nextTick()

    const geminiConfig = wrapper.findAll('pre code')
      .map((code) => code.text())
      .find((content) => content.includes('"antigravity-gemini"'))
    expect(geminiConfig).toBeDefined()
    const models = JSON.parse(geminiConfig!).provider['antigravity-gemini'].models
    expect(models['gemini-4-argon-high'].options.thinking).toEqual({ budgetTokens: -1, type: 'enabled' })
    expect(models['gemini-4-argon-medium'].options.thinking).toEqual({ budgetTokens: 4000, type: 'enabled' })
    expect(models['gemini-4-argon-low'].options.thinking).toEqual({ budgetTokens: 1000, type: 'enabled' })
  })

  it.each(['gemini', 'antigravity'] as const)('exports base Carbon without invented tiers or limits for %s', async (platform) => {
    const wrapper = mount(UseKeyModal, {
      props: { show: true, apiKey: 'sk-test', baseUrl: 'https://example.com/v1', platform },
      global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' }, Icon: true } }
    })
    const opencodeTab = wrapper.findAll('button').find(button =>
      button.text().includes('keys.useKeyModal.cliTabs.opencode')
    )!
    await opencodeTab.trigger('click')
    const provider = platform === 'antigravity' ? 'antigravity-gemini' : 'gemini'
    const config = wrapper.findAll('pre code').map(code => code.text()).find(content => content.includes(`"${provider}"`))!
    const models = JSON.parse(config).provider[provider].models
    expect(models['gemini-4-carbon']).toEqual({ name: 'Gemini 4 Carbon' })
    expect(Object.keys(models).filter(model => model.startsWith('gemini-4-carbon'))).toEqual(['gemini-4-carbon'])
    wrapper.unmount()
  })

  it('provides DeepSeek V4 models for OpenCode and Codex', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-deepseek-test',
        baseUrl: 'https://example.com/v1',
        platform: 'deepseek'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const opencodeTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.opencode')
    )
    expect(opencodeTab).toBeDefined()
    await opencodeTab!.trigger('click')
    await nextTick()

    const openCode = JSON.parse(wrapper.find('pre code').text())
    expect(openCode.provider.deepseek.npm).toBe('@ai-sdk/openai-compatible')
    for (const model of ['deepseek-flash', 'deepseek-v4-pro', 'deepseek-v4-flash', 'deepseek-v4-flash-vision-exp']) {
      expect(openCode.provider.deepseek.models[model]).toBeDefined()
    }

    const codexTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.codexCli')
    )
    expect(codexTab).toBeDefined()
    await codexTab!.trigger('click')
    await nextTick()
    const codexConfig = wrapper.findAll('pre code')
      .map((code) => code.text())
      .find((content) => content.includes('[model_providers.DeepSeek]'))
    expect(codexConfig).toBeDefined()
    expect(codexConfig).toContain('model = "deepseek-v4-pro"')
    expect(codexConfig).toContain('base_url = "https://example.com/v1"')
  })

  it('renders Claude Fable 5 OpenCode config with adaptive thinking', async () => {
    const wrapper = mount(UseKeyModal, {
      props: {
        show: true,
        apiKey: 'sk-test',
        baseUrl: 'https://example.com/v1',
        platform: 'antigravity'
      },
      global: {
        stubs: {
          BaseDialog: {
            template: '<div><slot /><slot name="footer" /></div>'
          },
          Icon: {
            template: '<span />'
          }
        }
      }
    })

    const opencodeTab = wrapper.findAll('button').find((button) =>
      button.text().includes('keys.useKeyModal.cliTabs.opencode')
    )

    expect(opencodeTab).toBeDefined()
    await opencodeTab!.trigger('click')
    await nextTick()

    const claudeConfig = wrapper.findAll('pre code')
      .map((code) => code.text())
      .find((content) => content.includes('"antigravity-claude"'))

    expect(claudeConfig).toBeDefined()
    const parsed = JSON.parse(claudeConfig!)
    const fable = parsed.provider['antigravity-claude'].models['claude-fable-5']

    expect(fable.name).toBe('Claude Fable 5')
    expect(fable.limit).toEqual({ context: 1048576, output: 128000 })
    expect(fable.options.thinking).toEqual({ type: 'adaptive' })
    expect(fable.options.thinking).not.toHaveProperty('budgetTokens')
  })
})
