import assert from 'node:assert/strict'
import crypto from 'node:crypto'
import fs from 'node:fs'
import http from 'node:http'
import os from 'node:os'
import path from 'node:path'
import { test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { chromium } from '@playwright/test'
import { RegistrationRunner } from './registration.mjs'

process.env.NODE_ENV = 'test'
process.env.TEAM_CHILD_AUTOMATION_TOKEN = 'registration-fixture'
const { handle, registrations, registrationStore, workflowNodeDefinitions } = await import('./server.mjs')
const email = 'team1000@example.test'
const token = process.env.TEAM_CHILD_AUTOMATION_TOKEN
const body = { confirmed: true }

test('restores an encrypted, owner-bound ledger without modifying Team workflow state', t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'xiass-registration-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  const file = path.join(dir, 'workflows.enc')
  const rows = [{ email, registered_at: '2026-01-01T10:30:11Z' }]
  registrationStore(file).save('42', rows)
  assert.deepEqual(registrationStore(file).load('42'), rows)
  assert.deepEqual(registrationStore(file).load('41'), [])
  assert.equal(fs.existsSync(file), false)
  const ledger = `${file}.registrations-42.enc`
  assert.equal(fs.readFileSync(ledger, 'utf8').includes(email), false)
  fs.copyFileSync(ledger, `${file}.registrations-41.enc`)
  assert.throws(() => registrationStore(file).load('41'))
})

function fixture(overrides = {}) {
  const saved = new Map()
  let closed = 0
  const runner = new RegistrationRunner({
    token, ttl: 30000, steps: workflowNodeDefinitions, busy: () => false,
    load: owner => saved.get(owner) || [], save: (owner, rows) => saved.set(owner, rows),
    open: async () => ({ context: { async close() { closed++ } }, page: {} }),
    async requestCode(job) { job.currentNodeKey = 'mailbox' },
    async verify() {}, ...overrides
  })
  return { runner, saved, closed: () => closed }
}

test('rejects concurrent, duplicate, stale and cross-owner requests without saving codes', async () => {
  const { runner, saved, closed } = fixture()
  assert.throws(() => runner.start('4', email, {}))
  assert.throws(() => fixture({ busy: () => true }).runner.start('4', email, body))
  const previous_digest = crypto.createHmac('sha256', token).update(`${email}:123456`).digest('hex')
  const { workflow } = runner.start('4', email, { ...body, previous_digest })
  assert.equal(workflow.nodes.length, 5)
  assert.deepEqual(runner.state('5'), { workflow: null, accounts: [] })
  assert.throws(() => runner.start('5', email, body))
  await delay(0)
  assert.throws(() => runner.current('5', workflow.id))
  assert.throws(() => runner.submit('4', workflow.id, 'another@example.test', '654321'))
  assert.deepEqual(runner.submit('4', workflow.id, email, '123456'), { waiting: true })
  assert.equal(saved.size, 0)
  runner.submit('4', workflow.id, email, '654321')
  assert.throws(() => runner.submit('4', workflow.id, email, '654321'))
  await delay(0)
  assert.equal(closed(), 1)
  assert.equal(saved.get('4').length, 1)
  assert.deepEqual(Object.keys(saved.get('4')[0]), ['email', 'registered_at'])
  assert.doesNotMatch(JSON.stringify(runner.state('4')), /654321|previous_digest|123456/)
  assert.throws(() => runner.start('4', email, body))
  const restored = fixture({ load: owner => saved.get(owner) || [] }).runner
  assert.equal(restored.state('4').accounts[0].email, email)
  assert.equal(restored.state('4').workflow, null)
  assert.deepEqual(restored.state('5').accounts, [])
})

