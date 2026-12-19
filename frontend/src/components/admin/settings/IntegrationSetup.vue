<template>
  <section class="integration-setup" aria-labelledby="integration-setup-title">
    <header>
      <h2 id="integration-setup-title">Подключение Platega и Telegram</h2>
      <p class="ad-caption">Эти адреса нужно указать во внешних сервисах при первом запуске и после смены домена.</p>
    </header>

    <article class="integration-card" aria-labelledby="platega-setup-title">
      <div class="integration-title"><span aria-hidden="true">01</span><h3 id="platega-setup-title">Callback Platega</h3></div>
      <p>Укажите адрес в поле Callback URL / Webhook в настройках вашего магазина Platega. Сюда приходят подтверждения оплаты для автоматического начисления подписки и трафика.</p>
      <label for="integration-platega-url">Callback URL Platega</label>
      <div class="integration-address">
        <input id="integration-platega-url" ref="plategaInput" :value="links?.platega_callback_url || ''" readonly spellcheck="false" autocomplete="off" aria-describedby="platega-url-hint" placeholder="Адрес ещё не настроен" @focus="$event.target.select()" />
        <button type="button" class="ad-button ad-secondary" :disabled="!links?.platega_callback_url" aria-label="Скопировать callback Platega" @click="copy('platega')"><AdminIcon :name="copied === 'platega' ? 'check' : 'copy'" :size="17" /><span>{{ copied === 'platega' ? 'Скопировано' : 'Копировать' }}</span></button>
      </div>
      <p v-if="!links?.platega_callback_url" class="integration-missing" role="status">Проверьте HTTPS-адрес USER_DOMAIN в конфигурации сервера. Затем перезапустите bot и обновите эту страницу.</p>
      <ul id="platega-url-hint">
        <li>Сохраните этот адрес в настройках магазина Platega.</li>
        <li>Для домена должен работать HTTPS с действительным сертификатом.</li>
        <li>Уведомления приходят методом POST. Адрес возврата после оплаты настраивается отдельно.</li>
      </ul>
      <small>Адрес рассчитан по домену личного кабинета USER_DOMAIN.</small>
    </article>

    <article class="integration-card" aria-labelledby="miniapp-setup-title">
      <div class="integration-title"><span aria-hidden="true">02</span><h3 id="miniapp-setup-title">Telegram Mini App</h3></div>
      <p>Укажите этот адрес в @BotFather для Main Mini App основного бота. По кнопке подписки в Happ / Incy пользователи с Telegram-аккаунтом смогут открыть свой кабинет.</p>
      <label for="integration-miniapp-url">Адрес Mini App для BotFather</label>
      <div class="integration-address">
        <input id="integration-miniapp-url" ref="miniappInput" :value="links?.mini_app_url || ''" readonly spellcheck="false" autocomplete="off" aria-describedby="miniapp-url-hint" placeholder="Адрес ещё не настроен" @focus="$event.target.select()" />
        <button type="button" class="ad-button ad-secondary" :disabled="!links?.mini_app_url" aria-label="Скопировать адрес Mini App" @click="copy('miniapp')"><AdminIcon :name="copied === 'miniapp' ? 'check' : 'copy'" :size="17" /><span>{{ copied === 'miniapp' ? 'Скопировано' : 'Копировать' }}</span></button>
      </div>
      <p v-if="!links?.mini_app_url" class="integration-missing" role="status">Проверьте HTTPS-адрес MINI_APP_URL или USER_DOMAIN в конфигурации сервера. Затем перезапустите bot и обновите эту страницу.</p>
      <ol id="miniapp-url-hint">
        <li>Откройте @BotFather и выберите основного бота.</li>
        <li>Включите Main Mini App и вставьте адрес выше.</li>
        <li>Кнопка меню внутри чата называется «Открыть» и устанавливается сервером. Кнопка «Открыть» в списке чатов зависит от Main Mini App и версии Telegram.</li>
        <li>Проверьте открытие через https://t.me/имя_бота?startapp, затем обновите подписку в VPN-приложении.</li>
      </ol>
      <small>Main Mini App настраивается отдельно от кнопки меню бота. Для входа без пароля открывайте приложение внутри Telegram.</small>
    </article>

    <p class="ad-caption integration-note">Адреса взяты из конфигурации запущенного сервера. Копирование не меняет настройки Platega или BotFather — вставьте и сохраните адреса там вручную.</p>
    <p class="integration-copy-status" role="status" aria-live="polite">{{ copyStatus }}</p>
  </section>
