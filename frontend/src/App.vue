<template>
  <RouteProgress />
  <router-view v-slot="{ Component }"><Transition name="route-page"><component :is="Component" /></Transition></router-view>
  <PwaRuntime />

  <!-- Global Toast Container: идеально отцентрован на мобилках и с правильным отступом от кнопок навигации -->
  <div 
    aria-live="polite" 
    class="fixed z-[300] flex flex-col gap-2.5 pointer-events-none left-1/2 -translate-x-1/2 sm:left-auto sm:translate-x-0 sm:right-6 bottom-[calc(env(safe-area-inset-bottom,0px)+1.5rem)] sm:bottom-6 w-[calc(100vw-2rem)] sm:w-auto sm:max-w-sm items-center sm:items-end"
  >
    <TransitionGroup name="toast">
      <div 
        v-for="toast in toasts" 
        :key="toast.id"
        class="pointer-events-auto flex items-center gap-3 bg-[#18181B]/95 backdrop-blur-md p-3.5 pr-4 rounded-2xl w-full sm:w-[340px] border shadow-2xl transition-all duration-300"
        :class="toast.isErr ? 'border-rose-500/30 text-rose-200' : 'border-cyan-500/30 text-slate-200'"
        role="alert"
      >
        <div class="w-8 h-8 rounded-xl bg-white/[0.04] border border-white/[0.08] flex items-center justify-center shrink-0">
          <AppIcon :name="toast.isErr ? 'alert' : 'check'" :size="18" :class="toast.isErr ? 'text-rose-400' : 'text-cyan-400'" />
        </div>
        <span class="text-sm font-medium leading-snug flex-1 text-left">{{ toast.msg }}</span>
        <button aria-label="Закрыть" class="text-slate-400 hover:text-white transition-colors p-1" @click="removeToast(toast.id)">
          <AppIcon name="x" :size="14" />
        </button>
      </div>
    </TransitionGroup>
  </div>
</template>

<script setup>
import { onMounted, onUnmounted } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import RouteProgress from '@/components/feedback/RouteProgress.vue'
import PwaRuntime from '@/components/pwa/PwaRuntime.vue'
import { useToast } from '@/composables/useToast'
import { useFusionTheme } from '@/composables/useFusionTheme'
import '@/assets/pwa.css'

const { toasts, removeToast } = useToast()
useFusionTheme()

// --- Theme Management ---
const updateTheme = (isDark) => {
  if (isDark) document.documentElement.classList.add('dark')
  else document.documentElement.classList.remove('dark')
}

let mediaQuery = null
const handleThemeChange = (e) => updateTheme(e.matches)

onMounted(() => {
  mediaQuery = window.matchMedia('(prefers-color-scheme: dark)')
  updateTheme(mediaQuery.matches)
  mediaQuery.addEventListener('change', handleThemeChange)
})

onUnmounted(() => {
  if (mediaQuery) {
    mediaQuery.removeEventListener('change', handleThemeChange)
  }
})
</script>

<style scoped>
.route-page-enter-active{transition:opacity 180ms ease}
.route-page-enter-from{opacity:.55}
@media(prefers-reduced-motion:reduce){.route-page-enter-active{transition:none}}

.toast-enter-active,
.toast-leave-active {
  transition: all 0.3s cubic-bezier(0.16, 1, 0.3, 1);
}
.toast-enter-from {
  opacity: 0;
  transform: translateY(24px) scale(0.95);
}
.toast-leave-to {
  opacity: 0;
  transform: scale(0.95);
}
</style>
