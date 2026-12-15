import crypto from 'node:crypto'

const labels = ['新账号注册', '注册邮箱确认', '发起邮箱验证', '等待邮箱验证', '邮箱验证完成']

export class RegistrationConflict extends Error {}

// These jobs never enter the Team workflow map. A Team continuation, restart
// or import must not be able to operate on a registration id.
export class RegistrationRunner {
  constructor({ steps, ttl, token, load, save, open, requestCode, verify, busy }) {
    this.steps = steps.slice(0, labels.length)
    this.ttl = ttl
    this.token = token
    this.load = load
    this.save = save
    this.open = open
    this.requestCode = requestCode
    this.verify = verify
    this.busy = busy
    this.job = null
    this.ledger = new Map()
  }

  get active() {
    return ['running', 'waiting', 'manual_required'].includes(this.job?.status)
  }

  accounts(owner) {
    if (!this.ledger.has(owner)) this.ledger.set(owner, this.load(owner))
    return this.ledger.get(owner)
  }

  state(owner) {
    const job = this.job?.owner === owner ? this.job : null
    return {
      accounts: this.accounts(owner),
      workflow: job && {
        id: job.id, email: job.inviteEmail, status: job.status, current_node: job.currentNodeKey,
        nodes: job.nodes, error: job.error, expires_at: new Date(job.expiresAt).toISOString()
      }
    }
  }

  start(owner, email, body) {
    if (body.confirmed !== true) throw new RegistrationConflict('请先确认注册邮箱')
    if (this.active || this.busy()) throw new RegistrationConflict('浏览器已有任务，请先完成或停止当前任务')
    if (this.accounts(owner).some(row => row.email === email)) throw new RegistrationConflict('该邮箱已在注册卡台中')
    const job = this.job = {
      id: crypto.randomBytes(24).toString('base64url'), mode: 'registration_only', owner,
      inviteEmail: email, previousDigest: body.previous_digest, expiresAt: Date.now() + this.ttl,
      status: 'running', currentNodeKey: 'signup', error: '',
      nodes: this.steps.map(([key], index) => ({ key, number: index + 1, label: labels[index], status: index ? 'pending' : 'running', message: '' }))
    }
    job.timer = setTimeout(() => this.stop(job, '注册会话已过期，请重新开始'), this.ttl)
    job.timer.unref()
    void this.begin(job)
    return this.state(owner)
  }

  async begin(job) {
    try {
      const session = await this.open()
      if (job.cancelRequested) return await session.context.close()
      job.session = session
      await this.requestCode(job, session.page)
      if (!job.cancelRequested) job.status = 'waiting'
    } catch {
      this.stop(job, '未能进入邮箱验证，请检查浏览器和注册邮箱')
    }
  }

  current(owner, id) {
    if (!this.active || this.job.owner !== owner || this.job.id !== id) throw new RegistrationConflict('注册任务不存在或已结束')
    return this.job
  }

  submit(owner, id, email, code) {
    const job = this.current(owner, id)
    if (email !== job.inviteEmail || job.status !== 'waiting' || job.currentNodeKey !== 'mailbox') {
      throw new RegistrationConflict('当前任务与邮箱或验证阶段不匹配')
    }
    const digest = crypto.createHmac('sha256', this.token).update(`${email}:${code}`).digest('hex')
    if (digest === job.previousDigest) return { waiting: true }
    job.status = 'running'
    job.currentNodeKey = 'email_code'
    Object.assign(job.nodes[3], { status: 'completed', message: '已收到新验证邮件' })
    Object.assign(job.nodes[4], { status: 'running', message: '正在确认注册结果' })
    void this.finish(job, code)
    return this.state(owner)
  }

  async finish(job, code) {
    try {
      await this.verify(job.session.page, code, () => {
        if (job.cancelRequested) return
        job.status = 'manual_required'
        job.nodes[4].message = '请在内置浏览器中完成注册页面要求的操作'
      })
    } catch {
      this.stop(job, '注册页未确认成功，请检查验证码或额外验证要求')
      return
    }
    if (job.cancelRequested || job !== this.job) return
    if (Date.now() >= job.expiresAt) return this.stop(job, '注册会话已过期')
    const rows = [{ email: job.inviteEmail, registered_at: new Date().toISOString() }, ...this.accounts(job.owner)]
    try {
      this.save(job.owner, rows)
    } catch {
      this.stop(job, '注册已成功，但保存卡台失败，请检查存储后再核对该邮箱')
      return
    }
    this.ledger.set(job.owner, rows)
    job.status = 'completed'
    Object.assign(job.nodes[4], { status: 'completed', message: '邮箱验证通过，注册成功' })
    this.release(job)
  }

  stop(job, error = '') {
    if (job !== this.job || !this.active) return
    job.cancelRequested = true
    job.status = error ? 'failed' : 'cancelled'
    job.error = error
    const node = job.nodes.find(item => item.key === job.currentNodeKey)
    if (node) Object.assign(node, { status: job.status, message: error || '已停止' })
    this.release(job)
  }

  release(job) {
    clearTimeout(job.timer)
    void job.session?.context.close().catch(() => undefined)
    delete job.session
    delete job.previousDigest
  }
}
