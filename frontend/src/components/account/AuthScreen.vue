<template>
  <div
    class="account-ui ac-auth auth-fusion"
    :class="{ 'auth-register': register }"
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
          {{ register ? 'Один аккаунт.' : 'Вход.' }}<br />
          <span>{{ register ? 'Всё подключено.' : 'Без пароля.' }}</span>
        </h1>
        <p>
          Введите электронную почту — мы отправим одноразовый код для входа и
          управления подпиской.
        </p>
        <div class="ac-auth-art" aria-hidden="true">
          <svg viewBox="0 0 720 360" fill="none">
            <path
              class="auth-route"
              d="M-30 278C90 278 142 91 270 91s144 190 267 164 135-190 230-190"
            />
            <path
              class="auth-route-flow"
              d="M-30 278C90 278 142 91 270 91s144 190 267 164 135-190 230-190"
            />
            <circle class="auth-orbit-core" cx="365" cy="182" r="112" />
            <circle class="auth-orbit" cx="365" cy="182" r="82" />
            <ellipse
              class="auth-orbit auth-orbit-tilted"
              cx="365"
              cy="182"
              rx="44"
              ry="112"
              transform="rotate(48 365 182)"
            />
            <circle class="auth-orbit-center" cx="365" cy="182" r="15" />
            <circle class="auth-node" cx="92" cy="278" r="8" />
            <circle class="auth-node auth-node-alt" cx="610" cy="67" r="8" />
            <circle class="auth-node" cx="536" cy="253" r="7" />
          </svg>
        </div>
      </section>
      <section class="ac-auth-card" aria-labelledby="auth-title">
        <nav
          v-if="step === 'email'"
          class="ac-segment"
          aria-label="Вход или регистрация"
        >
          <router-link
            :to="{ path: '/login', query: route.query }"
            :class="{ selected: !register }"
            >Вход</router-link
          ><router-link
            :to="{ path: '/register', query: route.query }"
            :class="{ selected: register }"
            >Регистрация</router-link
          >
        </nav>
        <button v-else class="ac-text-button" :disabled="busy" @click="back">
          Изменить email
        </button>
        <div class="ac-auth-heading">
          <h2 id="auth-title">
            {{
              step === 'code'
                ? 'Проверьте почту'
                : register
                  ? 'Создайте аккаунт'
                  : 'С возвращением'
            }}
          </h2>
          <p v-if="step === 'email'">
            {{
              register
                ? 'Укажите email — отправим код для создания аккаунта.'
                : 'Введите email — отправим код для входа.'
            }}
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
            <label for="auth-email">Электронная почта</label
            ><input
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
            <label for="auth-code">Код из письма</label
            ><input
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
          <button
            class="ac-button ac-primary ac-full"
            type="submit"
            :disabled="busy || (step === 'code' && code.length !== 6)"
          >
            <AppIcon v-if="busy" name="spinner" class="ac-spin" />{{
              busy
                ? 'Подождите…'
                : step === 'email'
                  ? 'Получить код'
                  : register
                    ? 'Создать аккаунт'
                    : 'Войти в аккаунт'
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
const branding = useBranding()

import { ref, onMounted, onUnmounted, nextTick } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useUserAuth } from '@/composables/useUserAuth'
import SiteLink from '@/components/SiteLink.vue'
import BrandIdentity from '@/components/BrandIdentity.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import '@/assets/account.css'
import '@/assets/auth-fusion.css'
const props = defineProps({ register: Boolean })
const route = useRoute(),
  router = useRouter()
const { isLoggedIn, sendCode, verifyCode } = useUserAuth()
const step = ref('email'),
  email = ref(''),
  sentEmail = ref(''),
  code = ref(''),
  error = ref(''),
  busy = ref(false),
  remaining = ref(0)
const emailInput = ref(null),
  codeInput = ref(null)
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
const send = async (resend = false) => {
  if (busy.value || (resend && remaining.value > 0)) return
  const target = resend ? sentEmail.value : email.value.trim()
  if (!target) return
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
  document.title = `${props.register ? 'Регистрация' : 'Вход в аккаунт'} · ${branding.name}`
  if (isLoggedIn.value)
    router.replace({
      path: authDestination(route.query.order),
      query: route.query,
    })
  else email.value = localStorage.getItem('last_login_email') || ''
})
onUnmounted(() => {
  alive = false
  clearInterval(timer)
})
</script>
