<template>
  <div
    class="admin-shell"
    :class="{ 'ad-conversation-mobile': tab === 'support' && selectedTicket }"
    :style="supportViewport"
  >
    <a v-if="isLoggedIn && sessionReady" href="#admin-workspace" class="ad-skip"
      >Перейти к содержимому</a
    >
    <section v-if="!isLoggedIn" class="ad-login">
      <div class="ad-login-card">
        <div class="ad-brand-icon">
          <AdminIcon name="shield-check" :size="26" />
        </div>
        <span class="ad-eyebrow">ПАНЕЛЬ УПРАВЛЕНИЯ</span>
        <h1>{{ secondFactor ? 'Подтвердите вход' : 'Вход в команду' }}</h1>
        <p>
          {{
            secondFactor
              ? 'Введите шестизначный код из приложения 2FA.'
              : 'Управление сервисом, клиентами и поддержкой.'
          }}
        </p>
        <form @submit.prevent="handleLogin" class="ad-stack">
          <template v-if="!secondFactor">
            <BaseInput
              v-model="loginForm.login"
              label="Логин"
              required
              autocomplete="username"
              :disabled="loginLoading"
            />
            <BaseInput
              v-model="loginForm.password"
              type="password"
              label="Пароль"
              required
              autocomplete="current-password"
              :disabled="loginLoading"
            />
          </template>
          <template v-else>
            <p class="ad-login-account">{{ loginForm.login }}</p>
            <BaseInput
              v-model="loginForm.code"
              label="Код из приложения 2FA"
              inputmode="numeric"
              autocomplete="one-time-code"
              :maxlength="6"
              pattern="[0-9]{6}"
              required
              :disabled="loginLoading"
            />
          </template>
          <p v-if="loginError" class="ad-inline-error" role="alert">
            {{ loginError }}
          </p>
          <button
            type="submit"
            class="ad-button ad-primary"
            :disabled="loginLoading"
          >
            {{
              loginLoading
                ? 'Проверяем…'
                : secondFactor
                  ? 'Подтвердить'
                  : 'Войти'
            }}
          </button>
          <button
            v-if="secondFactor"
            type="button"
            class="ad-button ad-secondary"
            :disabled="loginLoading"
            @click="resetLogin"
          >
            Другой аккаунт
          </button>
        </form>
        <p class="ad-caption">Доступ предоставляется сотрудникам проекта.</p>
      </div>
    </section>
    <template v-else>
      <aside class="ad-sidebar">
        <div class="ad-brand">
          <span class="ad-brand-icon"
            ><AdminIcon name="shield-check" :size="23"
          /></span>
          <div>
            <strong>{{ brandName }}</strong><small>Управление сервисом</small>
          </div>
        </div>
        <button
          type="button"
          class="ad-search-trigger"
          @click="commandPaletteOpen = true"
          :disabled="!sessionReady"
        >
          <AdminIcon name="search" :size="18" /><span
            >Найти клиента или раздел</span
          ><kbd>⌘ K</kbd>
        </button>
        <nav aria-label="Главная навигация" class="ad-navigation">
          <section v-for="group in navGroups" :key="group.id">
            <h2>{{ group.label }}</h2>
            <button
              v-for="item in group.items"
              :key="item.id"
              type="button"
              :aria-current="tab === item.id ? 'page' : undefined"
              @click="switchTab(item.id)"
            >
              <AdminIcon :name="item.icon" :size="19" /><span>{{
                item.fullName
              }}</span
              ><span
                v-if="item.id === 'support' && openTicketsCount"
                class="ad-nav-count"
                >{{ openTicketsCount }}</span
              ><span
                v-if="item.id === 'payments' && paymentTaskCountLabel"
                class="ad-nav-count"
                aria-label="Неразрешённые платёжные задачи"
                >{{ paymentTaskCountLabel }}</span
              >
            </button>
          </section>
        </nav>
        <div class="ad-sidebar-footer">
          <div class="ad-avatar">
            {{ name?.charAt(0).toUpperCase() || 'А' }}
          </div>
          <div>
            <strong>{{ name || 'Сотрудник' }}</strong><small>{{
              role === 'admin' ? 'Администратор' : 'Оператор поддержки'
            }}</small>
          </div>
          <button
            type="button"
            class="ad-icon-button"
            aria-label="Выйти"
            @click="handleLogout"
            :disabled="logoutBusy"
          >
            <AdminIcon name="logout" :size="19" />
          </button>
        </div>
      </aside>
      <div class="ad-workspace">
        <header class="ad-topbar">
          <div class="ad-actions">
            <button
              type="button"
              class="ad-icon-button ad-mobile-only ad-menu-toggle"
              aria-label="Открыть меню"
              :aria-expanded="mobileMenuOpen"
              :class="{ 'is-open': mobileMenuOpen }"
              @click="mobileMenuOpen = true"
            >
              <span
                class="ad-burger-line ad-burger-line-top"
                aria-hidden="true"
              ></span>
              <span
                class="ad-burger-line ad-burger-line-middle"
                aria-hidden="true"
              ></span>
              <span
                class="ad-burger-line ad-burger-line-bottom"
                aria-hidden="true"
              ></span></button
            ><span class="ad-breadcrumb"
              ><span class="ad-breadcrumb-root">Панель</span> <span>/</span>
              <strong>{{ currentTabName }}</strong></span
            >
          </div>
          <div class="ad-actions">
            <button
              type="button"
              class="ad-icon-button"
              aria-label="Быстрый поиск"
              @click="commandPaletteOpen = true"
              :disabled="!sessionReady"
            >
              <AdminIcon name="search" :size="20" />
            </button>
            <button
              v-if="hasUnreadSupport && tab !== 'support'"
              type="button"
              class="ad-button ad-secondary ad-unread"
              :aria-label="`Непрочитанных сообщений: ${unreadCount}`"
              :title="`Непрочитанных сообщений: ${unreadCount}`"
              @click="switchTab('support')"
            >
              <AdminIcon name="chat" :size="19" />
              <span class="ad-unread-label">Новое обращение</span>
              <span class="ad-unread-count">{{
                unreadCount > 99 ? '99+' : unreadCount
              }}</span>
            </button>
            <span class="ad-role">
              <AdminIcon name="shield-check" :size="15" />{{
                role === 'admin' ? 'Администратор' : 'Оператор'
              }}
            </span>
          </div>
        </header>
        <p v-if="logoutError" class="ad-banner ad-banner-error" role="alert">
          {{ logoutError }}
        </p>
        <p v-if="sessionReady && initialSetup" class="ad-banner" role="status">
          Первоначальная настройка администратора. Продажи и пользовательский
          доступ закрыты.
        </p>
        <main
          id="admin-workspace"
          tabindex="-1"
          :aria-label="currentTabName"
          :class="{ 'ad-support-workspace': tab === 'support' }"
        >
          <AdminState
            v-if="!sessionReady"
            :loading="!sessionError"
            :error="!!sessionError"
            :title="
              sessionError ? 'Не удалось проверить сеанс' : 'Проверяем доступ…'
            "
            :description="sessionError"
            :retry="!!sessionError"
            @retry="checkSession"
          />
          <AdminState
            v-else-if="screenError"
            error
            title="Раздел не удалось открыть"
            description="Повторите загрузку раздела. Перед повтором действия проверьте, применилось ли оно."
            retry
            @retry="retryScreen"
          />
          <Suspense v-else
            ><component
              :is="currentTabComponent"
              :key="tab + screenKey"
              :selected-user-from-global="userToOpen"
              @clear-global-user="userToOpen = null" /><template #fallback
              ><AdminState loading title="Открываем раздел…" /></template
          ></Suspense>
        </main>
      </div>
      <CommandPalette
        v-model="commandPaletteOpen"
        :nav-items="visibleNavItems"
        @select-tab="switchTab"
        @select-user="handleSelectUserFromSearch"
      />
      <Teleport to="body"
        ><Transition name="ad-menu"
          ><div
            v-if="mobileMenuOpen"
            ref="mobileDialog"
            class="ad-mobile-overlay"
            role="dialog"
            aria-modal="true"
            aria-label="Навигация по админке"
            tabindex="-1"
            @click.self="mobileMenuOpen = false"
          >
            <aside class="ad-mobile-panel">
              <div class="ad-between">
                <div class="ad-brand">
                  <span class="ad-brand-icon"
                    ><AdminIcon name="shield-check" :size="22" /></span
                  ><strong>{{ brandName }}</strong>
                </div>
                <button
                  type="button"
                  class="ad-icon-button"
                  aria-label="Закрыть меню"
                  @click="mobileMenuOpen = false"
                >
                  <AdminIcon name="x" :size="20" />
                </button>
              </div>
              <nav aria-label="Мобильная навигация" class="ad-navigation">
                <section v-for="group in navGroups" :key="group.id">
                  <h2>{{ group.label }}</h2>
                  <button
                    v-for="item in group.items"
                    :key="item.id"
                    type="button"
                    :aria-current="tab === item.id ? 'page' : undefined"
                    @click="selectMobileTab(item.id)"
                  >
                    <AdminIcon :name="item.icon" :size="20" /><span>{{
                      item.fullName
                    }}</span
                    ><span
                      v-if="item.id === 'support' && openTicketsCount"
                      class="ad-nav-count"
                      aria-label="Открытые обращения поддержки"
                      >{{ openTicketsCount }}</span
                    ><span
                      v-if="item.id === 'payments' && paymentTaskCountLabel"
                      class="ad-nav-count"
                      aria-label="Неразрешённые платёжные задачи"
                      >{{ paymentTaskCountLabel }}</span
                    >
                  </button>
                </section>
              </nav>
              <div class="ad-mobile-footer">
                <strong>{{ name }}</strong><span>{{
                  role === 'admin' ? 'Администратор' : 'Оператор поддержки'
                }}</span
                ><button
                  type="button"
                  class="ad-button ad-danger"
                  @click="handleLogout"
                  :disabled="logoutBusy"
                >
                  Выйти
                </button>
              </div>
            </aside>
          </div></Transition
        ></Teleport
      >
    </template>
  </div>
