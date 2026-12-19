<template>
  <div class="m-page m-stack account-page">
    <header>
      <h1 class="m-title">Профиль</h1>
    </header>

    <div v-if="!loaded && !error" class="flex flex-col gap-3">
      <div
        class="h-[92px] rounded-[24px] bg-white/[0.025] border border-white/[0.06] skeleton-shimmer"
      ></div>
      <div
        class="h-[200px] rounded-[24px] bg-white/[0.025] border border-white/[0.06] skeleton-shimmer"
      ></div>
    </div>

    <div
      v-else-if="!loaded && error"
      class="m-card p-6 rounded-[24px] text-center flex flex-col items-center gap-3"
    >
      <div class="m-tile t-rose w-12 h-12 rounded-2xl">
        <AppIcon name="alert" :size="22" />
      </div>
      <p class="text-[13px] text-slate-400">{{ error }}</p>
      <button @click="load" class="m-btn-ghost h-10 px-5 rounded-xl text-xs">
        Повторить
      </button>
    </div>

    <div v-else class="flex flex-col gap-4">
      <router-link
        to="/devices"
        class="m-card rounded-2xl p-5 flex items-center gap-3"
      >
        <AppIcon name="devices" />
        <span>Мои устройства</span>
      </router-link>
      <!-- Пользователь -->
      <section class="rounded-[24px] m-card p-4 flex items-center gap-4">
        <div
          class="w-14 h-14 rounded-full bg-[#5B8CFF]/15 border border-[#5B8CFF]/25 text-[#8FB0FF] flex items-center justify-center text-[22px] font-bold uppercase shrink-0"
        >
          {{ avatarLetter }}
        </div>
        <div class="min-w-0 flex-1">
          <div class="text-[17px] font-bold text-white truncate">
            {{ displayName }}
          </div>
          <div class="mt-0.5 text-[13px] font-mono text-slate-400 truncate">
            id: {{ displayId }}
          </div>
        </div>
        <button
          @click="copy(displayId, 'ID скопирован')"
          class="icon-btn"
          aria-label="Скопировать ID"
        >
          <AppIcon name="copy" />
        </button>
      </section>

      <!-- Ссылка на подписку -->
      <section v-if="user.subscription_url" class="rounded-[24px] m-card p-4">
        <span class="m-label">Ссылка на подписку</span>
        <label
          v-if="linkApps.length > 1"
          class="block mt-3 text-[13px] text-slate-400"
          >Приложение
          <span class="account-select mt-2"
            ><select
              v-model="linkAppId"
              class="field"
              aria-label="Приложение для ссылки подписки"
            >
              <option v-for="app in linkApps" :key="app.id" :value="app.id">
                {{ app.name }}
              </option></select
            ><AppIcon name="chevron-down" :size="18" aria-hidden="true"
          /></span>
        </label>
        <div class="mt-2.5 flex items-center gap-2">
          <div
            class="min-w-0 flex-1 rounded-xl bg-[var(--m-surface-2)] border border-white/[0.07] px-3.5 py-3 font-mono text-[13px] text-slate-400 truncate select-all"
          >
            {{ profileLink?.copy_url || 'Ссылка пока недоступна' }}
          </div>
          <button
            :disabled="!profileLink?.copy_url"
            @click="copy(profileLink.copy_url, 'Ссылка скопирована')"
            class="icon-btn !w-11 !h-11"
            aria-label="Скопировать ссылку"
          >
            <AppIcon name="copy" />
          </button>
        </div>
        <p
          v-if="profileLink?.encrypted"
          class="mt-3 text-[13px] text-slate-400"
        >
          Для {{ linkApp?.name }}. Добавьте ссылку из буфера обмена.
        </p>
        <p
          v-if="profileLink?.error"
          class="mt-3 text-[13px] text-slate-400"
          role="status"
        >
          {{ profileLink.error }}
        </p>
      </section>

      <NotificationPreferences :user-id="String(user.id || '')" />
      <AccountTools :user-id="String(user.id || '')" @changed="load" />
      <!-- Настройки профиля -->
      <section class="rounded-[24px] m-card overflow-hidden">
        <h2 class="m-label px-5 pt-4 pb-1">Настройки профиля</h2>

        <!-- Email -->
        <button
          @click="user.email ? null : openEmailSheet()"
          class="row"
          :class="user.email ? 'cursor-default' : ''"
        >
          <span class="row-icon"><AppIcon name="mail" :size="19" /></span>
          <span class="row-copy">
            <strong>Email</strong>
            <small class="truncate">{{
              user.email || 'Привяжите, чтобы входить и с других устройств'
            }}</small>
          </span>
          <span
            v-if="user.email"
            class="px-2 py-1 rounded-md bg-emerald-400/10 text-[13px] font-bold text-emerald-300 shrink-0"
            >Привязан</span
          >
          <span
            v-else
            class="px-3 py-1.5 rounded-lg bg-[#5B8CFF]/15 text-[13px] font-bold text-[#8FB0FF] shrink-0"
            >Привязать</span
          >
        </button>

        <!-- Публичные юридические документы -->
        <a
          v-for="doc in legalDocuments"
          :key="doc.kind"
          :href="doc.href"
          target="_blank"
          rel="noopener noreferrer"
          @click.prevent="openExternal(doc.href)"
          class="row"
        >
          <span class="row-icon"><AppIcon name="file-text" :size="19" /></span>
          <span class="row-copy">
            <strong>{{ doc.label }}</strong>
            <small>Откроется на сайте сервиса</small>
          </span>
        </a>

        <!-- Поддержка -->
        <button @click="router.push('/support')" class="row">
          <span class="row-icon"><AppIcon name="message" :size="19" /></span>
          <span class="row-copy">
            <strong>Связаться с поддержкой</strong>
            <small>Решение проблем онлайн</small>
          </span>
        </button>
      </section>
    </div>

    <!-- Шторка: привязка email -->
    <BottomSheet
      v-model="emailSheet"
      :title="sheetTitle"
      :subtitle="sheetSubtitle"
    >
      <form
        v-if="emailStep === 'email'"
        @submit.prevent="sendCode"
        class="flex flex-col gap-3"
      >
        <input
          v-model="email"
          aria-label="Email"
          type="email"
          inputmode="email"
          autocomplete="email"
          placeholder="name@example.com"
          class="field"
          :disabled="emailBusy"
        />
        <p v-if="emailError" class="text-[13px] text-rose-400">
          {{ emailError }}
        </p>
        <button
          type="submit"
          :disabled="!emailValid || emailBusy"
          class="m-btn-primary h-[52px] w-full rounded-2xl text-[15px]"
        >
          <AppIcon v-if="emailBusy" name="spinner" :size="20" class="m-spin" />
          <template v-else>Получить код</template>
        </button>
      </form>

      <form
        v-else-if="emailStep === 'code'"
        @submit.prevent="verifyCode"
        class="flex flex-col gap-3"
      >
        <input
          v-model="code"
          aria-label="Код подтверждения"
          type="text"
          inputmode="numeric"
          autocomplete="one-time-code"
          maxlength="6"
          placeholder="••••••"
          class="field text-center font-mono text-[24px] tracking-[0.4em]"
          :disabled="emailBusy"
          @input="code = code.replace(/\D/g, '')"
        />
        <p v-if="emailError" class="text-[13px] text-rose-400 text-center">
          {{ emailError }}
        </p>
        <button
          type="submit"
          :disabled="code.length !== 6 || emailBusy"
          class="m-btn-primary h-[52px] w-full rounded-2xl text-[15px]"
        >
          <AppIcon v-if="emailBusy" name="spinner" :size="20" class="m-spin" />
          <template v-else>Подтвердить</template>
        </button>
        <button
          type="button"
          @click="backToEmail"
          class="h-10 text-[13px] font-semibold text-slate-400 active:opacity-70"
        >
          Изменить email
        </button>
      </form>

      <div v-else class="flex flex-col items-center text-center gap-4 py-2">
        <HeroRing icon="check" tone="emerald" :size="112" />
        <p class="text-[14px] leading-relaxed text-slate-300">
          {{ emailDone }}
        </p>
        <button
          @click="emailSheet = false"
          class="m-btn-light h-[52px] w-full rounded-2xl text-[15px]"
        >
          Готово
        </button>
      </div>
    </BottomSheet>
  </div>
