<template>
  <div class="miniapp-root min-h-[100dvh] w-full font-sans flex flex-col">
    <div v-if="isLoading" class="m-page" style="padding-top: 50px">
      <ContentSkeleton label="Открываем ваш кабинет…" :rows="3" />
    </div>

    <div
      v-else-if="authError"
      class="flex-1 flex flex-col items-center justify-center p-6 text-center gap-4"
    >
      <div class="m-tile t-rose w-14 h-14 rounded-[20px]">
        <AppIcon name="alert" :size="28" />
      </div>
      <div>
        <h2 class="text-[17px] font-semibold text-white">
          Не удалось открыть приложение
        </h2>
        <p class="mt-1.5 text-[13px] leading-relaxed text-slate-400">
          {{ authError }}
        </p>
      </div>
      <button
        @click="openApp"
        class="m-btn-ghost h-11 px-5 rounded-xl text-[13px]"
      >
        Повторить
      </button>
    </div>

    <template v-else-if="isAuthenticated">
      <RouteProgress />
      <ContentSkeleton
        v-if="completingAccess"
        label="Открываем ваш кабинет…"
        :rows="3"
      />
      <div v-else-if="!loaded && error" class="m-page m-error" role="alert">
        {{ error }}<button @click="load">Повторить</button>
      </div>
      <ContentSkeleton
        v-else-if="!loaded"
        label="Открываем ваш кабинет…"
        :rows="3"
      />
      <div v-else-if="!config" class="m-page m-error" role="alert">
        Не удалось загрузить документы сервиса.<button @click="load">
          Повторить
        </button>
      </div>
      <ConsentScreen
        v-else-if="!profile?.user?.agreements_accepted && !closedTestReadOnly"
        :config="config"
        :busy="accepting"
        :error="consentError"
        @accept="confirmTerms"
        @decline="decline"
        @support="supportOpen = true"
      />
      <TrialActivation
        v-else-if="showTrialPreparation"
        fullscreen
        :status="trialPreparationStatus"
        @refresh="load"
        @support="supportOpen = true"
        @purchase="router.push('/billing')"
      />
      <template v-else>
        <p v-if="closedTestReadOnly" class="m-page text-sm" role="status">
          Закрытый TEST · доступен просмотр кабинета. Покупки и подключение VPN
          пока закрыты.
        </p>
        <div
          v-if="
            closedTestReadOnly &&
            ['/billing', '/support'].includes(route.path.replace(/\/+$/, ''))
          "
          class="m-page"
        >
          <p>Этот раздел пока недоступен в закрытом TEST.</p>
          <button class="m-btn-ghost" @click="router.push('/')">
            В кабинет
          </button>
        </div>
        <router-view v-else />
      </template>
      <UserSupportChat
        v-if="
          loaded &&
          !closedTestReadOnly &&
          (!profile?.user?.agreements_accepted || showTrialPreparation)
        "
        v-model="supportOpen"
        :user-id="String(profile?.user?.id || '')"
      />
    </template>
  </div>
</template>

<script setup>
import TrialActivation from '@/components/account/TrialActivation.vue'
import { useTrialPreparation } from '@/composables/useTrialPreparation'
import ConsentScreen from '@/components/account/ConsentScreen.vue'
import UserSupportChat from '@/components/support/UserSupportChat.vue'
import { computed, ref } from 'vue'
import { closedTestPreview } from './composables/closedTestPreview'
import { useTrialRefresh } from '@/composables/useTrialRefresh'
import { userAuthApi } from '@/api'
import ContentSkeleton from '@/components/feedback/ContentSkeleton.vue'
import RouteProgress from '@/components/feedback/RouteProgress.vue'
import AppIcon from './components/AppIcon.vue'
import { onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { detectPlatform } from './composables/useTelegram'
import { useTelegramAuth } from './composables/useTelegramAuth'
import { useFusionTheme } from '@/composables/useFusionTheme'

import { useMiniappData, resetMiniappData } from './composables/useMiniappData'
const {
  profile,
  config,
  loaded,
  error,
  accepting,
  consentError,
  acceptTerms,
  load,
  refreshConsent,
} = useMiniappData()
const closedTestReadOnly = computed(() =>
  closedTestPreview(config.value, profile.value),
)
const { preparing: trialPreparing, status: trialPreparationStatus } =
  useTrialPreparation(
    profile,
    () => Boolean(config.value) && config.value.r1_checkout !== true,
  )
const supportOpen = ref(false)
const completingAccess = ref(false)
const router = useRouter(),
  route = useRoute()
const showTrialPreparation = computed(
  () =>
    trialPreparing.value &&
    !(route.path === '/billing' && route.query.target !== 'bypass'),
)
const { isLoading, authError, isAuthenticated, authenticate } =
  useTelegramAuth()
const { refresh: refreshTheme } = useFusionTheme()
async function openApp() {
  await authenticate()
  if (isAuthenticated.value) await load()
}
async function confirmTerms() {
  completingAccess.value = true
  try {
    await acceptTerms()
    if (profile.value?.user?.agreements_accepted) {
      if (profile.value.trial_pending) await router.replace('/')
      else if (!profile.value.has_active_vpn) await router.replace('/billing')
    }
  } finally {
    completingAccess.value = false
  }
}
async function decline() {
  if (accepting.value) return
  accepting.value = true
  try {
    await userAuthApi.logout()
  } catch {
    accepting.value = false
    consentError.value = 'Не удалось завершить вход. Попробуйте снова.'
    return
  }
  resetMiniappData()
  isAuthenticated.value = false
  const tg = window.Telegram?.WebApp
  if (tg?.close) tg.close()
  else
    authError.value =
      'Вы не приняли условия. Для продолжения откройте приложение снова.'
}
useTrialRefresh(
  () => Boolean(isAuthenticated.value && profile.value?.trial_pending),
  load,
)
function refreshOnVisible() {
  if (!document.hidden && isAuthenticated.value) load()
}

function sessionExpired() {
  isAuthenticated.value = false
  authError.value =
    'Сессия закончилась. Закройте Mini App и откройте его заново в Telegram.'
}

// Корни вкладок: на них кнопка «Назад» Telegram не нужна.
const ROOT_PATHS = ['/', '/setup', '/support', '/account']

let backButtonHandler = null
let removeRouteHook

const syncBackButton = (path) => {
  const back = window.Telegram?.WebApp?.BackButton
  if (!back) return
  if (ROOT_PATHS.includes(path)) back.hide()
  else back.show()
}

onMounted(() => {
  const tg = window.Telegram?.WebApp

  if (tg) {
    tg.ready()
    tg.expand()
    document.documentElement.dataset.miniPlatform = detectPlatform()
    refreshTheme()

    if (tg.BackButton) {
      backButtonHandler = () => router.back()

      tg.BackButton.onClick(backButtonHandler)

      removeRouteHook = router.afterEach((to) => syncBackButton(to.path))
      router
        .isReady()
        .then(() => syncBackButton(router.currentRoute.value.path))
    }
  }

  window.addEventListener('fusion:session-expired', sessionExpired)
  window.addEventListener('fusion:consent-required', refreshConsent)
  document.addEventListener('visibilitychange', refreshOnVisible)
  openApp()
})

onUnmounted(() => {
  const tg = window.Telegram?.WebApp
  window.removeEventListener('fusion:session-expired', sessionExpired)
  window.removeEventListener('fusion:consent-required', refreshConsent)
  document.removeEventListener('visibilitychange', refreshOnVisible)
  removeRouteHook?.()

  if (tg?.BackButton && backButtonHandler) {
    tg.BackButton.offClick?.(backButtonHandler)
  }
})
</script>