</template>
<script setup>
import {
  ref,
  nextTick,
  computed,
  defineAsyncComponent,
  markRaw,
  onMounted,
  onBeforeUnmount,
  watch,
  onErrorCaptured,
} from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuth } from '@/composables/useAuth'
import { useSupport } from '@/composables/useSupport'
import { useOverlay } from '@/composables/useOverlay'
import api, { adminSettingsApi, webApi } from '@/api'
import BaseInput from '@/components/ui/BaseInput.vue'
import CommandPalette from '@/components/ui/CommandPalette.vue'
import AdminIcon from '@/components/admin/shared/AdminIcon.vue'
import {
  isT072RefundQuery,
  paymentNeedsAttention,
  refundNeedsAttention,
} from '@/components/admin/ownerOperationsModel.mjs'
import {
  paymentCaseNotices,
  paymentCasePage,
} from '@/components/admin/paymentCaseNoticeModel.mjs'
import AdminState from '@/components/admin/shared/AdminState.vue'
import '@/assets/admin-design-system.css'
import '@/assets/admin.css'
import { useSupportViewport } from '@/composables/useSupportViewport'
const supportViewport = useSupportViewport()
const paymentTaskCount = ref(0)
const paymentTaskCountHasMore = ref(false)
const paymentTaskCountLabel = computed(() =>
  paymentTaskCount.value
    ? `${paymentTaskCount.value}${paymentTaskCountHasMore.value ? '+' : ''}`
    : '',
)
let paymentTaskCountTimer,
  paymentTaskCountLoading = false,
  paymentTaskCountRefreshPending = false
