<template>
  <div class="profile-layout">
    <section class="profile-group" aria-labelledby="profile-settings-title">
      <h2 id="profile-settings-title" class="profile-group-title">Настройки</h2>
      <div class="profile-cluster">
        <div class="profile-row profile-install">
          <div class="profile-install-copy">
            <h3>Кабинет на экране телефона</h3>
            <p>Открывайте его с главного экрана.</p>
          </div>
          <PwaInstallButton />
        </div>
        <div class="profile-row profile-theme-card">
          <div>
            <h3 id="profile-theme-title">Тёмная тема</h3>
            <p>Более мягкий контраст для вечернего использования.</p>
          </div>
          <button
            class="profile-theme-switch"
            type="button"
            role="switch"
            :aria-checked="isDark"
            :aria-label="
              isDark ? 'Выключить тёмную тему' : 'Включить тёмную тему'
            "
            @click="toggleTheme"
          >
            <span aria-hidden="true"></span>
          </button>
        </div>
      </div>
      <NotificationPreferences :user-id="String(profile.user.id || '')" />
    </section>

    <section class="profile-group" aria-labelledby="profile-account-title">
      <h2 id="profile-account-title" class="profile-group-title">Аккаунт</h2>
      <div class="profile-cluster">
        <div class="profile-account">
          <dl class="ac-detail-list">
            <div>
              <dt>Электронная почта</dt>
              <dd>{{ profile.user.email || 'Не указана' }}</dd>
            </div>
            <div>
              <dt>Telegram</dt>
              <dd>
                {{
                  profile.user.has_telegram
                    ? profile.user.tg_username
                      ? '@' + profile.user.tg_username
                      : 'Подключён'
                    : 'Не подключён'
                }}
              </dd>
            </div>
          </dl>
          <template v-if="!profile.user.has_telegram">
            <p>Подключите Telegram, чтобы получать уведомления о подписке.</p>
            <button
              class="ac-button ac-secondary profile-telegram-button"
              :disabled="actionLoading"
              :aria-busy="actionLoading"
              @click="$emit('link-telegram')"
            >
              <AppIcon
                v-if="actionLoading"
                name="spinner"
                :size="17"
                class="ac-spin"
              />
              {{ actionLoading ? 'Подключаем…' : 'Подключить Telegram' }}
            </button>
          </template>
        </div>
      </div>
      <AccountTools
        :user-id="String(profile.user.id || '')"
        :r1="r1"
        @changed="$emit('refresh')"
        @orders="$emit('billing')"
      />
    </section>

    <section class="profile-group" aria-labelledby="profile-documents-title">
      <h2 id="profile-documents-title" class="profile-group-title">
        Документы сервиса
      </h2>
      <nav
        class="profile-cluster legal-links"
        aria-label="Юридические документы"
      >
        <SiteLink
          v-for="item in legalDocuments"
          :key="item.kind"
          site="landing"
          :to="`/documents/${item.kind}`"
          >{{ item.label }}</SiteLink
        >
      </nav>
      <button
        class="ac-button ac-danger profile-logout"
        :disabled="actionLoading"
        @click="$emit('logout')"
      >
        Выйти из аккаунта
      </button>
    </section>
  </div>