</template>

<script setup>
import { ref, onBeforeUnmount } from 'vue';
import AdminIcon from '../shared/AdminIcon.vue';
const props = defineProps({ links: { type: Object, default: null } });
const plategaInput = ref(null), miniappInput = ref(null), copied = ref(''), copyStatus = ref('');
let timer;
async function copy(kind) {
  const value = kind === 'platega' ? props.links?.platega_callback_url : props.links?.mini_app_url;
  if (!value) return;
  const input = kind === 'platega' ? plategaInput.value : miniappInput.value;
  let success = false;
  try { await navigator.clipboard.writeText(value); success = true; }
  catch {
    input?.focus(); input?.select();
    try { success = document.execCommand('copy'); } catch { /* use selected address */ }
  }
  clearTimeout(timer);
  copied.value = success ? kind : '';
  copyStatus.value = success ? (kind === 'platega' ? 'Callback Platega скопирован.' : 'Адрес Mini App скопирован.') : 'Не удалось скопировать автоматически. Скопируйте выделенный адрес вручную.';
  if (success) timer = setTimeout(() => { copied.value = ''; }, 2200);
}
onBeforeUnmount(() => clearTimeout(timer));
</script>

<style scoped>
.integration-setup{display:flex;flex-direction:column;gap:20px;min-width:0}
.integration-card{min-width:0;padding:20px;border:1px solid var(--ad-line);border-radius:18px;background:var(--ad-surface-2,#ffffff03)}
.integration-title{display:flex;gap:11px;align-items:center;margin-bottom:12px}
.integration-title>span{display:grid;place-items:center;width:30px;height:30px;flex:none;border:1px solid var(--admin-kit-line, var(--ad-line));border-radius:10px;background:var(--admin-kit-accent-bg, rgba(174,177,214,.09));color:var(--admin-kit-accent, var(--ad-blue));font-size:11px;font-weight:600;font-variant-numeric:tabular-nums}
h3{margin:0;font-size:17px;font-weight:600;letter-spacing:-.02em}
.integration-card p,.integration-card li{color:var(--ad-muted);font-size:13px;line-height:1.7;overflow-wrap:anywhere}
.integration-card>p{margin:0 0 18px}
.integration-card label{display:block;margin-bottom:8px;font-size:12px;font-weight:550;color:var(--ad-text)}
.integration-address{display:flex;align-items:stretch;gap:8px;min-width:0}
.integration-address input{width:100%;min-width:0;flex:1;box-sizing:border-box;min-height:48px;padding:12px;border:1px solid var(--admin-kit-line, var(--ad-line));border-radius:var(--admin-kit-radius-md, 12px);background:rgba(12,13,16,.72);color:var(--admin-kit-text, var(--ad-text));font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:13px;line-height:1.5}
.integration-address .ad-button{flex:none;gap:7px;min-height:44px;padding:10px 13px}
.integration-card ul,.integration-card ol{margin:16px 0 12px;padding-left:19px}
.integration-card li+li{margin-top:7px}
.integration-card small{display:block;color:var(--ad-faint,var(--ad-muted));font-size:12px;line-height:1.65;overflow-wrap:anywhere}
.integration-card .integration-missing{margin:12px 0 0;color:#e8c7a7}
.integration-copy-status{margin:0;min-height:18px;font-size:12px;color:#b8dfd3}
.integration-note{margin:0}
@media(max-width:600px){.integration-card{padding:16px}.integration-address{flex-direction:column}.integration-address .ad-button{align-self:flex-start}.integration-address input{font-size:16px}.integration-card p,.integration-card li{font-size:13px}}
</style>
