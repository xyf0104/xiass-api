<template>
  <slot v-if="!isRootLayout" />

  <div v-else class="app-layout min-h-screen bg-[#cdd8df] text-gray-800 dark:bg-[#061720] dark:text-gray-200 transition-colors duration-300">
    <DarkVideoBackground blurred />

    <!-- 科技感粒子动画背景 -->
    <canvas ref="appCanvasRef" class="pointer-events-none fixed inset-0 h-full w-full"></canvas>
    <div class="pointer-events-none fixed inset-0">
      <div class="absolute -top-40 right-0 h-[400px] w-[400px] rounded-full bg-primary-500/[0.04] blur-[100px] dark:bg-primary-500/[0.04]"></div>
      <div class="absolute bottom-0 left-0 h-[300px] w-[300px] rounded-full bg-cyan-500/[0.03] blur-[80px] dark:bg-cyan-500/[0.03]"></div>
    </div>


    <!-- Sidebar -->
    <AppSidebar />

    <!-- Main Content Area -->
    <div
      class="relative min-h-screen transition-[margin-left] duration-200 ease-out motion-reduce:transition-none"
      :class="[sidebarCollapsed ? 'lg:ml-[72px]' : 'lg:ml-64']"
    >
      <!-- Header -->
      <AppHeader />

      <!-- Main Content -->
      <main class="p-4 md:p-6 lg:p-8">
        <slot />
      </main>
    </div>
  </div>
</template>

<script setup lang="ts">
import '@/styles/onboarding.css'
import { computed, inject, onMounted, provide, ref } from 'vue'
import { useBackgroundParticles } from '@/composables/useBackgroundParticles'
import { useAppStore } from '@/stores'
import { useAuthStore } from '@/stores/auth'
import { useOnboardingTour } from '@/composables/useOnboardingTour'
import { useOnboardingStore } from '@/stores/onboarding'
import DarkVideoBackground from '@/components/common/DarkVideoBackground.vue'
import AppSidebar from './AppSidebar.vue'
import AppHeader from './AppHeader.vue'

const APP_LAYOUT_CONTEXT = 'xiass-app-layout-context'
const hasParentLayout = inject<boolean>(APP_LAYOUT_CONTEXT, false)
const isRootLayout = !hasParentLayout

if (isRootLayout) {
  provide(APP_LAYOUT_CONTEXT, true)
}

const appStore = useAppStore()
const authStore = useAuthStore()
const sidebarCollapsed = computed(() => appStore.sidebarCollapsed)
const isAdmin = computed(() => authStore.user?.role === 'admin')

const { replayTour } = isRootLayout
  ? useOnboardingTour({
    storageKey: isAdmin.value ? 'admin_guide' : 'user_guide',
    autoStart: true
  })
  : { replayTour: () => undefined }

const onboardingStore = useOnboardingStore()

// ==================== Canvas 粒子动画 ====================

const appCanvasRef = ref<HTMLCanvasElement | null>(null)
if (isRootLayout) useBackgroundParticles(appCanvasRef, 'console')

onMounted(() => {
  if (isRootLayout) onboardingStore.setReplayCallback(replayTour)
})
defineExpose({ replayTour })
</script>
