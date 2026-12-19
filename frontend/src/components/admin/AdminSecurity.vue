<template>
  <AdminPage
    title="Безопасность аккаунта"
    eyebrow="ДОСТУП"
    description="Пароль, двухфакторная защита и активные сеансы администратора."
  >
    <section class="security" aria-label="Безопасность аккаунта">
      <p v-if="loading" role="status" class="ad-caption">
        Загружаем настройки…
      </p>
      <p v-if="loadError" role="alert" class="security-error">
        {{ loadError }} <button type="button" @click="load">Повторить</button>
      </p>
      <div v-for="item in actions" :key="item.id" class="security-section">
        <div class="security-row">
          <div>
            <h3>
              {{ item.title }}
              <span
                v-if="item.id === 'mfa' && !loading && !loadError"
                class="security-badge"
                :class="{ 'is-enabled': enabled }"
                >{{ enabled ? 'Включена' : 'Не включена' }}</span
              >
            </h3>
            <p>{{ item.description }}</p>
          </div>
          <button
            type="button"
            class="ad-button ad-secondary"
            :disabled="busy || loading || Boolean(loadError)"
            :aria-expanded="active === item.id"
            :aria-controls="'security-' + item.id"
            @click="select(item.id)"
          >
            {{ active === item.id ? 'Закрыть' : item.button }}
          </button>
        </div>
        <form
          v-if="active === item.id"
          :id="'security-' + item.id"
          class="security-form"
          @submit.prevent="submit"
        >
          <p v-if="active === 'sessions'" class="security-notice">
            Вы выйдете из админки на всех устройствах, включая это. Для
            продолжения нужно будет войти заново.
          </p>
          <label :for="'security-password-' + item.id">Текущий пароль</label>
          <input
            :id="'security-password-' + item.id"
            v-model="password"
            type="password"
            autocomplete="current-password"
            required
            :disabled="busy || Boolean(secret)"
          />
          <template v-if="active === 'password'">
            <label for="security-new-password">Новый пароль</label>
            <input
              id="security-new-password"
              v-model="newPassword"
              type="password"
              autocomplete="new-password"
              minlength="12"
              maxlength="72"
              placeholder="Не менее 12 символов"
              required
              :disabled="busy"
            />
            <p class="ad-caption">
              После смены пароля нужно будет войти заново на всех устройствах.
            </p>
          </template>
          <template v-if="secret">
            <p class="security-notice">
              Добавьте этот ключ в приложение 2FA, например Google Authenticator
              или 2FAS. Затем введите полученный код.
            </p>
            <div class="security-key">
              <code>{{ secret }}</code><button
                type="button"
                class="ad-button ad-secondary"
                :disabled="busy"
                @click="copySecret"
              >
                {{ copied ? 'Скопировано' : 'Скопировать ключ' }}
              </button>
            </div>
            <p class="ad-caption">
              Сохраните ключ в надёжном месте: он понадобится, если потеряете
              доступ к приложению.
            </p>
          </template>
          <template v-if="enabled || secret">
            <label for="security-code">Код из приложения 2FA</label>
            <input
              id="security-code"
              v-model="code"
              inputmode="numeric"
              autocomplete="one-time-code"
              maxlength="6"
              pattern="[0-9]{6}"
              placeholder="000000"
              required
              :disabled="busy"
            />
          </template>
          <p v-if="error" role="alert" class="security-error">{{ error }}</p>
          <div class="security-buttons">
            <button
              type="submit"
              class="ad-button"
              :class="
                active === 'sessions' || (active === 'mfa' && enabled)
                  ? 'ad-danger'
                  : 'ad-primary'
              "
              :disabled="busy"
            >
              {{ busy ? 'Сохраняем…' : submitLabel }}
            </button>
            <button
              type="button"
              class="ad-button ad-secondary"
              :disabled="busy"
              @click="select(null)"
            >
              Отмена
            </button>
          </div>
        </form>
      </div>
      <p v-if="message" role="status" class="security-success">{{ message }}</p>
    </section>
  </AdminPage>