const { isLoggedIn, role, name, initialSetup, login, logout, validateSession } =
    useAuth(),
  route = useRoute(),
  router = useRouter()
const {
  selectedTicket,
  openTicketsCount,
  hasUnreadSupport,
  unreadCount,
  setAdminTab,
  startGlobalPolling,
  stopGlobalPolling,
  resetSupport,
} = useSupport()
const definitions = [
  {
    id: 'stats',
    fullName: 'Дашборд',
    description: 'Показатели сервиса',
    icon: 'grid',
    group: 'work',
    roles: ['admin'],
    component: () => import('@/components/admin/AdminStats.vue'),
  },
  {
    id: 'payments',
    fullName: 'Платежи',
    description: 'Покупки и спорные операции',
    icon: 'credit-card',
    group: 'work',
    roles: ['admin'],
    component: () => import('@/components/admin/AdminPayments.vue'),
  },
  {
    id: 'users',
    fullName: 'Клиенты',
    description: 'Подписки, устройства и история',
    icon: 'users',
    group: 'work',
    roles: ['admin', 'moderator'],
    component: () => import('@/components/admin/AdminUsers.vue'),
  },
  {
    id: 'support',
    fullName: 'Поддержка',
    description: 'Обращения и ответы',
    icon: 'headset',
    group: 'work',
    roles: ['admin', 'moderator'],
    component: () => import('@/components/admin/AdminSupport.vue'),
  },
  {
    id: 'tariffs',
    fullName: 'Тарифы',
    description: 'Подписки и обходной трафик',
    icon: 'tag',
    group: 'sales',
    roles: ['admin'],
    component: () => import('@/components/admin/AdminTariffs.vue'),
  },
  {
    id: 'marketing',
    fullName: 'Маркетинг',
    description: 'Промокоды и рассылки',
    icon: 'megaphone',
    group: 'sales',
    roles: ['admin'],
    component: () => import('@/components/admin/AdminPromos.vue'),
  },
  {
    id: 'automations',
    fullName: 'Автоматизация',
    description: 'Автоматические бонусы клиентам',
    icon: 'robot',
    group: 'sales',
    roles: ['admin'],
    component: () => import('@/components/admin/AdminAutomations.vue'),
  },
  {
    id: 'notifications',
    fullName: 'Уведомления',
    description: 'Сценарии, доставка и продления',
    icon: 'bell',
    group: 'sales',
    roles: ['admin'],
    component: () => import('@/components/admin/AdminNotifications.vue'),
  },
  {
    id: 'settings',
    fullName: 'Настройки',
    description: 'Регистрация, интеграции и контент',
    icon: 'settings',
    group: 'system',
    roles: ['admin'],
    component: () => import('@/components/admin/AdminSettings.vue'),
  },
  {
    id: 'interface-preview',
    fullName: 'Предпросмотр интерфейса',
    description: 'Экраны входа и онбординга',
    icon: 'eye',
    group: 'system',
    roles: ['admin'],
    component: () => import('@/components/admin/AdminInterfacePreview.vue'),
  },
  {
    id: 'team',
    fullName: 'Команда',
    description: 'Сотрудники и права доступа',
    icon: 'shield-check',
    group: 'system',
    roles: ['admin'],
    component: () => import('@/components/admin/AdminTeam.vue'),
  },
].map((item) => ({
  ...item,
  component: markRaw(
    defineAsyncComponent({ loader: item.component, timeout: 20000 }),
  ),
}))
const supportChannel = ref('web'),
  brandName = ref('Калитка VPN'),
  sessionReady = ref(false),
  sessionError = ref(''),
  screenError = ref(''),
  screenKey = ref(0)
