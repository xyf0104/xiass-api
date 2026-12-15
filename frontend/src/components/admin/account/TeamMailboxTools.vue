<template>
  <section class="team-oauth-side-module" aria-labelledby="team-mailbox-tools-title">
    <div class="team-oauth-side-module-heading">
      <span class="team-oauth-side-module-icon" aria-hidden="true">
        <Icon name="mail" size="sm" :stroke-width="2" />
      </span>
      <h3 id="team-mailbox-tools-title">邮箱与验证码</h3>
      <button
        type="button"
        data-testid="team-open-mailbox-share"
        class="btn btn-secondary ml-auto flex shrink-0 items-center gap-1 whitespace-nowrap !px-2 !py-1 text-xs"
        :disabled="!mailboxActionEmail || mailboxSelecting"
        title="生成或管理当前邮箱的接码链接"
        @click="mailboxActionEmail && emit('open-mailbox-share', mailboxActionEmail)"
      >
        <Icon name="link" size="xs" :stroke-width="2" />
        <span>接码链接</span>
      </button>
    </div>

    <label class="team-oauth-side-label" for="team-history-mailbox">历史邮箱</label>
    <Select
      id="team-history-mailbox"
      data-testid="team-history-mailbox-select"
      class="team-oauth-mailbox-select"
      :model-value="selectedMailboxValue"
      :options="historyMailboxOptions"
      :disabled="mailboxSelecting || lockMailbox || historyMailboxes.length === 0"
      placeholder="请选择历史邮箱"
      placement="bottom"
      searchable
      search-placeholder="搜索邮箱..."
      empty-text="暂无历史邮箱"
      aria-label="历史邮箱"
      @update:model-value="emit('select-mailbox', String($event ?? ''))"
    />

    <button
      type="button"
      class="team-oauth-mailbox-value w-full text-left"
      :disabled="!mailboxActionEmail"
      :title="mailboxActionEmail ? '点击邮箱框复制' : '尚未创建邮箱'"
      @click="mailboxActionEmail && emit('copy-mailbox', mailboxActionEmail)"
    >
      <span class="min-w-0 flex-1">
        <span class="team-oauth-side-label">当前邮箱</span>
        <code class="mt-1 block truncate">{{ mailboxActionEmail || '尚未创建' }}</code>
      </span>
      <Icon name="copy" size="xs" class="shrink-0 opacity-60" :stroke-width="2" aria-hidden="true" />
    </button>

    <div
      data-testid="team-sidebar-mailbox-code"
      class="team-oauth-mailbox-value"
      :class="mailboxCode ? 'cursor-copy' : ''"
      :title="mailboxCode ? '点击验证码框复制' : undefined"
      role="button"
      :tabindex="mailboxCode ? 0 : -1"
      @click="mailboxCode && emit('copy-mailbox-code', mailboxCode)"
      @keydown.enter.prevent="mailboxCode && emit('copy-mailbox-code', mailboxCode)"
      @keydown.space.prevent="mailboxCode && emit('copy-mailbox-code', mailboxCode)"
    >
      <div class="min-w-0 flex-1">
        <span class="team-oauth-side-label">邮箱验证码</span>
        <code data-testid="team-sidebar-mailbox-code-value" class="mt-1 block truncate">{{ mailboxCode || (mailboxCodePolling ? '轮询中' : '等待邮件') }}</code>
      </div>
      <button
        type="button"
        class="team-oauth-icon-button"
        title="立即检查邮箱"
        aria-label="立即检查邮箱"
        :disabled="!mailboxEmail || mailboxCodeLoading"
        @click.stop="emit('poll-mailbox')"
      >
        <Icon name="refresh" size="xs" :class="mailboxCodePolling || mailboxCodeLoading ? 'animate-spin' : ''" :stroke-width="2" />
      </button>
    </div>

    <div class="team-oauth-mailbox-actions">
      <button
        type="button"
        data-testid="team-create-mailbox"
        class="btn btn-secondary flex min-w-0 items-center justify-center gap-1.5 whitespace-nowrap !px-2 !py-1.5 text-xs"
        :disabled="createMailboxDisabled || !mailboxConfigured"
        title="新建邮箱"
        @click="emit('create-mailbox')"
      >
        <Icon name="mail" size="xs" :stroke-width="2" />
        <span>新建邮箱</span>
      </button>
      <button
        type="button"
        data-testid="team-open-mailbox"
        class="btn btn-secondary flex min-w-0 items-center justify-center gap-1.5 whitespace-nowrap !px-2 !py-1.5 text-xs"
        :disabled="mailboxActionsDisabled || mailboxSelecting || !mailboxActionEmail"
        title="打开选中的历史邮箱并重新轮询验证码"
        @click="mailboxActionEmail && emit('open-mailbox', mailboxActionEmail)"
      >
        <Icon name="refresh" size="xs" :class="mailboxSelecting ? 'animate-spin' : ''" :stroke-width="2" />
        <span>{{ mailboxSelecting ? '打开中' : '接收验证码' }}</span>
      </button>
    </div>

    <button type="button" data-testid="team-open-history" class="team-oauth-history-link" @click="emit('open-history')">
      <span>历史账号、状态与额度</span>
      <Icon name="arrowRight" size="xs" :stroke-width="2" />
    </button>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { Icon } from '@/components/icons'
import Select, { type SelectOption } from '@/components/common/Select.vue'

const props = withDefaults(defineProps<{
  mailboxEmail?: string
  lockMailbox?: boolean
  historyMailboxes?: string[]
  selectedMailboxEmail?: string
  mailboxCode?: string
  mailboxCodeLoading?: boolean
  mailboxCodePolling?: boolean
  mailboxSelecting?: boolean
  mailboxConfigured?: boolean
  mailboxActionsDisabled?: boolean
  createMailboxDisabled?: boolean
}>(), {
  mailboxEmail: '',
  historyMailboxes: () => [],
  selectedMailboxEmail: '',
  mailboxCode: '',
  mailboxCodeLoading: false,
  mailboxCodePolling: false,
  mailboxSelecting: false,
  mailboxConfigured: false,
  mailboxActionsDisabled: false,
  createMailboxDisabled: false,
})

const emit = defineEmits<{
  'select-mailbox': [email: string]
  'create-mailbox': []
  'open-mailbox': [email: string]
  'poll-mailbox': []
  'open-mailbox-share': [email: string]
  'copy-mailbox': [email: string]
  'copy-mailbox-code': [code: string]
  'open-history': [],
}>()

const selectedMailboxValue = computed(() => props.selectedMailboxEmail || props.mailboxEmail || props.historyMailboxes[0] || '')
const mailboxActionEmail = computed(() => selectedMailboxValue.value || props.mailboxEmail)
const historyMailboxOptions = computed<SelectOption[]>(() => props.historyMailboxes.map((email) => ({ value: email, label: email })))
</script>

<style scoped src="./teamMailboxTools.css"></style>
