<template>
  <div class="account-entry">
    <div
      v-if="
        trialPreparing && (section !== 'billing' || purchaseTarget === 'bypass')
      "
      class="account-ui account-fusion"
    >
      <TrialActivation
        fullscreen
        :status="trialPreparationStatus"
        @refresh="loadData"
        @support="openSupportChat"
        @purchase="renewSubscription"
      />
    </div>
    <div
      v-else
      class="account-ui ac-app account-fusion"
      :class="{ 'miniapp-account': props.miniapp }"
    >
      <a class="ac-skip" href="#account-main">К содержимому</a>
      <aside class="ac-sidebar">
        <SiteLink
          site="user"
          :to="'/dashboard?section=overview'"
          class="ac-brand"
          ><span class="ac-brand-mark"
            ><img
              :src="branding.logoUrl"
              :alt="branding.name"
              class="ac-brand-image"
              @error="branding.logoFailed = true"
              v-if="!branding.logoFailed" /><AppIcon
              v-else
              name="shield-check"
              :size="23" /></span
          >{{ branding.name }}</SiteLink
        >
        <p class="ac-nav-caption">Личный кабинет</p>
        <nav class="ac-nav" aria-label="Личный кабинет">
          <span
            v-if="activeNavigationIndex >= 0"
            class="ac-sidebar-indicator"
            aria-hidden="true"
            :style="{ '--ac-nav-index': activeNavigationIndex }"
          ></span>
          <router-link
            v-for="item in navigation"
            :key="item.id"
            :to="sectionLink(item.id)"
            :class="{ selected: navigationSection === item.id }"
            :aria-current="navigationSection === item.id ? 'page' : undefined"
            ><AppIcon :name="item.icon" /><span>{{ item.label }}</span
            ><span
              v-if="item.id === 'help' && supportState.unread_count"
              class="support-unread-count"
              >{{
                supportState.unread_count > 99
                  ? '99+'
                  : supportState.unread_count
              }}</span
            ><span
              v-if="item.id === 'devices' && devicesLoaded"
              class="ac-nav-count"
              >{{ devicesCount }}</span
            ></router-link
          >
        </nav>
        <div class="ac-sidebar-bottom">
          <SiteLink site="landing" to="/" class="ac-text-button"
            >На сайт</SiteLink
          >
        </div>
      </aside>
      <div class="ac-workspace">
        <main
          id="account-main"
          ref="mainElement"
          class="ac-main"
          :class="'ac-main-' + section"
          tabindex="-1"
        >
          <header class="ac-page-heading">
            <div>
              <button
                v-if="devicePurchase"
                class="ac-text-button"
                type="button"
                @click="returnToDevices"
              >
                <AppIcon name="arrow-left" :size="18" weight="bold" /> Назад
              </button>
              <h1>{{ pageTitle }}</h1>
            </div>
            <button
              v-if="section === 'overview'"
              ref="notificationBell"
              class="notification-bell"
              type="button"
              :aria-expanded="notificationsOpen"
              aria-controls="account-notifications"
              :aria-label="
                notificationCount
                  ? `Уведомления: ${notificationCount}`
                  : 'Уведомления'
              "
              @click="notificationsOpen = !notificationsOpen"
            >
              <AppIcon name="bell" :size="22" />
              <span v-if="notificationCount" class="notification-count">{{
                notificationCount
              }}</span>
            </button>
          </header>
          <div
            v-if="!profile && !loading"
            class="ac-card ac-empty"
            role="alert"
          >
            <AppIcon name="alert" :size="36" weight="duotone" />
            <h2>Не удалось загрузить кабинет</h2>
            <p>Проверьте соединение и попробуйте ещё раз.</p>
            <button class="ac-button ac-primary" @click="loadData">
              Повторить загрузку
            </button>
          </div>
          <template v-else-if="profile">
            <p v-if="loadError" class="ac-error" role="alert">
              Не удалось обновить данные. Показана последняя загруженная
              информация.
              <button
                class="ac-text-button"
                :disabled="loading"
                :aria-busy="loading"
                @click="loadData"
              >
                <AppIcon
                  v-if="loading"
                  name="spinner"
                  :size="15"
                  class="ac-spin"
                />
                {{ loading ? 'Обновляем…' : 'Обновить' }}
              </button>
            </p>
            <div
              id="account-notifications"
              ref="notificationPanel"
              v-show="section === 'overview' && notificationsOpen"
              class="notifications-panel"
              aria-label="Уведомления"
            >
              <div class="notifications-heading">
                <div>
                  <h2>Уведомления</h2>
                  <p>
                    {{
                      notificationCount
                        ? 'Последние события'
                        : 'Пока нет новых событий'
                    }}
                  </p>
                </div>
                <button
                  type="button"
                  class="notifications-close"
                  aria-label="Закрыть уведомления"
                  @click="closeNotifications"
                >
                  <AppIcon name="x" :size="18" />
                </button>
              </div>
              <div v-if="!notificationCount" class="notifications-empty">
                <span class="notifications-empty-icon"
                  ><AppIcon name="bell" :size="22"
                /></span>
                <span>Здесь появятся ответы поддержки и статус оплаты.</span>
              </div>
              <div class="notifications-list">
                <div
                  v-if="section === 'overview' && supportState.unread_count"
                  class="notification-support"
                >
                  <button
                    type="button"
                    class="notification-row"
                    @click="openNotificationSupport"
                  >
                    <span class="notification-icon"
                      ><AppIcon name="chat" :size="20"
                    /></span>
                    <span class="notification-copy">
                      <strong>Поддержка ответила</strong>
                      <small>{{
                        supportState.last_sender_type === 'admin'
                          ? supportState.last_message
                          : 'Откройте переписку, чтобы прочитать ответ'
                      }}</small>
                    </span>
                    <span class="notification-row-count">{{
                      supportState.unread_count > 99
                        ? '99+'
                        : supportState.unread_count
                    }}</span>
                    <AppIcon name="chevron-right" :size="16" />
                  </button>
                </div>
                <PaymentStatus
                  :user-id="String(profile.user.id || '')"
                  :show-summary="section === 'overview'"
                  @fulfilled="purchaseFulfilled"
                />
              </div>
            </div>
            <div
              ref="sectionContent"
              :key="section"
              class="ac-screen"
              :class="'ac-screen-' + section"
            >
              <AccountOverviewSection
                @refresh="loadData"
                @support="openSupportChat"
                v-if="section === 'overview'"
                :profile="profile"
                :devices="devices"
                :devices-count="devicesCount"
                :devices-loaded="devicesLoaded"
                :devices-error="devicesError"
                :channel="props.miniapp ? 'miniapp' : 'web'"
                :r1="r1Checkout"
                @renew="renewSubscription"
                @traffic="openTraffic"
                @devices="go('devices')"
                @navigate="go"
              />
              <AccountConnectionSection
                v-else-if="section === 'connect'"
                :profile="profile"
                :vpn-apps="vpnApps"
                :config-error="configError"
                @renew="renewSubscription"
                @navigate="go"
                @refresh="loadData"
              />
              <AccountBillingSection
                v-else-if="section === 'billing'"
                :channel="props.miniapp ? 'miniapp' : 'web'"
                v-model:selected-tariff-id="selectedTariffId"
                v-model:promo="promo"
                v-model:purchase-target="purchaseTarget"
                :profile="profile"
                :active-tariffs="activeTariffs"
                :r1="r1Checkout"
                :order-id="resumeOrder(route.query.order)"
                @close-tracking="closeOrderTracking"
                :config-error="configError"
                :action-loading="actionLoading"
                :loading="loading"
                :load-error="loadError"
                @navigate="go"
                @promo="applyPromo"
                @pay="pay"
              />
              <AccountDevicesSection
                v-else-if="section === 'devices'"
                :channel="props.miniapp ? 'miniapp' : 'web'"
                :profile="profile"
                :devices="devices"
                :devices-loaded="devicesLoaded"
                :devices-error="devicesError"
                :config-error="configError"
                :current-tariff="currentTariff"
                :r1="r1Checkout"
                :can-decrease-device-limit="canDecreaseDeviceLimit"
                :action-loading="actionLoading"
                @navigate="go"
                @buy="confirmBuyDeviceSlot"
                @decrease="confirmDecreaseDeviceLimit"
                @unbind="confirmDeleteDevice"
                @refresh="loadData"
              />
              <AccountHelpSection
                v-else-if="section === 'help'"
                :support-state="supportState"
                :support-state-error="supportStateError"
                :account-faq-text="accountFaqText"
                :account-faq-enabled="accountFaqEnabled"
                @support="openSupportChat"
              />
              <AccountProfileSection
                v-else-if="section === 'profile'"
                :profile="profile"
                :r1="r1Checkout"
                :legal-config="legalConfig"
                :action-loading="actionLoading"
                :send-email-link-code="sendEmailLinkCode"
                :verify-email-link="verifyEmailLink"
                @refresh="loadData"
                @link-telegram="linkTelegram"
                @logout="logoutAccount"
                @billing="go('billing')"
              />
            </div>
          </template>
        </main>
      </div>
      <nav class="ac-bottom-nav" aria-label="Мобильная навигация">
        <div class="ac-nav-shell">
          <div class="ac-nav-grid">
            <span
              v-if="activeNavigationIndex >= 0"
              class="ac-nav-indicator"
              aria-hidden="true"
              :style="{ '--ac-nav-index': activeNavigationIndex }"
            ></span>
            <router-link
              v-for="item in mobileNavigation"
              :key="item.id"
              :to="sectionLink(item.id)"
              :class="{ selected: navigationSection === item.id }"
              :aria-current="navigationSection === item.id ? 'page' : undefined"
              ><AppIcon :name="item.icon" :size="22" weight="bold" /><span
                >{{ item.label
                }}<span
                  v-if="item.id === 'help' && supportState.unread_count"
                  :key="
                    supportState.latest_message_id || supportState.unread_count
                  "
                  class="support-nav-dot"
                  aria-label="Есть непрочитанные ответы"
                ></span></span
            ></router-link>
          </div>
        </div>
      </nav>
      <DeviceDecreaseDialog v-model="deviceDecreaseOpen" @saved="loadData" />
      <AccountDialog
        v-model="confirmModal.open"
        :title="confirmModal.title"
        :busy="actionLoading"
        ><p class="ac-confirm-text">{{ confirmModal.text }}</p>
        <button
          class="ac-button ac-full"
          :class="confirmModal.isDanger ? 'ac-danger' : 'ac-primary'"
          :disabled="actionLoading"
          @click="executeConfirm"
        >
          {{
            actionLoading ? 'Подождите…' : confirmModal.confirmText
          }}</button><button
          class="ac-button ac-secondary ac-full"
          :disabled="actionLoading"
          @click="confirmModal.open = false"
        >
          Отмена
        </button></AccountDialog
      >
    </div>
    <UserSupportChat
      v-model="supportDrawerOpen"
      :user-id="String(profile?.user?.id || '')"
    />
  </div>
