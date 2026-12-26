<template>
  <div class="theme-video-background pointer-events-none fixed inset-0" aria-hidden="true">
    <img
      v-if="!isDark || activePoster === 'light'"
      ref="lightPosterRef"
      decoding="async"
      class="theme-video-background__media theme-video-background__poster theme-video-background__media--light"
      :class="[
        { 'theme-video-background__media--active': activePoster === 'light' },
        { 'theme-video-background__media--blurred': blurred }
      ]"
      :src="lightPoster"
      alt=""
      @load="handlePosterSettled('light')"
      @error="handlePosterSettled('light')"
    />
    <video
      v-if="!isDark && motionAllowed && activePoster === 'light'"
      ref="lightVideoRef"
      class="theme-video-background__media theme-video-background__video theme-video-background__media--light"
      :class="[
        { 'theme-video-background__media--active': !isDark && !lightLoopFading },
        { 'theme-video-background__media--blurred': blurred }
      ]"
      :src="lightSrc"
      :poster="lightPoster"
      muted
      playsinline
      preload="metadata"
      @timeupdate="handleTimeUpdate('light')"
      @ended="handleEnded('light')"
    ></video>
    <img
      v-if="isDark || activePoster === 'dark'"
      ref="darkPosterRef"
      decoding="async"
      class="theme-video-background__media theme-video-background__poster theme-video-background__media--dark"
      :class="[
        { 'theme-video-background__media--active': activePoster === 'dark' },
        { 'theme-video-background__media--blurred': blurred }
      ]"
      :src="darkPoster"
      alt=""
      @load="handlePosterSettled('dark')"
      @error="handlePosterSettled('dark')"
    />
    <video
      v-if="isDark && motionAllowed && activePoster === 'dark'"
      ref="darkVideoRef"
      class="theme-video-background__media theme-video-background__video theme-video-background__media--dark"
      :class="[
        { 'theme-video-background__media--active': isDark && !darkLoopFading },
        { 'theme-video-background__media--blurred': blurred }
      ]"
      :src="darkSrc"
      :poster="darkPoster"
      muted
      playsinline
      preload="metadata"
      @timeupdate="handleTimeUpdate('dark')"
      @ended="handleEnded('dark')"
    ></video>
  </div>
</template>

<script setup lang="ts">
import { nextTick, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { notifyThemeBackgroundReady } from '@/utils/theme'

type ThemeVideo = 'light' | 'dark'

const props = withDefaults(defineProps<{
  blurred?: boolean
  darkSrc?: string
  lightSrc?: string
  darkPoster?: string
  lightPoster?: string
  darkPlaybackRate?: number
  lightPlaybackRate?: number
  loopCrossfadeSeconds?: number
  forceTheme?: ThemeVideo
}>(), {
  blurred: false,
  darkSrc: '/media/xiass-dark-bokeh.mp4',
  lightSrc: '/media/xiass-light-water.mp4',
  darkPoster: '/media/xiass-dark-bokeh-poster.png',
  lightPoster: '/media/xiass-light-water-poster.png',
  darkPlaybackRate: 0.72,
  lightPlaybackRate: 0.42,
  loopCrossfadeSeconds: 1.15,
  forceTheme: undefined
})

const darkVideoRef = ref<HTMLVideoElement | null>(null)
const lightVideoRef = ref<HTMLVideoElement | null>(null)
const darkPosterRef = ref<HTMLImageElement | null>(null)
const lightPosterRef = ref<HTMLImageElement | null>(null)
const darkLoopFading = ref(false)
const lightLoopFading = ref(false)
const isDark = ref(props.forceTheme ? props.forceTheme === 'dark' : document.documentElement.classList.contains('dark'))
const reducedMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)')
const connection = (navigator as Navigator & { connection?: EventTarget & { saveData?: boolean } }).connection
const motionAllowed = ref(false)
const resetInProgress: Record<ThemeVideo, boolean> = { light: false, dark: false }
// Keep the previous poster until the next one settles. Only then start the
// much larger video, so it never competes with its own placeholder.
const activePoster = ref<ThemeVideo | null>(null)
let themeObserver: MutationObserver | null = null
let unmounted = false

function videoFor(theme: ThemeVideo): HTMLVideoElement | null {
  return theme === 'dark' ? darkVideoRef.value : lightVideoRef.value
}

function posterFor(theme: ThemeVideo): HTMLImageElement | null {
  return theme === 'dark' ? darkPosterRef.value : lightPosterRef.value
}

function playbackRateFor(theme: ThemeVideo): number {
  return theme === 'dark' ? props.darkPlaybackRate : props.lightPlaybackRate
}

function themeIsVisible(theme: ThemeVideo): boolean {
  return theme === 'dark' ? isDark.value : !isDark.value
}

function handlePosterSettled(theme: ThemeVideo) {
  if (unmounted || !themeIsVisible(theme)) return
  activePoster.value = theme
  notifyThemeBackgroundReady(theme)
  syncPlayback()
}

function notifyIfActivePosterSettled() {
  const theme: ThemeVideo = isDark.value ? 'dark' : 'light'
  if (posterFor(theme)?.complete) handlePosterSettled(theme)
}

function setLoopFading(theme: ThemeVideo, fading: boolean) {
  if (theme === 'dark') {
    darkLoopFading.value = fading
  } else {
    lightLoopFading.value = fading
  }
}

function configurePlaybackRate(video: HTMLVideoElement | null, playbackRate: number) {
  if (!video) return
  video.defaultPlaybackRate = playbackRate
  video.playbackRate = playbackRate
}

function wait(milliseconds: number): Promise<void> {
  return new Promise((resolve) => window.setTimeout(resolve, milliseconds))
}

