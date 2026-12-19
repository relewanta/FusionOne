<template>
  <main class="mfa-recovery-page">
    <section class="mfa-recovery-card" aria-labelledby="recovery-title">
      <p class="mfa-recovery-eyebrow">ЗАЩИТА АККАУНТА</p>
      <h1 id="recovery-title">Восстановление MFA</h1>
      <p v-if="!stageToken && !complete" class="mfa-recovery-copy">
        Ссылка действует один раз в течение 10 минут. Введите логин и пароль Owner.
      </p>
      <form v-if="!stageToken && !complete" @submit.prevent="start" class="mfa-recovery-form">
        <label for="owner-login">Логин Owner</label>
        <input id="owner-login" v-model="login" autocomplete="username" required :disabled="busy" />
        <label for="owner-password">Пароль</label>
        <input id="owner-password" v-model="password" type="password" autocomplete="current-password" required :disabled="busy" />
        <p v-if="error" role="alert" class="mfa-recovery-error">{{ error }}</p>
        <button type="submit" :disabled="busy">{{ busy ? 'Проверяем…' : 'Продолжить' }}</button>
      </form>
      <form v-else-if="stageToken && !complete" @submit.prevent="finish" class="mfa-recovery-form">
        <p class="mfa-recovery-copy">Добавьте этот ключ в приложение-аутентификатор и введите показанный им код. Секрет виден только в этой странице.</p>
        <code class="mfa-recovery-secret">{{ secret }}</code>
        <button type="button" class="mfa-recovery-copy-key" @click="copyKey">{{ copied ? 'Скопировано — вставьте в приложение и удалите из буфера' : 'Скопировать ключ настройки' }}</button>
        <label for="owner-mfa-code">Код из приложения</label>
        <input id="owner-mfa-code" v-model="code" inputmode="numeric" autocomplete="one-time-code" maxlength="6" pattern="[0-9]{6}" placeholder="000000" required :disabled="busy" />
        <p v-if="error" role="alert" class="mfa-recovery-error">{{ error }}</p>
        <button type="submit" :disabled="busy">{{ busy ? 'Подтверждаем…' : 'Включить MFA' }}</button>
      </form>
      <div v-else-if="complete" role="status" class="mfa-recovery-copy">
        MFA включена. Ссылка аннулирована. Теперь войдите обычным способом с логином, паролем и новым кодом.
        <a href="/admin">Перейти ко входу</a>
      </div>
      <p v-if="!token && !stageToken && !complete" role="alert" class="mfa-recovery-error">
        Ссылка отсутствует или уже удалена из адресной строки. Запустите восстановление на сервере заново.
      </p>
    </section>
  </main>
</template>

<script setup>
import { ref, onBeforeUnmount } from 'vue'
import '@/assets/admin-design-system.css'

const login = ref(''), password = ref(''), token = ref(''), stageToken = ref(''), secret = ref(''), code = ref('')
const busy = ref(false), complete = ref(false), error = ref(''), copied = ref(false)
let disposed = false

async function post(path, body) {
  const response = await fetch('/api' + path, { method: 'POST', credentials: 'omit', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), cache: 'no-store', referrerPolicy: 'no-referrer' })
  const data = await response.json().catch(() => ({}))
  if (!response.ok) throw new Error(data.error || data.message || 'Запрос не выполнен.')
  return data
}

const fragment = new URLSearchParams(window.location.hash.slice(1))
token.value = fragment.get('token') || ''
history.replaceState(null, '', window.location.pathname + window.location.search)
document.referrerPolicy = 'no-referrer'

async function start() {
  if (busy.value || !token.value) return
  busy.value = true; error.value = ''
  try {
    const data = await post('/admin/mfa/recovery/start', { token: token.value, login: login.value, password: password.value })
    token.value = ''; password.value = ''; stageToken.value = data.stage_token; secret.value = data.secret
  } catch (e) { error.value = e.message || 'Не удалось начать восстановление.' }
  finally { if (!disposed) busy.value = false }
}

async function finish() {
  if (busy.value || !stageToken.value) return
  busy.value = true; error.value = ''
  try {
    await post('/admin/mfa/recovery/complete', { stage_token: stageToken.value, code: code.value })
    stageToken.value = ''; secret.value = ''; code.value = ''; complete.value = true
  } catch (e) { error.value = e.message || 'Код не подтверждён. Проверьте часы телефона и повторите.'; code.value = '' }
  finally { if (!disposed) busy.value = false }
}

async function copyKey() {
  try { await navigator.clipboard.writeText(secret.value); copied.value = true }
  catch { error.value = 'Не удалось скопировать ключ. Выделите и скопируйте его вручную.' }
}

onBeforeUnmount(() => { disposed = true; token.value = ''; stageToken.value = ''; secret.value = ''; password.value = ''; code.value = '' })
</script>

<style scoped>
.mfa-recovery-page{min-height:100dvh;display:grid;place-items:center;padding:24px;background:radial-gradient(ellipse at 50% 15%,rgba(100,102,128,.1),transparent 34rem),var(--admin-kit-bg);color:var(--admin-kit-text);font-family:Inter,-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif}.mfa-recovery-card{width:min(100%,460px);padding:clamp(22px,5vw,32px);border:1px solid var(--admin-kit-line);border-radius:22px;background:var(--admin-kit-card);box-shadow:var(--admin-kit-shadow),0 28px 70px rgba(0,0,0,.35)}.mfa-recovery-eyebrow{font-size:11px;font-weight:650;letter-spacing:.14em;color:var(--admin-kit-muted)}.mfa-recovery-card h1{font-size:clamp(28px,7vw,34px);line-height:1.15;letter-spacing:-.04em;margin:10px 0 14px}.mfa-recovery-copy{color:var(--admin-kit-muted);line-height:1.65}.mfa-recovery-form{display:grid;gap:12px;margin-top:20px}.mfa-recovery-form label{font-size:13px;font-weight:600;color:var(--admin-kit-text)}.mfa-recovery-form input{width:100%;box-sizing:border-box;min-height:48px;border-radius:12px;border:1px solid var(--admin-kit-line);background:rgba(13,14,17,.9);color:var(--admin-kit-text);padding:12px 14px;font:inherit}.mfa-recovery-form input:focus-visible{outline:2px solid var(--admin-kit-accent);outline-offset:2px}.mfa-recovery-form button,.mfa-recovery-copy-key{min-height:46px;border:1px solid #d3d4e9;border-radius:12px;padding:11px 14px;background:linear-gradient(145deg,#bec0df,#aeb1d6);color:#17181c;font:inherit;font-weight:620;cursor:pointer;transition:transform var(--admin-kit-motion) var(--admin-kit-ease),filter var(--admin-kit-motion) var(--admin-kit-ease)}.mfa-recovery-form button:hover:not(:disabled),.mfa-recovery-copy-key:hover{filter:brightness(1.06)}.mfa-recovery-form button:active:not(:disabled){transform:scale(.98)}.mfa-recovery-copy-key{margin:6px 0;background:rgba(255,255,255,.045);border-color:var(--admin-kit-line);color:var(--admin-kit-text)}.mfa-recovery-form button:disabled{opacity:.55;cursor:not-allowed}.mfa-recovery-secret{display:block;overflow-wrap:anywhere;padding:14px;border:1px solid var(--admin-kit-line);border-radius:12px;background:rgba(13,14,17,.88);color:var(--admin-kit-text);user-select:all}.mfa-recovery-error{color:#e3a3aa;line-height:1.5}.mfa-recovery-copy a{display:block;color:var(--admin-kit-accent);margin-top:18px}
</style>