</template>

<script setup>
const props = defineProps({ miniapp: Boolean })
import TrialActivation from '@/components/account/TrialActivation.vue'
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useCheckout } from '@/composables/useCheckout'
import { resumeOrder } from '@/features/billing/model/orderReturn'
import { useContentMotion } from '@/composables/useContentMotion'

import { useAccountDashboard } from '@/features/account/composables/useAccountDashboard'
import SiteLink from '@/components/SiteLink.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import AccountDialog from '@/components/account/AccountDialog.vue'
import DeviceDecreaseDialog from '@/features/account/components/DeviceDecreaseDialog.vue'
import UserSupportChat from '@/components/support/UserSupportChat.vue'
import PaymentStatus from '@/components/account/PaymentStatus.vue'
import '@/assets/account.css'
import AccountOverviewSection from '@/features/account/components/AccountOverviewSection.vue'
import AccountConnectionSection from '@/features/account/components/AccountConnectionSection.vue'
import AccountBillingSection from '@/features/account/components/AccountBillingSection.vue'
import AccountDevicesSection from '@/features/account/components/AccountDevicesSection.vue'
import AccountHelpSection from '@/features/account/components/AccountHelpSection.vue'
import AccountProfileSection from '@/features/account/components/AccountProfileSection.vue'
import '@/assets/account-fusion.css'