const secondFactor = ref(false)
const loginForm = ref({ login: '', password: '', code: '' }),
  loginLoading = ref(false),
  loginError = ref(''),
  logoutBusy = ref(false),
  logoutError = ref('')
const mobileMenuOpen = ref(false),
  mobileDialog = ref(null),
  commandPaletteOpen = ref(false),
  userToOpen = ref(null)

function adminBrandName(value) {
  const name = String(value || '').trim()
  return /^remnawave(?:\s+fusion)?$/i.test(name) ? 'КАЛИТКА VPN' : name
}
useOverlay(
  () => mobileMenuOpen.value,
  mobileDialog,
  () => {
    mobileMenuOpen.value = false
  },
)
const visibleNavItems = computed(() =>
  definitions.filter(
    (i) =>
      i.roles.includes(role.value) &&
      (!initialSetup.value || i.id === 'settings') &&
      !(i.id === 'support' && supportChannel.value === 'telegram'),
  ),
)
async function loadPaymentTaskCount() {
  if (!sessionReady.value || role.value !== 'admin') return
  if (paymentTaskCountLoading) {
    paymentTaskCountRefreshPending = true
    return
  }
  paymentTaskCountLoading = true
  try {
    const [operationsResponse, casesResponse] = await Promise.all([
      api.get('/admin/operations', { params: { limit: 100 } }),
      api.get('/admin/payment-cases'),
    ])
    const operations = operationsResponse.data
    const casesPage = paymentCasePage(casesResponse)
    if (operations?.schema_version !== 1) return
    const count =
      (operations.orders || []).filter(paymentNeedsAttention).length +
      (operations.refunds || []).filter(refundNeedsAttention).length +
      paymentCaseNotices({ items: casesPage.items }).length
    paymentTaskCount.value = count
    paymentTaskCountHasMore.value =
      Boolean(casesPage.next_cursor) ||
      (operations.orders || []).length >= 100 ||
      (operations.refunds || []).length >= 100
  } catch {
    // Keep the last known badge when a background refresh fails.
  } finally {
    paymentTaskCountLoading = false
    if (paymentTaskCountRefreshPending) {
      paymentTaskCountRefreshPending = false
      queueMicrotask(loadPaymentTaskCount)
    }
  }
}
function startPaymentTaskCountPolling() {
  clearInterval(paymentTaskCountTimer)
  loadPaymentTaskCount()
  paymentTaskCountTimer = setInterval(loadPaymentTaskCount, 30000)
}
function stopPaymentTaskCountPolling() {
  clearInterval(paymentTaskCountTimer)
  paymentTaskCountTimer = undefined
  paymentTaskCount.value = 0
  paymentTaskCountHasMore.value = false
}
function refreshPaymentTaskCount() {
  loadPaymentTaskCount()
}
const t072RefundOnly = computed(() => isT072RefundQuery(route.query))
const navGroups = computed(() =>
  [
    { id: 'work', label: 'Рабочее пространство' },
    { id: 'sales', label: 'Продажи и рост' },
    { id: 'system', label: 'Управление' },
  ]
    .map((g) => ({
      ...g,
      items: visibleNavItems.value.filter((i) => i.group === g.id),
    }))
    .filter((g) => g.items.length),
)
const tab = computed(() => {
  const requested = route.query.tab
  if (visibleNavItems.value.some((i) => i.id === requested)) return requested
  return (
    (role.value === 'moderator' && supportChannel.value !== 'telegram'
      ? 'support'
      : visibleNavItems.value[0]?.id) || 'stats'
  )
})
const currentTabName = computed(
  () =>
    (t072RefundOnly.value
      ? 'TEST-возврат'
      : visibleNavItems.value.find((i) => i.id === tab.value)?.fullName) ||
    'Дашборд',
)
const initialSecurityComponent = markRaw(
  defineAsyncComponent(() => import('@/components/admin/AdminSecurity.vue')),
)
const t072RefundComponent = markRaw(
  defineAsyncComponent(
    () => import('@/components/admin/T072RefundOwnerOperations.vue'),
  ),
)
const currentTabComponent = computed(() =>
  t072RefundOnly.value
    ? t072RefundComponent
    : initialSetup.value
      ? initialSecurityComponent
      : visibleNavItems.value.find((i) => i.id === tab.value)?.component,
)
function retryScreen() {
  screenError.value = ''
  screenKey.value++
}
function selectMobileTab(id) {
  switchTab(id)
  mobileMenuOpen.value = false
}
async function switchTab(id) {
  if (!sessionReady.value || !visibleNavItems.value.some((i) => i.id === id))
    return false
  const failure = await router.replace({ query: { ...route.query, tab: id } })
  return !failure
}
async function normalizeLegacyAdminTab() {
  if (isT072RefundQuery(route.query)) return
  const legacy = route.query.tab
  const target =
    legacy === 'operations'
      ? {
          tab: 'settings',
          section: 'maintenance',
          ops: route.query.ops || 'overview',
        }
      : legacy === 'audit'
        ? { tab: 'settings', section: 'security', security_view: 'history' }
        : legacy === 'security'
          ? { tab: 'settings', section: 'security', security_view: 'account' }
          : null
  if (target) await router.replace({ query: { ...route.query, ...target } })
}
async function handleSelectUserFromSearch(user) {
  if (await switchTab('users')) userToOpen.value = user
}
async function checkSession() {
  if (!isLoggedIn.value) return
  sessionError.value = ''
  sessionReady.value = false
  try {
    await validateSession()
    sessionReady.value = true
    await normalizeLegacyAdminTab()
    if (initialSetup.value) {
      stopGlobalPolling()
      return
    }
    startGlobalPolling()
    startPaymentTaskCountPolling()
    try {
      const { data } = await adminSettingsApi.getSettings()
      supportChannel.value = data.support_channel || 'web'
    } catch {}
  } catch (e) {
    sessionError.value =
      e.message || 'Не удалось проверить доступ. Повторите попытку.'
  }
}
async function handleLogin() {
  if (loginLoading.value) return
  loginLoading.value = true
  loginError.value = ''
  try {
    const result = await login(loginForm.value)
    if (result.mfa_required) {
      secondFactor.value = true
      loginForm.value.code = ''
      return
    }
    secondFactor.value = false
    loginForm.value.password = ''
    loginForm.value.code = ''
    await checkSession()
  } catch (e) {
    loginError.value = e.message
    if (secondFactor.value) {
      loginForm.value.code = ''
    }
  } finally {
    loginLoading.value = false
    if (secondFactor.value) {
      await nextTick()
      document
        .querySelector('.ad-login input[autocomplete="one-time-code"]')
        ?.focus()
    }
  }
}
function resetLogin() {
  secondFactor.value = false
  loginForm.value = { login: '', password: '', code: '' }
  loginError.value = ''
  nextTick(() =>
    document.querySelector('.ad-login input[autocomplete="username"]')?.focus(),
  )
}
async function handleLogout() {
  if (logoutBusy.value) return
  logoutBusy.value = true
  logoutError.value = ''
  try {
    await logout()
    resetSupport()
    sessionReady.value = false
    mobileMenuOpen.value = false
    commandPaletteOpen.value = false
  } catch {
    logoutError.value =
      'Не удалось завершить сеанс. Проверьте связь и нажмите «Выйти» ещё раз.'
  } finally {
    logoutBusy.value = false
  }
}
function settingsSaved(e) {
  if (e.detail?.app_name) brandName.value = adminBrandName(e.detail.app_name)
  if (e.detail?.support_channel) supportChannel.value = e.detail.support_channel
}
function handleKey(e) {
  if (
    isLoggedIn.value &&
    sessionReady.value &&
    (e.metaKey || e.ctrlKey) &&
    e.key.toLowerCase() === 'k'
  ) {
    if (document.getElementById('app')?.inert && !commandPaletteOpen.value)
      return
    e.preventDefault()
    commandPaletteOpen.value = !commandPaletteOpen.value
  }
}
watch(
  tab,
  () => {
    setAdminTab(tab.value)
    screenError.value = ''
    document.querySelector('main')?.scrollTo(0, 0)
  },
  { immediate: true },
)
watch(isLoggedIn, (value) => {
  if (!value) {
    sessionReady.value = false
    stopGlobalPolling()
    stopPaymentTaskCountPolling()
    resetSupport()
    mobileMenuOpen.value = false
    commandPaletteOpen.value = false
  }
})
onErrorCaptured((error) => {
  console.error('[admin] Screen error', error)
  screenError.value = 'Ошибка раздела'
  return false
})
onMounted(() => {
  document.body.classList.add('admin-context')
  window.addEventListener('keydown', handleKey)
  window.addEventListener('admin:settings-saved', settingsSaved)
  window.addEventListener('admin:operations-updated', refreshPaymentTaskCount)
  checkSession()
  webApi
    .getConfig()
    .then(({ data }) => {
      if (data?.app_name) brandName.value = adminBrandName(data.app_name)
    })
    .catch(() => {})
})
onBeforeUnmount(() => {
  document.body.classList.remove('admin-context')
  window.removeEventListener('keydown', handleKey)
  window.removeEventListener('admin:settings-saved', settingsSaved)
  window.removeEventListener(
    'admin:operations-updated',
    refreshPaymentTaskCount,
  )
  stopGlobalPolling()
  stopPaymentTaskCountPolling()
})
</script>
<style scoped>
.ad-login-account {
  color: var(--ad-muted);
  overflow-wrap: anywhere;
}
.ad-menu-enter-active,
.ad-menu-leave-active {
  transition: opacity 0.28s cubic-bezier(0.2, 0.7, 0.2, 1);
}
.ad-menu-enter-active aside,
.ad-menu-leave-active aside {
  transition: transform 0.32s cubic-bezier(0.22, 0.75, 0.18, 1);
  will-change: transform;
}
.ad-menu-enter-from,
.ad-menu-leave-to {
  opacity: 0;
}
.ad-menu-enter-from aside,
.ad-menu-leave-to aside {
  transform: translateX(-100%);
}
</style>