</template>

<script setup>
import AccountTools from '@/components/account/AccountTools.vue'
import NotificationPreferences from '@/components/account/NotificationPreferences.vue'
import AppIcon from '../components/AppIcon.vue'
import { ref, computed, onMounted, watch } from 'vue'
import { subscriptionLink } from '@/utils/subscriptionLinks'
import { useRouter } from 'vue-router'
import { userApi } from '@/api'
import BottomSheet from '../components/BottomSheet.vue'
import HeroRing from '../components/HeroRing.vue'
import { useMiniappData } from '../composables/useMiniappData'
import {
  telegramUser,
  copyText,
  haptic,
  notify,
  openExternal,
} from '../composables/useTelegram'

const router = useRouter()
const { config, loaded, error, user, vpnApps, load } = useMiniappData()
const linkApps = computed(() =>
  vpnApps.value.length ? vpnApps.value : [{ id: 'happ', name: 'Happ' }],
)
const linkAppId = ref('')
watch(
  linkApps,
  (apps) => {
    if (!apps.some((a) => a.id === linkAppId.value))
      linkAppId.value = apps[0]?.id || ''
  },
  { immediate: true },
)
const linkApp = computed(
  () =>
    linkApps.value.find((a) => a.id === linkAppId.value) || linkApps.value[0],
)
const profileLink = computed(() => subscriptionLink(user.value, linkApp.value))

const tgUser = telegramUser()
const displayName = computed(() => {
  const full = [tgUser?.first_name, tgUser?.last_name].filter(Boolean).join(' ')
  return full || user.value.tg_username || 'Пользователь'
})
const displayId = computed(() =>
  String(tgUser?.id || user.value.id?.slice(0, 8) || '—'),
)
const avatarLetter = computed(() => displayName.value[0] || 'U')

