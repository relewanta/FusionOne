<template>
  <div
    class="account-ui ac-auth auth-fusion"
    :class="{ 'auth-welcome': step === 'welcome' }"
  >
    <header class="ac-auth-header">
      <SiteLink site="landing" to="/" class="ac-brand"
        ><BrandIdentity :name="branding.name" /></SiteLink
      ><SiteLink site="landing" to="/" class="ac-text-button"
        >На главную</SiteLink
      >
    </header>
    <main class="ac-auth-main">
      <section class="ac-auth-story" aria-label="Вход в КАЛИТКА VPN">
        <h1>
          ПРИВЕТ,<br />
          ЭТО <span>КАЛИТКА!</span>
        </h1>
        <p>Пара секунд — и можно подключаться к свободному интернету.</p>
      </section>
      <section
        v-if="step === 'welcome'"
        class="auth-actions"
        aria-label="Способ входа"
      >
        <button
          class="ac-button ac-primary auth-choice"
          type="button"
          @click="openEmail"
        >
          Войти
        </button>
        <a
          v-if="telegramLoginUrl"
          class="ac-button ac-secondary auth-choice auth-telegram"
          :href="telegramLoginUrl"
          target="_blank"
          rel="noopener noreferrer"
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path
              d="M21.4 4.1 18.2 20c-.2 1.1-.8 1.3-1.6.8l-4.5-3.3-2.2 2.1c-.2.2-.4.4-.8.4l.3-4.6 8.3-7.5c.4-.3-.1-.5-.5-.2L7 14.2l-4.4-1.4c-1-.3-1-1 .2-1.5L19.9 4.7c.8-.3 1.6.2 1.5-.6Z"
            />
          </svg>
          Войти через Telegram
        </a>
        <button
          v-else
          class="ac-button ac-secondary auth-choice auth-telegram"
          type="button"
          :disabled="!preview"
          :aria-disabled="preview ? 'true' : undefined"
          :title="
            preview ? 'Внешний переход отключён в предпросмотре' : undefined
          "
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path
              d="M21.4 4.1 18.2 20c-.2 1.1-.8 1.3-1.6.8l-4.5-3.3-2.2 2.1c-.2.2-.4.4-.8.4l.3-4.6 8.3-7.5c.4-.3-.1-.5-.5-.2L7 14.2l-4.4-1.4c-1-.3-1-1 .2-1.5L19.9 4.7c.8-.3 1.6.2 1.5-.6Z"
            />
          </svg>
          Войти через Telegram
        </button>
      </section>
      <section v-else class="ac-auth-card" aria-labelledby="auth-title">
        <button
          class="ac-text-button auth-back"
          :disabled="busy"
          @click="step === 'code' ? backToEmail() : backToWelcome()"
        >
          ← {{ step === 'code' ? 'Изменить email' : 'Назад' }}
        </button>
        <div class="ac-auth-heading">
          <h2 id="auth-title">
            {{ step === 'code' ? 'Проверьте почту' : 'Войти по email' }}
          </h2>
          <p v-if="step === 'email'">
            Введите адрес — отправим одноразовый код для входа или создания
            аккаунта.
          </p>
          <p v-else>
            Код отправлен на<br /><strong class="ac-email">{{
              sentEmail
            }}</strong>
          </p>
        </div>
        <form
          @submit.prevent="step === 'email' ? send() : verify()"
          class="ac-stack"
          :aria-busy="busy"
        >
          <div v-if="step === 'email'" class="ac-field">
            <label for="auth-email">Электронная почта</label>
            <input
              id="auth-email"
              ref="emailInput"
              v-model="email"
              type="email"
              autocomplete="email"
              inputmode="email"
              placeholder="you@example.com"
              required
              :disabled="busy"
              :aria-invalid="!!error"
              :aria-describedby="error ? 'auth-error' : undefined"
            />
          </div>
          <div v-else class="ac-field">
            <label for="auth-code">Код из письма</label>
            <input
              id="auth-code"
              ref="codeInput"
              v-model="code"
              class="ac-code"
              type="text"
              inputmode="numeric"
              autocomplete="one-time-code"
              pattern="[0-9]{6}"
              maxlength="6"
              placeholder="000000"
              required
              :disabled="busy"
              :aria-invalid="!!error"
              aria-describedby="code-hint auth-error"
              @input="code = code.replace(/\D/g, '').slice(0, 6)"
            />
            <p id="code-hint" class="ac-note">
              Введите 6 цифр. Если письма нет, проверьте папку «Спам».
            </p>
          </div>
          <p id="auth-error" v-show="error" class="ac-error" role="alert">
            {{ error }}
          </p>
          <p v-if="previewStatus" class="ac-note" role="status">
            {{ previewStatus }}
          </p>
          <button
            class="ac-button ac-primary ac-full"
            type="submit"
            :disabled="busy || (step === 'code' && code.length !== 6)"
          >
            <AppIcon v-if="busy" name="spinner" class="ac-spin" />{{
              busy ? 'Подождите…' : step === 'email' ? 'Получить код' : 'Войти'
            }}
          </button>
        </form>
        <div v-if="step === 'code'" class="ac-resend">
          <button
            class="ac-text-button"
            :disabled="busy || remaining > 0"
            @click="send(true)"
          >
            {{
              remaining > 0
                ? `Новый код через ${remaining} с`
                : 'Отправить код ещё раз'
            }}
          </button>
        </div>
      </section>
    </main>
  </div>
