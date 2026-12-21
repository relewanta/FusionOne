<template>
  <main v-if="loading && !profile" class="account-entry account-entry-loading">
    <AccountLoader label="Загружаем ваш кабинет…" />
  </main>
  <div v-else class="account-entry">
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
    <div v-else class="account-ui ac-app account-fusion">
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
              <h1>{{ pageTitle }}</h1>
            </div>
          </header>
          <div v-if="!profile" class="ac-card ac-empty" role="alert">
            <AppIcon name="alert" :size="36" weight="duotone" />
            <h2>Не удалось загрузить кабинет</h2>
            <p>Проверьте соединение и попробуйте ещё раз.</p>
            <button class="ac-button ac-primary" @click="loadData">
              Повторить загрузку
            </button>
          </div>
          <template v-else>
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
            <Transition name="support-alert" appear>
              <div
                v-if="supportState.unread_count"
                class="support-notification-wrap"
              >
                <button
                  class="support-notification"
                  type="button"
                  @click="openSupportChat"
                >
                  <span>
                    <strong>
                      Поддержка ответила
                      <span
                        :key="
                          supportState.latest_message_id ||
                          supportState.unread_count
                        "
                        class="support-unread-count"
                      >
                        {{
                          supportState.unread_count > 99
                            ? '99+'
                            : supportState.unread_count
                        }}
                      </span>
                    </strong>
                    <small>
                      {{
                        supportState.last_sender_type === 'admin'
                          ? supportState.last_message
                          : 'Откройте переписку, чтобы прочитать ответ'
                      }}
                    </small>
                  </span>
                </button>
              </div>
            </Transition>
            <PaymentStatus
              :user-id="String(profile.user.id || '')"
              :show-summary="section === 'overview' || section === 'billing'"
              @fulfilled="purchaseFulfilled"
            />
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
                @navigate="go"
                @refresh="loadData"
              />
              <AccountBillingSection
                v-else-if="section === 'billing'"
                v-model:selected-tariff-id="selectedTariffId"
                v-model:promo="promo"
                v-model:purchase-target="purchaseTarget"
                :profile="profile"
                :active-tariffs="activeTariffs"
                :r1="r1Checkout"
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
                @logout="logoutAndGoHome"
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
import TrialActivation from '@/components/account/TrialActivation.vue'
import { ref } from 'vue'
import { useContentMotion } from '@/composables/useContentMotion'

import { useAccountDashboard } from '@/features/account/composables/useAccountDashboard'
import AccountLoader from '@/components/account/AccountLoader.vue'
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
} = useAccountDashboard()
const sectionContent = ref(null)
useContentMotion(sectionContent, () => section.value)
</script>

<style scoped>
.account-entry-loading {
  display: grid;
  min-height: 100dvh;
  place-items: center;
  padding: 24px;
}
</style>