const {
  r1Checkout,
  legalConfig,
  branding,
  accountFaqText,
  accountFaqEnabled,
  profile,
  devices,
  devicesCount,
  devicesLoaded,
  devicesError,
  configError,
  activeTariffs,
  vpnApps,
  loading,
  loadError,
  loadData,
  trialPreparing,
  trialPreparationStatus,
  actionLoading,
  confirmModal,
  deviceDecreaseOpen,
  executeConfirm,
  promo,
  selectedTariffId,
  currentTariff,
  canDecreaseDeviceLimit,
  applyPromo,
  pay,
  confirmBuyDeviceSlot,
  confirmDecreaseDeviceLimit,
  confirmDeleteDevice,
  linkTelegram,
  sendEmailLinkCode,
  verifyEmailLink,
  logoutAndGoHome,
  supportState,
  supportStateError,
  supportDrawerOpen,
  openSupportChat,
  purchaseTarget,
  router,
  route,
  openTraffic,
  renewSubscription,
  purchaseFulfilled,
  navigation,
  mobileNavigation,
  section,
  navigationSection,
  activeNavigationIndex,
  sectionLink,
  go,
  mainElement,
  pageTitle,
  devicePurchase,
  returnToDevices,
} = useAccountDashboard()
function closeOrderTracking() {
  const query = { ...route.query }
  delete query.order
  router.replace({ query })
}
const sectionContent = ref(null)
const { order: checkoutOrder } = useCheckout()
const notificationsOpen = ref(false)
const notificationPanel = ref(null)
const notificationBell = ref(null)
const notificationCount = computed(
  () =>
    Number(supportState.value?.unread_count || 0) +
    (checkoutOrder.value ? 1 : 0),
)
function closeNotifications() {
  notificationsOpen.value = false
}
function openNotificationSupport() {
  closeNotifications()
  openSupportChat()
}
function handleNotificationOutside(event) {
  if (
    notificationsOpen.value &&
    !notificationPanel.value?.contains(event.target) &&
    !notificationBell.value?.contains(event.target)
  )
    closeNotifications()
}
function handleNotificationKey(event) {
  if (event.key === 'Escape' && notificationsOpen.value) {
    closeNotifications()
    notificationBell.value?.focus()
  }
}
watch(section, closeNotifications)
onMounted(() => {
  document.addEventListener('pointerdown', handleNotificationOutside)
  document.addEventListener('keydown', handleNotificationKey)
})
onUnmounted(() => {
  document.removeEventListener('pointerdown', handleNotificationOutside)
  document.removeEventListener('keydown', handleNotificationKey)
})
useContentMotion(sectionContent, () => section.value)
function logoutAccount() {
  if (props.miniapp) window.dispatchEvent(new Event('fusion:miniapp-logout'))
  else logoutAndGoHome()
}
</script>