</template>
<script setup>
import { authDestination } from '@/features/billing/model/orderReturn'
import { useBranding } from '@/composables/useBranding'
import { webApi } from '@/api'
const branding = useBranding()

import { ref, onMounted, onUnmounted, nextTick } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useUserAuth } from '@/composables/useUserAuth'
import SiteLink from '@/components/SiteLink.vue'
import BrandIdentity from '@/components/BrandIdentity.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import '@/assets/account.css'
import '@/assets/auth-fusion.css'
const props = defineProps({
  register: Boolean,
  preview: Boolean,
  previewStep: { type: String, default: 'welcome' },
})
const route = useRoute(),
  router = useRouter()
const { isLoggedIn, sendCode, verifyCode } = useUserAuth()
const step = ref('welcome'),
  email = ref(''),
  sentEmail = ref(''),
  code = ref(''),
  error = ref(''),
  busy = ref(false),
  remaining = ref(0)
const emailInput = ref(null),
  codeInput = ref(null)
const telegramLoginUrl = ref('')
const previewStatus = ref('')
let timer,
  deadline = 0,
  alive = true
const startTimer = () => {
  clearInterval(timer)
  deadline = Date.now() + 60000
  remaining.value = 60
  timer = setInterval(() => {
    remaining.value = Math.max(0, Math.ceil((deadline - Date.now()) / 1000))
    if (!remaining.value) clearInterval(timer)
  }, 1000)
}
const back = async () => {
  step.value = 'email'
  error.value = ''
  code.value = ''
  await nextTick()
  emailInput.value?.focus()
}
const openEmail = async () => {
  step.value = 'email'
  error.value = ''
  previewStatus.value = ''
  await nextTick()
  emailInput.value?.focus()
}
const backToEmail = back
const backToWelcome = () => {
  if (busy.value) return
  step.value = 'welcome'
  error.value = ''
}
const send = async (resend = false) => {
  if (busy.value || (resend && remaining.value > 0)) return
  const target = resend ? sentEmail.value : email.value.trim()
  if (!target) return
  if (props.preview) {
    sentEmail.value = target
    code.value = ''
    previewStatus.value = 'Демо: код не отправлялся.'
    step.value = 'code'
    return
  }
  busy.value = true
  error.value = ''
  try {
    await sendCode(target)
    if (!alive) return
    sentEmail.value = target
    email.value = target
    localStorage.setItem('last_login_email', target)
    code.value = ''
    step.value = 'code'
    startTimer()
  } catch (e) {
    error.value = e.message || 'Не удалось отправить код. Попробуйте ещё раз.'
  } finally {
    busy.value = false
    await nextTick()
    if (step.value === 'code') codeInput.value?.focus()
  }
}
const verify = async () => {
  if (busy.value || !/^\d{6}$/.test(code.value)) return
  if (props.preview) {
    previewStatus.value = 'Предпросмотр: авторизация не выполняется.'
    return
  }
  busy.value = true
  error.value = ''
  try {
    await verifyCode(sentEmail.value, code.value)
    if (alive)
      router.replace({
        path: authDestination(route.query.order),
        query: route.query,
      })
  } catch (e) {
    error.value =
      e.message || 'Код не подошёл. Проверьте письмо или запросите новый.'
  } finally {
    busy.value = false
    await nextTick()
    codeInput.value?.focus()
    codeInput.value?.select()
  }
}
onMounted(() => {
  if (props.preview) {
    email.value = 'demo@example.test'
    sentEmail.value = 'demo@example.test'
    step.value = props.previewStep
    return
  }
  document.title = `Вход · ${branding.name}`
  if (isLoggedIn.value)
    router.replace({
      path: authDestination(route.query.order),
      query: route.query,
    })
  else {
    email.value = localStorage.getItem('last_login_email') || ''
    webApi
      .getConfig()
      .then(({ data }) => {
        const supportUrl = data?.support_url
        if (
          typeof supportUrl === 'string' &&
          /^https:\/\/t\.me\/[A-Za-z0-9_]{5,32}$/.test(supportUrl)
        ) {
          telegramLoginUrl.value = `${supportUrl}?startapp`
        }
      })
      .catch(() => {})
  }
})
onUnmounted(() => {
  alive = false
  clearInterval(timer)
})
</script>