function waitForFirstFrame(video: HTMLVideoElement): Promise<void> {
  return new Promise((resolve) => {
    let settled = false
    const finish = () => {
      if (settled) return
      settled = true
      resolve()
    }
    window.setTimeout(finish, 300)
    if (typeof video.requestVideoFrameCallback === 'function') {
      video.requestVideoFrameCallback(() => finish())
      return
    }
    window.requestAnimationFrame(() => window.requestAnimationFrame(finish))
  })
}

async function resetLoop(theme: ThemeVideo) {
  if (resetInProgress[theme]) return
  const video = videoFor(theme)
  if (!video) return

  resetInProgress[theme] = true
  setLoopFading(theme, true)
  await wait(950)
  if (unmounted || video !== videoFor(theme)) return

  video.pause()
  video.currentTime = 0
  configurePlaybackRate(video, playbackRateFor(theme))

  try {
    if (themeIsVisible(theme) && !document.hidden && motionAllowed.value) {
      await video.play()
      await waitForFirstFrame(video)
    }
  } catch {
    // The poster remains visible when autoplay is temporarily unavailable.
  } finally {
    if (!unmounted && video === videoFor(theme)) {
      setLoopFading(theme, false)
      resetInProgress[theme] = false
    }
  }
}

function handleTimeUpdate(theme: ThemeVideo) {
  if (!themeIsVisible(theme) || resetInProgress[theme]) return
  const video = videoFor(theme)
  if (!video || !Number.isFinite(video.duration) || video.duration <= 0) return

  const mediaTimeBeforeEnd = playbackRateFor(theme) * props.loopCrossfadeSeconds
  if (video.duration - video.currentTime <= mediaTimeBeforeEnd) {
    void resetLoop(theme)
  }
}

function handleEnded(theme: ThemeVideo) {
  if (themeIsVisible(theme)) void resetLoop(theme)
}

function syncPlayback() {
  const active: ThemeVideo = isDark.value ? 'dark' : 'light'
  const allowed = !reducedMotion?.matches && !connection?.saveData
  const video = videoFor(active)
  if (!allowed) {
    releaseVideo(video)
    motionAllowed.value = false
    resetInProgress[active] = false
    setLoopFading(active, false)
    return
  }
  if (document.hidden) {
    video?.pause()
    return
  }
  motionAllowed.value = true
  void nextTick(() => {
    if (unmounted || document.hidden || !motionAllowed.value || !themeIsVisible(active)) return
    const current = videoFor(active)
    configurePlaybackRate(current, playbackRateFor(active))
    if (current?.paused && !resetInProgress[active]) void current.play().catch(() => undefined)
  })
}

function syncTheme() {
  const dark = props.forceTheme ? props.forceTheme === 'dark' : document.documentElement.classList.contains('dark')
  if (isDark.value === dark) return
  const old = isDark.value ? 'dark' : 'light'
  releaseVideo(videoFor(old))
  resetInProgress[old] = false
  setLoopFading(old, false)
  isDark.value = dark
  void nextTick(notifyIfActivePosterSettled)
}

function releaseVideo(video: HTMLVideoElement | null) {
  if (!video) return
  video.pause()
  video.removeAttribute('src')
  video.load()
}

watch(() => props.forceTheme, syncTheme)

onMounted(() => {
  notifyIfActivePosterSettled()
  syncPlayback()
  document.addEventListener('visibilitychange', syncPlayback)
  reducedMotion?.addEventListener?.('change', syncPlayback)
  connection?.addEventListener?.('change', syncPlayback)
  themeObserver = new MutationObserver(syncTheme)
  themeObserver.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ['class']
  })
})

onBeforeUnmount(() => {
  unmounted = true
  document.removeEventListener('visibilitychange', syncPlayback)
  reducedMotion?.removeEventListener?.('change', syncPlayback)
  connection?.removeEventListener?.('change', syncPlayback)
  themeObserver?.disconnect()
  releaseVideo(darkVideoRef.value)
  releaseVideo(lightVideoRef.value)
})
</script>

<style scoped>
.theme-video-background {
  background: #cdd8df;
  transition: background-color 520ms ease;
}

:global(.dark) .theme-video-background {
  background: #061720;
}

.theme-video-background__media {
  position: absolute;
  inset: 0;
  height: 100%;
  width: 100%;
  object-fit: cover;
  opacity: 0;
  transform: scale(1.03);
  transform-origin: center;
  transition: opacity 520ms ease, filter 520ms ease;
}

.theme-video-background__poster {
  /* The previous poster is unmounted in the same frame as the new one. */
  transition: filter 520ms ease;
}

.theme-video-background__video {
  transition: opacity 900ms ease-in-out, filter 520ms ease;
  will-change: opacity;
}

.theme-video-background__media--active {
  opacity: 1;
}

.theme-video-background__media--light {
  filter: grayscale(1) brightness(0.7) contrast(3.4) blur(2px);
  mix-blend-mode: screen;
}

.theme-video-background__media--light.theme-video-background__media--active {
  opacity: 0.72;
}

.theme-video-background__media--blurred {
	/* Avoid a full-screen GPU blur on every frame; the darkened media still
	 * keeps text legible while scrolling the console smoothly. */
	filter: brightness(0.72) saturate(0.92);
	transform: scale(1.035);
}

.theme-video-background__media--light.theme-video-background__media--blurred {
	filter: grayscale(1) brightness(0.68) contrast(3.2);
	mix-blend-mode: screen;
}

.theme-video-background__media--light.theme-video-background__media--blurred.theme-video-background__media--active {
  opacity: 0.65;
}
</style>
