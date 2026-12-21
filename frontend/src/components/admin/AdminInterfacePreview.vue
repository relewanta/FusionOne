<template>
  <AdminPage
    class="admin-interface-preview"
    title="Предпросмотр интерфейса"
    eyebrow="ИНТЕРФЕЙС"
    description="Просмотр экранов входа и онбординга на демонстрационных данных."
  >
    <template #actions>
      <div class="ip-toggle-group" role="group" aria-label="Тема предпросмотра">
        <button
          v-for="item in themes"
          :key="item.id"
          type="button"
          :aria-pressed="theme === item.id"
          @click="theme = item.id"
        >
          {{ item.label }}
        </button>
      </div>
    </template>

    <section
      class="ad-card ip-preview-card"
      aria-label="Настройки предпросмотра"
    >
      <label class="ip-screen-select">
        <span>Экран</span>
        <select v-model="screen">
          <optgroup label="Вход">
            <option value="welcome">Приветствие и вход</option>
            <option value="email">Ввод email</option>
            <option value="code">Ввод одноразового кода</option>
          </optgroup>
          <optgroup label="Документы и онбординг">
            <option value="documents">Принятие документов</option>
            <option value="onboarding-loading">Онбординг · загрузка</option>
            <option value="onboarding-consent">Онбординг · документы</option>
            <option value="onboarding-complete">Онбординг · завершение</option>
            <option value="onboarding-error">Онбординг · ошибка</option>
          </optgroup>
        </select>
      </label>
      <div class="ip-toggle-group" role="group" aria-label="Размер экрана">
        <button
          v-for="item in viewports"
          :key="item.id"
          type="button"
          :aria-pressed="viewport === item.id"
          @click="viewport = item.id"
        >
          {{ item.label }}
        </button>
      </div>
    </section>

    <p v-if="demoMessage" class="ip-demo-message" role="status">
      {{ demoMessage }}
    </p>
    <p class="ip-safety-note">
      Все действия локальны: коды не отправляются, согласия и аккаунты не
      сохраняются.
    </p>

    <section
      class="ip-stage"
      :class="[`is-${viewport}`, `theme-${theme}`]"
      :aria-label="`Предпросмотр: ${screenLabel}`"
    >
      <div class="ip-canvas">
        <AuthScreen
          v-if="authStep"
          :key="screen"
          preview
          :preview-step="authStep"
        />
        <ConsentScreen
          v-else-if="screen === 'documents'"
          :config="demoConfig"
          preview
          @accept="showMessage('Демо: согласие не сохранялось.')"
          @decline="showMessage('Демо: выход из аккаунта не выполнялся.')"
          @support="showMessage('Демо: поддержка не открывалась.')"
        />
        <OnboardingView
          v-else
          :key="screen"
          preview
          :preview-stage="onboardingStage"
          @preview-complete="completeOnboardingPreview"
          @preview-retry="retryOnboardingPreview"
          @preview-decline="
            showMessage('Демо: выход из аккаунта не выполнялся.')
          "
          @preview-support="showMessage('Демо: поддержка не открывалась.')"
        />
      </div>
    </section>
  </AdminPage>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import AdminPage from '@/components/admin/shared/AdminPage.vue'
import AuthScreen from '@/components/account/AuthScreen.vue'
import ConsentScreen from '@/components/account/ConsentScreen.vue'
import OnboardingView from '@/views/OnboardingView.vue'

const themes = [
  { id: 'light', label: 'Светлая' },
  { id: 'dark', label: 'Тёмная' },
]
const viewports = [
  { id: 'desktop', label: 'ПК' },
  { id: 'phone', label: 'Телефон' },
]
const screen = ref('welcome')
const viewport = ref('desktop')
const theme = ref('dark')
const demoMessage = ref('')
const priorTheme = ref(null)
const demoConfig = {
  documents_ready: true,
  legal_version: 'demo-preview',
  terms_url: '/documents/terms',
  rules_url: '/documents/rules',
  privacy_url: '/documents/privacy',
  trial_enabled: true,
  trial_ready: true,
  trial_days: 7,
  trial_bypass_gb: 0,
}
const authStep = computed(() =>
  ['welcome', 'email', 'code'].includes(screen.value) ? screen.value : '',
)
const onboardingStage = computed(() => {
  const stages = {
    'onboarding-loading': 'loading',
    'onboarding-consent': 'consent',
    'onboarding-complete': 'complete',
    'onboarding-error': 'error',
  }
  return stages[screen.value] || 'consent'
})
const screenLabel = computed(() => {
  const labels = {
    welcome: 'Приветствие и вход',
    email: 'Ввод email',
    code: 'Ввод одноразового кода',
    documents: 'Принятие документов',
    'onboarding-loading': 'Онбординг, загрузка',
    'onboarding-consent': 'Онбординг, документы',
    'onboarding-complete': 'Онбординг, завершение',
    'onboarding-error': 'Онбординг, ошибка',
  }
  return labels[screen.value]
})