<style scoped>
.ac-main {
  position: relative;
}
.notification-bell {
  position: relative;
  display: grid;
  place-items: center;
  flex: none;
  width: 44px;
  height: 44px;
  border: 1px solid var(--m-line-strong);
  border-radius: 14px;
  background: var(--m-surface);
  color: var(--m-text);
}
.notification-count,
.notification-row-count {
  display: inline-grid;
  place-items: center;
  min-width: 22px;
  height: 22px;
  padding: 0 5px;
  border-radius: 50%;
  background: #c5dc63;
  color: #17191c;
  font-size: 11px;
  font-weight: 800;
}
.notification-bell .notification-count {
  position: absolute;
  top: -5px;
  right: -5px;
}
.notifications-panel {
  position: absolute;
  z-index: 20;
  right: 24px;
  width: min(380px, calc(100vw - 48px));
  max-height: min(65dvh, 480px);
  overflow: auto;
  padding: 18px;
  border: 1px solid var(--m-line-strong);
  border-radius: 20px;
  background: var(--m-surface);
  color: var(--m-text);
  box-shadow: var(--m-shadow-sheet, 0 18px 48px #0003);
}
.notifications-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 0 0 14px;
  border-bottom: 1px solid var(--m-line);
}
.notifications-heading h2 {
  margin: 0;
  font-size: 17px;
  line-height: 1.3;
}
.notifications-heading p {
  margin: 4px 0 0;
  color: var(--m-muted);
  font-size: 12px;
}
.notifications-close {
  display: grid;
  place-items: center;
  flex: none;
  width: 36px;
  height: 36px;
  border: 1px solid var(--m-line);
  border-radius: 12px;
  background: var(--m-highlight);
  color: var(--m-muted);
}
.notifications-list {
  display: grid;
}
.notification-support {
  border-bottom: 1px solid var(--m-line);
}
.notification-row {
  display: flex;
  align-items: center;
  gap: 11px;
  width: 100%;
  padding: 14px 0;
  border: 0;
  background: transparent;
  color: var(--m-text);
  text-align: left;
}
.notification-icon,
.notifications-empty-icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 40px;
  height: 40px;
  border-radius: 13px;
  background: var(--m-highlight);
  color: var(--m-accent-a);
}
.notification-copy {
  display: grid;
  flex: 1;
  min-width: 0;
  gap: 4px;
}
.notification-copy strong {
  font-size: 13px;
}
.notification-copy small {
  overflow: hidden;
  color: var(--m-muted);
  font-size: 12px;
  line-height: 1.4;
  text-overflow: ellipsis;
}
.notification-row > svg {
  flex: none;
  color: var(--m-muted);
}
.notifications-panel :deep(.checkout-status) {
  width: 100%;
  max-width: none;
  margin: 0;
  border: 0;
  border-radius: 0;
  background: transparent;
  box-shadow: none;
}
.notifications-panel :deep(.checkout-summary) {
  padding: 14px 0;
}
.notifications-panel :deep(.checkout-icon) {
  width: 40px;
  height: 40px;
  background: var(--m-highlight);
}
.notifications-empty {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 18px 0 2px;
  color: var(--m-muted);
  font-size: 13px;
  line-height: 1.45;
}
.notification-bell:focus-visible,
.notifications-close:focus-visible,
.notification-row:focus-visible {
  outline: 2px solid var(--m-link);
  outline-offset: 3px;
}
</style>