const copy = async (text, okMessage) => {
  if (await copyText(text)) {
    haptic('success')
    notify(okMessage)
  } else {
    notify('Не удалось скопировать')
  }
}

// ---- Документы ----
const documents = computed(() =>
  [
    { label: 'Оферта', url: config.value?.terms_url },
    { label: 'Политика конфиденциальности', url: config.value?.privacy_url },
    { label: 'Правила сервиса', url: config.value?.rules_url },
  ].filter((d) => d.url),
)
const legalDocuments = computed(() => {
  const landing =
    String(config.value?.landing_url || '').replace(/\/$/, '') ||
    window.location.origin
  return documents.value.flatMap((d) => {
    const match =
      /^\/api\/public\/legal\/[a-f0-9]{64}\/(terms|rules|privacy)$/.exec(
        d.url || '',
      )
    return match
      ? [
          {
            kind: match[1],
            label: d.label,
            href: `${landing}/documents/${match[1]}`,
          },
        ]
      : []
  })
})

// ---- Привязка email ----
const emailSheet = ref(false)
const emailStep = ref('email') // email → code → done
const email = ref('')
const code = ref('')
const emailBusy = ref(false)
const emailError = ref('')
const emailDone = ref('')

const emailValid = computed(() => /^\S+@\S+\.\S+$/.test(email.value.trim()))

const sheetTitle = computed(
  () =>
    ({ email: 'Привязка email', code: 'Введите код', done: 'Email привязан' })[
      emailStep.value
    ],
)
const sheetSubtitle = computed(
  () =>
    ({
      email: 'Мы отправим на него код подтверждения',
      code: `Код отправлен на ${email.value.trim()}`,
      done: '',
    })[emailStep.value],
)

const openEmailSheet = () => {
  emailStep.value = 'email'
  email.value = ''
  code.value = ''
  emailError.value = ''
  emailSheet.value = true
}

const backToEmail = () => {
  emailStep.value = 'email'
  code.value = ''
  emailError.value = ''
}

const sendCode = async () => {
  if (!emailValid.value || emailBusy.value) return
  emailBusy.value = true
  emailError.value = ''
  try {
    await userApi.sendEmailLinkCode(email.value.trim())
    emailStep.value = 'code'
  } catch (e) {
    emailError.value = e.message || 'Не удалось отправить код'
    haptic('error')
  } finally {
    emailBusy.value = false
  }
}

const verifyCode = async () => {
  if (code.value.length !== 6 || emailBusy.value) return
  emailBusy.value = true
  emailError.value = ''
  try {
    const res = await userApi.verifyEmailLink(email.value.trim(), code.value)
    emailDone.value =
      res.data?.message || 'Email успешно привязан к вашему аккаунту.'
    emailStep.value = 'done'
    haptic('success')
    await load()
  } catch (e) {
    emailError.value = e.message || 'Не удалось подтвердить код'
    haptic('error')
  } finally {
    emailBusy.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.account-page > header {
  margin: 5px 0 7px;
}

.animate-fade-in {
  animation: fadeIn 0.28s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}
@keyframes fadeIn {
  from {
    opacity: 0;
    transform: translateY(6px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

.icon-btn {
  width: 44px;
  height: 44px;
  border-radius: 14px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  background: var(--m-surface-2);
  border: 1px solid var(--m-line);
  color: #cbd0dc;
  transition: transform 0.2s var(--m-ease);
}
.icon-btn:active {
  transform: scale(0.93);
}

.row {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 14px 20px;
  text-align: left;
  transition: background 0.15s ease;
}
.row:active {
  background: rgba(255, 255, 255, 0.03);
}
.row + .row {
  border-top: 1px solid rgba(255, 255, 255, 0.05);
}
.row-icon {
  width: 40px;
  height: 40px;
  border-radius: 12px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  background: var(--m-surface-2);
  border: 1px solid var(--m-line);
  color: #9bc7e9;
}
.row-copy {
  min-width: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
}
.row-copy strong {
  font-size: 14px;
  font-weight: 700;
  color: var(--m-text);
}
.row-copy small.truncate {
  white-space: normal;
  overflow-wrap: anywhere;
}
.row-copy small {
  margin-top: 2px;
  font-size: 13px;
  color: var(--m-muted);
}

.field {
  width: 100%;
  height: 56px;
  border-radius: 16px;
  padding: 0 16px;
  background: var(--m-surface-2);
  border: 1px solid var(--m-line-strong);
  color: var(--m-text);
  font-size: 16px;
  outline: none;
  transition: border-color 0.2s ease;
}
.account-select {
  position: relative;
  display: block;
  min-width: 0;
}
.account-select select {
  appearance: none;
  -webkit-appearance: none;
  padding-right: 48px;
  cursor: pointer;
}
.account-select > svg {
  position: absolute;
  right: 16px;
  top: 50%;
  transform: translateY(-50%);
  pointer-events: none;
  color: var(--m-muted);
}
.account-select option {
  background: #202630;
  color: #f5f7ff;
}
.field:focus {
  border-color: rgba(91, 140, 255, 0.7);
}
.field::placeholder {
  color: #475569;
}
</style>