function applyTheme(value) {
  document.documentElement.dataset.fusionTheme = value
}

function showMessage(message) {
  demoMessage.value = message
}

function completeOnboardingPreview() {
  screen.value = 'onboarding-complete'
  showMessage('Демо: согласие не сохранялось.')
}

function retryOnboardingPreview() {
  screen.value = 'onboarding-loading'
  showMessage('Демо: запрос не отправлялся.')
}

watch(theme, applyTheme)
watch([screen, viewport], () => {
  demoMessage.value = ''
})

onMounted(() => {
  priorTheme.value = document.documentElement.dataset.fusionTheme || ''
  applyTheme(theme.value)
})

onBeforeUnmount(() => {
  if (priorTheme.value) {
    document.documentElement.dataset.fusionTheme = priorTheme.value
  } else {
    delete document.documentElement.dataset.fusionTheme
  }
})
</script>

<style scoped>
.ip-preview-card {
  display: flex;
  align-items: end;
  justify-content: space-between;
  gap: 18px;
  margin-bottom: 12px;
}

.ip-screen-select {
  display: grid;
  width: min(100%, 380px);
  gap: 7px;
  color: var(--admin-kit-muted);
  font-size: 13px;
  font-weight: 600;
}

.ip-screen-select select {
  width: 100%;
  min-height: 44px;
  border: 1px solid var(--admin-kit-line);
  border-radius: 10px;
  padding: 0 12px;
  color: var(--admin-kit-text);
  background: #15161a;
}

.ip-toggle-group {
  display: inline-flex;
  flex: none;
  gap: 3px;
  padding: 3px;
  border: 1px solid var(--admin-kit-line-soft);
  border-radius: 11px;
  background: #111216;
}

.ip-toggle-group button {
  min-height: 36px;
  border: 0;
  border-radius: 8px;
  padding: 0 12px;
  color: var(--admin-kit-muted);
  background: transparent;
  font: inherit;
  font-size: 13px;
  font-weight: 600;
}

.ip-toggle-group button[aria-pressed='true'] {
  color: var(--admin-kit-text);
  background: var(--admin-kit-raised);
}

.ip-demo-message,
.ip-safety-note {
  margin: 0 0 10px;
  color: var(--admin-kit-muted);
  font-size: 13px;
}

.ip-demo-message {
  color: var(--admin-kit-success);
}

.ip-stage {
  display: flex;
  justify-content: center;
  min-height: 680px;
  overflow: auto;
  border: 1px solid var(--admin-kit-line);
  border-radius: 18px;
  padding: 12px;
  background: #101114;
}

.ip-stage.theme-light {
  background: #d7d8d5;
}

.ip-canvas {
  width: 100%;
  min-width: 0;
  overflow: auto;
  border-radius: 12px;
  background: #17191c;
}

.ip-stage.theme-light .ip-canvas {
  background: #efefec;
}

.ip-canvas :deep(.account-ui.auth-fusion),
.ip-canvas :deep(.onboarding-preview) {
  width: 100%;
  height: 640px;
  min-height: 640px !important;
}

.ip-canvas :deep(.ac-auth-main) {
  padding-top: clamp(32px, 7vh, 68px);
  padding-bottom: 28px;
}

.ip-stage.is-phone {
  align-items: flex-start;
  padding: 18px;
  background: #090a0c;
}

.ip-stage.is-phone .ip-canvas {
  width: min(390px, 100%);
  height: 680px;
  flex: 0 0 auto;
  border: 1px solid #44464b;
  border-radius: 26px;
  background: #17191c;
  box-shadow: 0 18px 50px #0005;
}

.ip-stage.is-phone.theme-light {
  background: #d7d8d5;
}

.ip-stage.is-phone.theme-light .ip-canvas {
  border-color: #b7b9b5;
  background: #efefec;
}

.ip-stage.is-phone .ip-canvas :deep(.ac-auth-header) {
  height: 60px;
}

.ip-stage.is-phone .ip-canvas :deep(.ac-auth-main) {
  padding-top: 40px;
}

.ip-stage.is-phone .ip-canvas :deep(.ac-auth-story h1) {
  font-size: clamp(39px, 10vw, 48px);
}

.ip-stage.is-phone .ip-canvas :deep(.consent-main) {
  width: 100%;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
  padding-inline: 16px;
}

.ip-stage.is-phone .ip-canvas :deep(.consent-art) {
  display: none;
}

.ip-stage.is-phone .ip-canvas :deep(.consent-card) {
  padding: 18px;
}

@media (max-width: 680px) {
  .ip-preview-card {
    align-items: stretch;
    flex-direction: column;
  }

  .ip-screen-select {
    width: 100%;
  }

  .ip-toggle-group {
    align-self: flex-start;
  }

  .ip-stage {
    min-height: 620px;
    padding: 7px;
  }

  .ip-stage.is-phone {
    padding: 8px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .ip-toggle-group button {
    transition: none;
  }
}
</style>