</template>
<script setup>
import { computed } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import SiteLink from '@/components/SiteLink.vue'
import PwaInstallButton from '@/components/pwa/PwaInstallButton.vue'
defineEmits(['refresh', 'link-telegram', 'logout', 'billing'])
import AccountTools from '@/components/account/AccountTools.vue'
import NotificationPreferences from '@/components/account/NotificationPreferences.vue'
import { useFusionTheme } from '@/composables/useFusionTheme'
const { isDark, toggle: toggleTheme } = useFusionTheme()
const props = defineProps({
  profile: { type: Object, required: true },
  r1: Boolean,
  actionLoading: Boolean,
  legalConfig: { type: Object, default: () => ({}) },
})
const legalDocuments = computed(() =>
  [
    {
      kind: 'terms',
      label: 'Пользовательское соглашение и оферта',
      url: props.legalConfig.terms_url,
    },
    {
      kind: 'rules',
      label: 'Правила использования',
      url: props.legalConfig.rules_url,
    },
    {
      kind: 'privacy',
      label: 'Политика конфиденциальности',
      url: props.legalConfig.privacy_url,
    },
  ].filter((item) =>
    /^\/api\/public\/legal\/[a-f0-9]{64}\/(terms|rules|privacy)$/.test(
      item.url || '',
    ),
  ),
)
</script>
<style scoped>
.profile-layout {
  display: grid;
  gap: 30px;
  min-width: 0;
}
.profile-group {
  display: grid;
  gap: 12px;
  min-width: 0;
}
.profile-group-title {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0;
  color: var(--m-muted);
  font-size: 11px;
  font-weight: 800;
  letter-spacing: 0.1em;
  line-height: 1.2;
  text-transform: uppercase;
}
.profile-group-title::before {
  width: 18px;
  height: 2px;
  background: #c5dc63;
  content: '';
}
.profile-cluster {
  overflow: hidden;
  min-width: 0;
  border: 1px solid var(--m-line);
  border-radius: 15px;
  background: var(--m-surface);
  box-shadow: 0 4px 0 rgb(0 0 0 / 12%);
}
.profile-row {
  display: flex;
  min-width: 0;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
  padding: 18px;
}
.profile-row + .profile-row {
  border-top: 1px solid var(--m-line);
}
.profile-row h3 {
  margin: 0;
  color: var(--m-text);
  font-size: 15px;
  font-weight: 750;
  letter-spacing: -0.02em;
}
.profile-row p,
.profile-account > p {
  margin: 5px 0 0;
  color: var(--m-muted);
  font-size: 13px;
  line-height: 1.5;
}
.profile-install-copy {
  min-width: 0;
}
.profile-theme-card > div {
  min-width: 0;
}
.profile-theme-switch {
  position: relative;
  display: inline-flex;
  width: 52px;
  height: 30px;
  flex: 0 0 auto;
  align-items: center;
  padding: 3px;
  border: 1px solid var(--m-line-strong);
  border-radius: 999px;
  background: var(--m-surface-2);
  cursor: pointer;
  transition:
    background-color 180ms ease,
    border-color 180ms ease;
}
.profile-theme-switch span {
  width: 22px;
  height: 22px;
  border-radius: 50%;
  background: var(--m-muted);
  transition:
    transform 180ms ease,
    background-color 180ms ease;
}
.profile-theme-switch[aria-checked='true'] {
  border-color: #c5dc63;
  background: #c5dc63;
}
.profile-theme-switch[aria-checked='true'] span {
  transform: translateX(22px);
  background: #17191c;
}
.profile-theme-switch:focus-visible {
  outline: 2px solid #c5dc63;
  outline-offset: 3px;
}
.profile-account {
  min-width: 0;
  padding: 4px 18px 18px;
}
.profile-account .ac-detail-list > div {
  padding: 14px 0;
  border-bottom: 1px solid var(--m-line);
}
.profile-account .ac-detail-list > div:last-child {
  border-bottom: 0;
}
.profile-telegram-button {
  margin-top: 14px;
}
.profile-logout {
  width: 100%;
  min-height: 48px;
  margin-top: 3px;
}
.legal-links {
  display: grid;
  gap: 0;
  padding: 2px 18px;
}
.legal-links a {
  display: flex;
  align-items: center;
  justify-content: flex-start;
  min-height: 52px;
  border-top: 1px solid var(--m-line);
  color: var(--m-text);
  font-size: 14px;
  font-weight: 650;
  text-decoration: none;
}
.legal-links a:first-child {
  border-top: 0;
}
@media (prefers-reduced-motion: reduce) {
  .profile-theme-switch,
  .profile-theme-switch span {
    transition: none;
  }
}
@media (max-width: 560px) {
  .profile-row {
    align-items: flex-start;
    flex-direction: column;
    gap: 14px;
    padding: 16px;
  }
  .profile-theme-card {
    flex-direction: row;
    align-items: center;
  }
  .profile-account {
    padding: 2px 15px 16px;
  }
  .legal-links {
    padding-inline: 15px;
  }
}
</style>