</template>
<script setup>
import { ref, computed, onMounted, onBeforeUnmount, nextTick } from 'vue'
import api from '@/api'
import { clearAdminSession, initialSetup } from '@/composables/adminSession'
import AdminPage from '@/components/admin/shared/AdminPage.vue'
const revision = ref('')
const enabled = ref(false),
  loading = ref(true),
  loadError = ref(''),
  active = ref(null)
const password = ref(''),
  newPassword = ref(''),
  code = ref(''),
  secret = ref(''),
  copied = ref(false)
const message = ref(''),
  error = ref(''),
  busy = ref(false)
let disposed = false
const actions = computed(() => [
  {
    id: 'mfa',
    title: 'Двухфакторная аутентификация',
    description: initialSetup.value
      ? 'Перед продолжением защитите вход в админку кодом из приложения 2FA.'
      : 'Дополнительный код из приложения при входе в админку.',
    button: enabled.value ? 'Отключить 2FA' : 'Включить 2FA',
  },
  ...(initialSetup.value
    ? []
    : [
        {
          id: 'password',
          title: 'Пароль',
          description: 'Используйте отдельный пароль для админки.',
          button: 'Сменить пароль',
        },
      ]),
  ...(initialSetup.value
    ? []
    : [
        {
          id: 'sessions',
          title: 'Сеансы',
          description: 'Завершите вход на всех устройствах.',
          button: 'Завершить сеансы',
        },
      ]),
])
const submitLabel = computed(() =>
  active.value === 'mfa'
    ? secret.value
      ? 'Подтвердить и включить 2FA'
      : enabled.value
        ? 'Отключить 2FA'
        : 'Продолжить'
    : active.value === 'password'
      ? 'Сохранить новый пароль'
      : 'Выйти на всех устройствах',
)
function resetSecrets() {
  password.value = ''
  newPassword.value = ''
  code.value = ''
  secret.value = ''
  copied.value = false
}
async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const { data } = await api.get('/admin/security')
    if (typeof data.mfa_enabled !== 'boolean' || !data.revision) throw Error()
    if (!disposed) {
      enabled.value = data.mfa_enabled
      revision.value = data.revision
    }
  } catch {
    if (!disposed)
      loadError.value = 'Не удалось загрузить настройки безопасности.'
  } finally {
    if (!disposed) loading.value = false
  }
}
function select(id) {
  if (busy.value) return
  active.value = active.value === id ? null : id
  resetSecrets()
  error.value = ''
  message.value = ''
  if (active.value)
    nextTick(() =>
      document.getElementById('security-password-' + active.value)?.focus(),
    )
}
async function copySecret() {
  try {
    await navigator.clipboard.writeText(secret.value)
    copied.value = true
  } catch {
    error.value =
      'Не удалось скопировать ключ. Выделите его и скопируйте вручную.'
  }
}
async function submit() {
  if (busy.value) return
  const action =
    active.value === 'mfa'
      ? secret.value
        ? 'enable_mfa'
        : enabled.value
          ? 'disable_mfa'
          : 'setup_mfa'
      : active.value === 'password'
        ? 'password'
        : 'revoke_all'
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const { data } = await api.post('/admin/security', {
      action,
      expected_revision: revision.value,
      password: password.value,
      new_password: newPassword.value,
      code: code.value,
    })
    if (disposed) return
    if (data.mfa_setup_complete === true) {
      clearAdminSession()
      window.location.assign('/admin')
      return
    }
    if (!data.revision)
      throw Error('Обновите настройки безопасности перед повтором.')
    revision.value = data.revision
    if (action === 'setup_mfa') {
      if (!data.secret) throw Error('Не удалось подготовить ключ 2FA.')
      secret.value = data.secret
      code.value = ''
    } else {
      active.value = null
      resetSecrets()
      if (action === 'revoke_all' || action === 'password') {
        window.location.assign('/admin')
        return
      }
      message.value =
        action === 'enable_mfa'
          ? 'Защита входа с 2FA включена.'
          : 'Защита входа с 2FA отключена.'
      await load()
    }
  } catch (e) {
    if (!disposed) {
      error.value = e.message || 'Изменение не сохранено. Повторите попытку.'
      code.value = ''
    }
  } finally {
    if (!disposed) {
      busy.value = false
      if (secret.value) {
        await nextTick()
        document.getElementById('security-code')?.focus()
      }
    }
  }
}
onMounted(load)
onBeforeUnmount(() => {
  disposed = true
  resetSecrets()
})
</script>
<style scoped>
.security {
  display: grid;
  gap: 0;
}
.security-heading {
  display: flex;
  align-items: flex-start;
  gap: 13px;
  padding-bottom: 20px;
}
.security-icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 44px;
  height: 44px;
  border-radius: 13px;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  background: var(--admin-kit-accent-bg, rgba(174, 177, 214, 0.09));
  color: var(--admin-kit-accent, var(--ad-blue));
}
.security-heading p,
.security-row p {
  color: var(--ad-muted);
  font-size: 13px;
  line-height: 1.65;
  margin-top: 5px;
}
.security-section {
  border-bottom: 1px solid var(--ad-line);
  padding: 20px 0;
}
.security-section:last-of-type {
  padding-bottom: 0;
  border-bottom: 0;
}
.security-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
}
.security-row > div {
  min-width: 0;
}
.security-row > button {
  flex: none;
}
.security-row h3 {
  font-size: 14px;
  font-weight: 600;
  line-height: 1.6;
}
.security-badge {
  display: inline-block;
  font-size: 10px;
  font-weight: 500;
  padding: 2px 8px;
  margin-left: 5px;
  color: var(--ad-muted);
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: 100px;
  vertical-align: middle;
}
.security-badge.is-enabled {
  color: #b5ddc4;
  border-color: #b5ddc440;
}
.security-form {
  display: grid;
  gap: 10px;
  margin-top: 18px;
  padding: 18px;
  border-radius: 15px;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  background: var(--admin-kit-card, var(--ad-surface));
}
.security-form label {
  margin-top: 4px;
  font-size: 13px;
  color: var(--admin-kit-text, var(--ad-text));
}
.security-form input {
  min-width: 0;
  width: 100%;
  min-height: 48px;
  padding: 12px 14px;
  color: var(--admin-kit-text, var(--ad-text));
  background: rgba(12, 13, 16, 0.72);
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: 11px;
  font-size: 16px;
}
.security-form input:focus-visible {
  outline: 2px solid var(--admin-kit-accent, var(--ad-blue));
  outline-offset: 3px;
}
.security-form input:disabled {
  opacity: 0.6;
}
.security-key {
  display: grid;
  gap: 12px;
  padding: 14px;
  background: var(--admin-kit-accent-bg, rgba(174, 177, 214, 0.09));
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: 11px;
}
.security-key code {
  overflow-wrap: anywhere;
  font-size: 15px;
  letter-spacing: 0.04em;
  user-select: all;
}
.security-notice {
  font-size: 13px;
  color: var(--admin-kit-muted, var(--ad-muted));
  line-height: 1.7;
}
.security-buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 8px;
}
.security-error,
.security-success {
  font-size: 13px;
  line-height: 1.7;
  margin-top: 12px;
}
.security-error {
  color: #f0b7b7;
}
.security-error button {
  text-decoration: underline;
  min-height: 44px;
}
.security-success {
  color: #b5ddc4;
}
@media (max-width: 600px) {
  .security-row {
    align-items: flex-start;
    flex-direction: column;
    gap: 12px;
  }
  .security-form {
    padding: 14px;
  }
  .security-buttons > button {
    width: 100%;
  }
  .security-heading {
    gap: 10px;
  }
  .security-heading h2 {
    line-height: 1.4;
  }
}
</style>
