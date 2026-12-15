import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import { describe, expect, it } from 'vitest'

const componentPath = resolve(dirname(fileURLToPath(import.meta.url)), '../AppSidebar.vue')
const componentSource = readFileSync(componentPath, 'utf8')
const stylePath = resolve(dirname(fileURLToPath(import.meta.url)), '../../../style.css')
const styleSource = readFileSync(stylePath, 'utf8')

it('keeps pool management in the sidebar without a separate workbench entry', () => {
  expect(componentSource).toContain("path: '/pool-status'")
  expect(componentSource).not.toContain('/admin/openai-reauthorization')
})

describe('AppSidebar custom SVG styles', () => {
  it('does not override uploaded SVG fill or stroke colors', () => {
    expect(componentSource).toContain('.sidebar-svg-icon {')
    expect(componentSource).toContain('color: currentColor;')
    expect(componentSource).toContain('display: block;')
    expect(componentSource).not.toContain('stroke: currentColor;')
    expect(componentSource).not.toContain('fill: none;')
  })
})

describe('AppSidebar scroll position persistence', () => {
  it('binds a template ref to the sidebar nav element', () => {
    expect(componentSource).toContain('ref="sidebarNavRef"')
    expect(componentSource).toContain('sidebar-nav')
  })

  it('declares sidebarNavRef in script setup', () => {
    expect(componentSource).toContain("const sidebarNavRef = ref<HTMLElement | null>(null)")
  })

  it('saves scroll position on beforeUnmount', () => {
    expect(componentSource).toContain('onBeforeUnmount')
    expect(componentSource).toContain('appStore.sidebarScrollTop')
    expect(componentSource).toContain('sidebarNavRef.value.scrollTop')
  })

  it('restores scroll position on mount', () => {
    expect(componentSource).toContain('onMounted')
    expect(componentSource).toContain('appStore.sidebarScrollTop')
    expect(componentSource).toContain('nextTick')
  })
})

describe('AppSidebar header styles', () => {
  it('does not clip the version badge dropdown', () => {
    const sidebarHeaderBlockMatch = styleSource.match(/\.sidebar-header\s*\{[\s\S]*?\n {2}\}/)
    const sidebarBrandBlockMatch = componentSource.match(/\.sidebar-brand\s*\{[\s\S]*?\n\}/)

    expect(sidebarHeaderBlockMatch).not.toBeNull()
    expect(sidebarBrandBlockMatch).not.toBeNull()
    expect(sidebarHeaderBlockMatch?.[0]).not.toContain('@apply overflow-hidden;')
    expect(sidebarBrandBlockMatch?.[0]).not.toContain('overflow: hidden;')
  })
})

describe('AppSidebar XIASS update flow', () => {
  it('only checks for updates after an explicit manual action', () => {
    expect(componentSource).toContain('appStore.fetchVersion(true)')
    expect(componentSource).toContain('function manualCheckVersion()')
    expect(componentSource).not.toContain('appStore.fetchVersion()')
    expect(componentSource).not.toContain('function checkVersion()')
    expect(componentSource).not.toContain('checkVersion()')
    expect(componentSource).toContain('triggerUpdateConfirm')
    expect(componentSource).not.toContain('<VersionBadge')
    expect(componentSource).not.toContain("import VersionBadge")
  })

  it('waits for the target container version instead of reloading on a fixed timer', () => {
    expect(componentSource).toContain('waitForServiceVersion')
    expect(componentSource).toContain('waitForUpdatedContainer(targetVersion)')
    expect(componentSource).not.toContain("setTimeout(() => {\n    window.location.reload()")
  })
})