test('no row after rejection, cancellation during validation, expiry or persistence failure', async () => {
  for (const scenario of ['rejection', 'cancel', 'expiry', 'storage']) {
    const { runner, saved, closed } = fixture({
      async verify() { if (scenario === 'rejection') throw new Error('external page secret') },
      save() { if (scenario === 'storage') throw new Error('disk full'); assert.fail('unexpected save') }
    })
    const { workflow } = runner.start('4', email, body)
    await delay(0)
    runner.submit('4', workflow.id, email, '123456')
    if (scenario === 'cancel') runner.stop(runner.current('4', workflow.id))
    if (scenario === 'expiry') runner.job.expiresAt = 0
    await delay(0)
    assert.equal(closed(), 1)
    assert.equal(saved.size, 0)
    assert.equal(runner.state('4').workflow.status, scenario === 'cancel' ? 'cancelled' : 'failed')
    assert.equal(runner.state('4').accounts.length, 0)
    assert.doesNotMatch(JSON.stringify(runner.state('4')), /external page secret|disk full/)
  }
})

const executablePath = process.env.CHROMIUM_EXECUTABLE_PATH || chromium.executablePath()
test('real Chromium, local fixture: verify registration, never navigate to Team or OAuth', {
  skip: !fs.existsSync(executablePath), timeout: 30000
}, async t => {
  const browser = await chromium.launch({ executablePath })
  t.after(() => browser.close())
  const service = http.createServer(handle)
  await new Promise(resolve => service.listen(0, '127.0.0.1', resolve))
  t.after(() => service.close())
  const endpoint = `http://127.0.0.1:${service.address().port}`
  const request = async (path, data, status = 200) => {
    const response = await fetch(endpoint + path, {
      method: data ? 'POST' : 'GET', headers: { 'X-XIASS-Team-Child-Token': token }, body: JSON.stringify(data)
    })
    const result = await response.json()
    assert.equal(response.status, status, JSON.stringify(result))
    return result
  }
  const visited = []
  let page
  registrations.open = async () => {
    const context = await browser.newContext({ serviceWorkers: 'block' })
    await context.route('**/*', route => {
      const url = new URL(route.request().url())
      visited.push(url.pathname)
      if (url.origin !== 'https://chatgpt.com') return route.abort()
      const form = (action, fields) => `<form method="post" action="${action}">${fields}<button>Continue</button></form>`
      const html = {
        '/': form('/verify', '<input name="email" type="email">'),
        '/verify': form('/profile', 'Verify your email <input name="code" autocomplete="one-time-code">'),
        '/profile': form('/home', '<input autocomplete="name" name="name"><input name="age" aria-label="Age" inputmode="numeric">'),
        '/home': '<button data-testid="accounts-profile-button">Profile</button>'
      }[url.pathname]
      return html ? route.fulfill({ contentType: 'text/html', body: html }) : route.abort()
    })
    page = await context.newPage()
    return { context, page }
  }
  let rows = []
  registrations.save = (_, records) => { rows = records }
  const wait = async status => {
    for (let i = 0; i < 100; i++) {
      const { workflow } = await request('/registrations/42')
      assert.notEqual(workflow.status, 'failed', workflow.error)
      if (workflow.status === status) return workflow
      await delay(80)
    }
    assert.fail(`timeout waiting for ${status}`)
  }
  assert.equal((await fetch(endpoint + '/registrations/42')).status, 401)
  const foreign = await browser.newPage()
  await foreign.route('**/*', route => route.fulfill({ contentType: 'text/html', body: 'Verify your email <input name="code">' }))
  await foreign.goto('https://wrong.example.test/')
  await assert.rejects(registrations.verify(foreign, '123456', () => {}), /离开官方站点/)
  assert.equal(await foreign.locator('input').inputValue(), '')
  await foreign.close()
  const { workflow } = await request('/registrations/42', { ...body, email })
  await wait('waiting')
  assert.equal(rows.length, 0)
  assert.equal((await request('/workflows/active')).active, false)
  await request(`/registrations/42/${workflow.id}/email-code`, { email, code: '123456' })
  await wait('manual_required')
  assert.equal(rows.length, 0)
  assert.equal(await page.locator('[name=name]').inputValue(), '')
  await page.getByText('Continue').click()
  const completed = await wait('completed')
  assert.deepEqual(completed.nodes.map(node => node.key), ['signup', 'email', 'mail', 'mailbox', 'email_code'])
  assert.ok(completed.nodes.every(node => node.status === 'completed'))
  assert.equal(rows[0].email, email)
  assert.deepEqual(visited, ['/', '/verify', '/profile', '/home'])
  assert.equal((await request('/workflows/active')).active, false)
})
