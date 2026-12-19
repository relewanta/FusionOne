<template>
  <div class="mx-auto w-full max-w-[600px] px-4 pt-4 pb-6 flex flex-col gap-4">
    <header>
      <h1 class="m-title">Выберите устройство</h1>
      <p class="m-sub">
        Покажем шаги подключения для вашей системы. На другом устройстве откройте этот же бот в Telegram.
      </p>
    </header>

    <div class="grid grid-cols-2 gap-3">
      <button
        v-for="p in platforms"
        :key="p.key"
        @click="open(p)"
        class="rounded-[24px] m-card m-card-press p-5 text-left min-h-[152px] flex flex-col justify-between"
      >
        <div class="m-tile w-11 h-11 rounded-[14px]" :class="TONES[p.key]">
          <AppIcon :name="p.icon" :size="22" />
        </div>
        <div>
          <span class="block text-[13px] text-slate-400">Инструкция</span>
          <span class="mt-0.5 flex items-center justify-between gap-2 text-[16px] font-bold text-white">
            для {{ p.label }}
          </span>
        </div>
      </button>
    </div>
  </div>
</template>

<script setup>
import AppIcon from '../components/AppIcon.vue'
import { PLATFORMS, openExternal } from '../composables/useTelegram'
import { useRouter } from 'vue-router'
import { DOCS_URLS } from '../config/docs'

const router = useRouter()
const TONES = { ios: 't-slate', android: 't-emerald', macos: 't-violet', windows: 't-blue' }
const platforms = [PLATFORMS.ios, PLATFORMS.android, PLATFORMS.macos, PLATFORMS.windows]

const open = (p) => {
  const url = DOCS_URLS[p.key]
  if (!url) return router.push({ path: '/setup', query: { platform: p.key } })
  openExternal(url)
}
</script>
