<template>
  <div class="auth-layout relative grid min-h-screen overflow-hidden bg-[#cdd8df] text-gray-900 transition-colors duration-500 dark:bg-[#061720] dark:text-white lg:grid-cols-2">
    <DarkVideoBackground blurred />

    <!-- Canvas for particle background -->
    <canvas ref="canvasRef" class="absolute inset-0 w-full h-full pointer-events-none z-0"></canvas>

    <!-- Left side: Branding and Interactive Characters -->
    <div class="relative z-10 hidden flex-col justify-between bg-transparent p-12 text-gray-900 dark:text-white lg:flex">
      <!-- Logo/Brand (Top Left) -->
      <div class="relative z-20">
        <div class="flex cursor-pointer items-center gap-3 text-lg font-semibold" @click="$router.push('/')">
          <img
            :src="isDark ? '/brand/xiass-mark-dark.png' : '/brand/xiass-mark-light.png'"
            alt="XIASS API"
            class="h-10 w-10 object-contain"
          />
          <span>{{ siteName }}</span>
        </div>
      </div>

      <div class="relative z-20 flex items-end justify-center h-[500px]">
        <AuthCharacters v-if="showCharacters" />
      </div>
    </div>

    <!-- Right side: Content Area (Login/Register Form) -->
    <div class="relative z-10 flex w-full items-center justify-center bg-transparent p-8">
      <button
        type="button"
        class="auth-theme-toggle absolute right-6 top-6 flex h-10 w-10 items-center justify-center rounded-xl border border-white/20 bg-white/20 text-gray-800 shadow-lg backdrop-blur-xl transition-colors hover:bg-white/35 dark:text-white"
        :title="isDark ? '切换到浅色模式' : '切换到深色模式'"
        @click="handleThemeToggle"
      >
        <Icon :name="isDark ? 'sun' : 'moon'" size="md" />
      </button>
      <div class="auth-card w-full max-w-[420px] rounded-3xl border border-white/10 bg-white/5 p-8 shadow-2xl backdrop-blur-xl">
        <slot />
        
        <!-- 底部链接 -->
        <div class="mt-4 text-center text-sm">
          <slot name="footer" />
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
/**
 * 登录页布局 — 赛博朋克科技感
 * 特色：Canvas 粒子连线动画 + 毛玻璃登录卡片 + 渐变发光品牌文字
 */
import { onMounted, onUnmounted, ref } from 'vue'
import { useBackgroundParticles } from '@/composables/useBackgroundParticles'
import { useAppStore } from '@/stores'
import DarkVideoBackground from '@/components/common/DarkVideoBackground.vue'
import AuthCharacters from '@/components/auth/AuthCharacters.vue'
import Icon from '@/components/icons/Icon.vue'
import { getCurrentTheme, toggleTheme } from '@/utils/theme'

const appStore = useAppStore()
const siteName = ref(appStore.siteName || 'XIASS API')
const isDark = ref(getCurrentTheme() === 'dark')

function handleThemeToggle() {
  isDark.value = toggleTheme() === 'dark'
}

// ==================== Canvas 粒子动画 ====================

const canvasRef = ref<HTMLCanvasElement | null>(null)
useBackgroundParticles(canvasRef, 'auth')

const desktop = window.matchMedia?.('(min-width: 1024px)')
const showCharacters = ref(desktop?.matches ?? true)
function syncCharacters() {
  showCharacters.value = desktop?.matches ?? true
}

onMounted(() => {
  desktop?.addEventListener?.('change', syncCharacters)
  void appStore.fetchPublicSettings().then(() => {
    siteName.value = appStore.siteName || 'XIASS API'
  })
})

onUnmounted(() => desktop?.removeEventListener?.('change', syncCharacters))
</script>

<style scoped>
/* Remove the gradient glow and border animations to match the clean design */
</style>
