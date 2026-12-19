<template>
  <section class="trial-activation" :class="{ 'is-fullscreen': fullscreen, 'is-working': working }" role="status" aria-live="polite" :aria-busy="working">
    <div class="trial-content">
      <p class="trial-eyebrow">КАЛИТКА VPN</p>
      <div class="trial-network" aria-hidden="true">
        <svg viewBox="0 0 280 120" fill="none">
          <path class="trial-line" d="M20 60H90C112 60 108 22 140 22S168 98 196 98H260" />
          <path class="trial-route" d="M20 60H90C112 60 108 22 140 22S168 98 196 98H260" />
          <circle cx="20" cy="60" r="5" /><circle cx="140" cy="22" r="5" /><circle cx="260" cy="98" r="5" />
        </svg>
        <span class="trial-icon"><AppIcon :name="configurationError || retrying ? 'clock' : 'shield-check'" :size="26" /></span>
      </div>
      <component :is="fullscreen ? 'h1' : 'h2'">{{ title }}</component>
      <p class="trial-description">{{ description }}</p>
      <div v-if="working" class="trial-track" aria-hidden="true"><span></span></div>
      <p v-if="working" class="trial-note">Кабинет откроется автоматически</p>
      <button v-if="configurationError" class="trial-purchase" @click="$emit('purchase')">Выбрать подписку</button>
      <div class="trial-actions">
        <button :disabled="busy" @click="$emit('refresh')">{{ busy ? 'Проверяем…' : 'Проверить статус' }}</button>
        <button class="trial-help" @click="$emit('support')">Написать в поддержку</button>
      </div>
    </div>
  </section>
</template>
<script setup>
import { computed } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
const props = defineProps({ status: String, busy: Boolean, fullscreen: Boolean })
defineEmits(['refresh', 'support', 'purchase'])
const configurationError = computed(() => props.status === 'configuration_error')
const retrying = computed(() => props.status === 'retrying')
const working = computed(() => !configurationError.value && !retrying.value)
const title = computed(() => configurationError.value ? 'Пробный доступ пока недоступен' : retrying.value ? 'Активация задерживается' : props.status === 'finishing' ? 'Завершаем настройку' : 'Готовим ваш доступ')
const description = computed(() => configurationError.value
  ? 'Не удалось подготовить пробный доступ. Напишите в поддержку — поможем подключиться.'
  : retrying.value
    ? 'Подключение занимает больше времени. Повторим автоматически. Условия уже сохранены.'
    : props.status === 'finishing'
      ? 'Доступ активирован. Загружаем подписку и свежий баланс трафика.'
      : 'Подключаем серверы и подготавливаем подписку. Это займёт немного времени.')
</script>
<style scoped>
.trial-activation{display:grid;place-items:center;padding:32px 24px;border:1px solid #b9daf520;border-radius:26px;background:#18202b;color:#f5f7ff;box-sizing:border-box}
.trial-activation.is-fullscreen{min-height:100svh;width:100%;padding:40px 24px calc(40px + env(safe-area-inset-bottom));border:0;border-radius:0;background:#121316}
.trial-content{width:100%;max-width:360px;text-align:center}
.trial-eyebrow{font-size:12px;letter-spacing:.14em;font-weight:650;color:#c3cfdb;margin:0 0 30px}
.trial-network{position:relative;height:140px;margin:0 auto 26px;max-width:280px}
.trial-network>svg{width:100%;height:120px;overflow:visible}
.trial-line,.trial-route{stroke-width:1.5;stroke-linecap:round}
.trial-line{stroke:#8cabc42b}.trial-route{stroke:#a5d9f1;stroke-dasharray:36 350;stroke-dashoffset:390;opacity:0}
.trial-network>svg circle{fill:#8fb1c9;stroke:#121316;stroke-width:3}
.trial-icon{position:absolute;left:calc(50% - 28px);top:50px;width:56px;height:56px;display:grid;place-items:center;border:1px solid #a3c5df30;border-radius:18px;background:#1e2a36;color:#c6e5f6}
.is-working .trial-route{opacity:1;animation:trial-route 2.6s linear infinite}
.is-working .trial-icon{animation:trial-breathe 2.6s ease-in-out infinite}
h1,h2{font-size:clamp(27px,6.5vw,34px);line-height:1.13;font-weight:620;letter-spacing:-.035em;margin:0 0 17px;text-wrap:balance}
.trial-description{min-height:66px;margin:0;font-size:15px;line-height:1.65;color:#b4bec9;text-wrap:pretty}
.trial-track{position:relative;width:128px;height:3px;overflow:hidden;background:#9cb7cf1c;border-radius:3px;margin:28px auto 14px}
.trial-track span{display:block;width:42px;height:100%;border-radius:3px;background:#b1d8ec;animation:trial-track 1.8s ease-in-out infinite}
.trial-note{font-size:12px;line-height:1.6;color:#8997a5;margin:0}
.trial-purchase{min-height:46px;width:100%;margin-top:24px;padding:12px 18px;border:1px solid #b9daf530;border-radius:100px;background:#e6f2ff;color:#183149;font-size:14px;font-weight:600}
.trial-actions{display:flex;align-items:center;justify-content:center;flex-wrap:wrap;gap:4px 18px;margin-top:30px}
.trial-actions button{min-height:44px;padding:10px 4px;border:0;background:transparent;color:#c7dce9;font-size:13px;font-weight:500}
.trial-actions button:disabled{opacity:.45}.trial-help{color:#a4afbb!important}
@keyframes trial-route{to{stroke-dashoffset:0}}
@keyframes trial-breathe{50%{background:#243644;border-color:#a3c5df60}}
@keyframes trial-track{0%,100%{transform:translateX(-44px)}50%{transform:translateX(130px)}}
@media(prefers-reduced-motion:reduce){.is-working .trial-route,.is-working .trial-icon,.trial-track span{animation:none}.is-working .trial-route{stroke-dasharray:none;stroke-dashoffset:0;opacity:.6}.trial-track span{width:100%;opacity:.5}}
@media(max-height:600px){.trial-activation.is-fullscreen{padding-top:24px;padding-bottom:24px}.trial-eyebrow{margin-bottom:12px}.trial-network{height:115px;margin-bottom:16px}.trial-actions{margin-top:14px}}
</style>
