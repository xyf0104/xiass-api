import { onBeforeUnmount, onMounted, type Ref } from 'vue'

const styles = {
  home: { max: 100, spacing: 12, distance: 160, speed: 24, size: 1.8, radius: 0.3, alpha: 0.15, darkLine: 0.12, lightLine: 0.18 },
  auth: { max: 80, spacing: 15, distance: 150, speed: 30, size: 1.5, radius: 0.5, alpha: 0.2, darkLine: 0.15, lightLine: 0.2 },
  console: { max: 36, spacing: 36, distance: 140, speed: 9, size: 1.5, radius: 0.3, alpha: 0.1, darkLine: 0.08, lightLine: 0.14 }
}

export function useBackgroundParticles(canvasRef: Ref<HTMLCanvasElement | null>, variant: keyof typeof styles) {
  const style = styles[variant]
  let dispose: (() => void) | undefined

  onMounted(() => {
    const canvas = canvasRef.value
    const ctx = canvas?.getContext('2d')
    if (!canvas || !ctx) return

    const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)')
    const count = Math.min(style.max, Math.max(20, Math.floor(window.innerWidth / style.spacing)))
    const particles = Array.from({ length: count }, () => ({
      x: Math.random() * window.innerWidth,
      y: Math.random() * window.innerHeight,
      vx: (Math.random() - 0.5) * style.speed,
      vy: (Math.random() - 0.5) * style.speed,
      radius: Math.random() * style.size + style.radius,
      opacity: Math.random() * (variant === 'console' ? 0.4 : 0.5) + style.alpha
    }))

    let width = 0
    let height = 0
    let frame = 0
    let last = 0
    const draw = (at: number) => {
      frame = 0
      if (document.hidden || reduced?.matches) return
      frame = requestAnimationFrame(draw)
      // Bound decorative work on high refresh displays. Motion uses elapsed
      // time, not frame count, so switching tabs never causes a jump.
      if (last && at - last < 1000 / 30 - 1) return
      const elapsed = last ? Math.min(at - last, 80) / 1000 : 0
      last = at
      const dark = document.documentElement.classList.contains('dark')
      const color = dark ? (variant === 'auth' ? '255,255,255' : '14,165,233') : '37,99,235'
      const lines = dark ? style.darkLine : style.lightLine
      const opacity = dark ? 1 : variant === 'auth' ? 1.25 : 1.4
      ctx.clearRect(0, 0, width, height)
      ctx.lineWidth = 0.5
      for (const p of particles) {
        p.x += p.vx * elapsed
        p.y += p.vy * elapsed
        if (p.x < 0 || p.x > width) p.vx *= -1
        if (p.y < 0 || p.y > height) p.vy *= -1
      }
      for (let i = 0; i < particles.length; i++) {
        const p = particles[i]
        for (let j = i + 1; j < particles.length; j++) {
          const q = particles[j]
          const dx = p.x - q.x
          const dy = p.y - q.y
          const d2 = dx * dx + dy * dy
          if (d2 >= style.distance * style.distance) continue
          ctx.beginPath()
          ctx.strokeStyle = `rgba(${color},${(1 - Math.sqrt(d2) / style.distance) * lines})`
          ctx.moveTo(p.x, p.y)
          ctx.lineTo(q.x, q.y)
          ctx.stroke()
        }
        ctx.beginPath()
        ctx.arc(p.x, p.y, p.radius, 0, Math.PI * 2)
        ctx.fillStyle = `rgba(${color},${p.opacity * opacity})`
        ctx.fill()
      }
    }

    const sync = () => {
      if (frame) cancelAnimationFrame(frame)
      frame = last = 0
      if (document.hidden) return
      if (reduced?.matches) {
        ctx.clearRect(0, 0, width, height)
        return
      }
      const dpr = Math.min(window.devicePixelRatio || 1, 1.5)
      const w = window.innerWidth
      const h = window.innerHeight
      if (width !== w || height !== h || canvas.width !== Math.floor(w * dpr)) {
        for (const p of particles) {
          if (width) p.x *= w / width
          if (height) p.y *= h / height
        }
        width = w
        height = h
        canvas.width = Math.floor(width * dpr)
        canvas.height = Math.floor(height * dpr)
        canvas.style.width = width + 'px'
        canvas.style.height = height + 'px'
        ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      }
      frame = requestAnimationFrame(draw)
    }

    document.addEventListener('visibilitychange', sync)
    window.addEventListener('resize', sync)
    reduced?.addEventListener?.('change', sync)
    dispose = () => {
      if (frame) cancelAnimationFrame(frame)
      document.removeEventListener('visibilitychange', sync)
      window.removeEventListener('resize', sync)
      reduced?.removeEventListener?.('change', sync)
    }
    sync()
  })

  onBeforeUnmount(() => dispose?.())
}
