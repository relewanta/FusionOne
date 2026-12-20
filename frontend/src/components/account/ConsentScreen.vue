<template>
  <section class="consent-screen m-card" aria-labelledby="consent-title">
    <div class="consent-mark" aria-hidden="true">
      <AppIcon name="file-text" :size="28" />
    </div>
    <p class="consent-eyebrow">КАЛИТКА VPN</p>
    <h1 id="consent-title">Перед началом</h1>
    <p>
      Ознакомьтесь с документами сервиса. После подтверждения сможете перейти к
      подключению.
    </p>
    <nav
      v-if="links.length"
      class="consent-documents"
      aria-label="Документы сервиса"
    >
      <a
        v-for="link in links"
        :key="link.label"
        :href="link.href"
        target="_blank"
        rel="noopener noreferrer"
        @click.prevent="openDocument(link)"
      >
        {{ link.label }}<AppIcon name="arrow-right" :size="18" />
      </a>
    </nav>
    <p v-if="!ready" class="consent-notice" role="status">
      Документы пока не опубликованы. Начать пользоваться сервисом можно будет
      после их публикации. Обратитесь в поддержку.
    </p>
    <template v-else
      ><label class="consent-check"
        ><input v-model="confirmed" type="checkbox" :disabled="busy" /><span
          >Я принимаю условия сервиса и ознакомился с политикой
          конфиденциальности.</span
        ></label
      >
      <p
        v-if="config.trial_enabled && config.trial_ready"
        class="consent-trial"
      >
        После подтверждения подключим пробный доступ на {{ config.trial_days }}
        {{ dayWord(config.trial_days)
        }}<template v-if="config.trial_bypass_gb > 0">
          и {{ config.trial_bypass_gb }} ГБ для серверов «Обход»</template
        >. Банковская карта не нужна.
      </p></template
    >
    <p v-if="error" role="alert" class="consent-error">{{ error }}</p>
    <button
      class="consent-primary m-btn-primary"
      :disabled="!ready || !confirmed || busy"
      @click="$emit('accept')"
    >
      {{ busy ? 'Сохраняем подтверждение…' : 'Принимаю и продолжаю' }}
    </button>
    <button
      class="consent-decline m-btn-ghost"
      :disabled="busy"
      @click="$emit('decline')"
    >
      Не принимаю
    </button>
    <button class="consent-support m-btn-ghost" @click="$emit('support')">
      Связаться с поддержкой
    </button>
  </section>
</template>
<script setup>
import { computed, ref, watch } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { dayWord } from '@/shared/lib/format'
const props = defineProps({
  config: { type: Object, default: () => ({}) },
  busy: Boolean,
  error: String,
})
defineEmits(['accept', 'decline', 'support'])
const confirmed = ref(false)
const ready = computed(() =>
  Boolean(props.config?.documents_ready && props.config?.legal_version),
)
const links = computed(() =>
  [
    {
      kind: 'terms',
      label: 'Условия сервиса',
      url: props.config?.terms_url,
    },
    {
      kind: 'rules',
      label: 'Правила использования',
      url: props.config?.rules_url,
    },
    {
      kind: 'privacy',
      label: 'Политика конфиденциальности',
      url: props.config?.privacy_url,
    },
  ]
    .filter((l) => l.url)
    .map((link) => {
      const match =
        /^\/api\/public\/legal\/[a-f0-9]{64}\/(terms|rules|privacy)$/.exec(
          link.url,
        )
      const landing = String(props.config?.landing_url || '').replace(/\/$/, '')
      return {
        ...link,
        href: match ? `${landing}/documents/${link.kind}` : link.url,
      }
    }),
)
function openDocument(link, event) {
  let url = link.href
  try {
    url = new URL(url, window.location.origin).href
    if (!['https:', 'http:'].includes(new URL(url).protocol)) return
    if (window.Telegram?.WebApp?.openLink) window.Telegram.WebApp.openLink(url)
    else window.open(url, '_blank', 'noopener,noreferrer')
  } catch {
    /* Invalid document links are not opened. */
  }
}
watch(
  () => props.config?.legal_version,
  () => {
    confirmed.value = false
  },
)
</script>
<style scoped>
.consent-screen {
  display: flex;
  flex-direction: column;
  gap: 0;
  width: min(calc(100% - 36px), 600px);
  margin: clamp(20px, 6vh, 56px) auto max(24px, env(safe-area-inset-bottom));
  padding: clamp(22px, 5vw, 36px);
  border-radius: var(--r-xl, 24px);
  color: var(--m-text);
  box-sizing: border-box;
}
:root[data-fusion-theme='light'] .consent-screen,
:root[data-mini-theme='light'] .consent-screen {
  --m-text: #17191d;
  --m-muted: #555b65;
  --m-faint: #727985;
  --m-link: #2448cf;
  --m-accent-a: #3558f4;
  --m-highlight: #f2f4f7;
  --m-line: #dfe1e3;
  --m-line-strong: #c7cbd1;
  --m-card-fill: #fcfcf9;
  --m-card-edge: #d9dce0;
  --m-shadow-card: none;
}
.consent-mark {
  width: 54px;
  height: 54px;
  display: grid;
  place-items: center;
  background: var(--m-highlight);
  border: 1px solid var(--m-line-strong);
  border-radius: var(--r-md, 16px);
  color: var(--m-link, var(--m-accent-a));
}
.consent-eyebrow {
  margin: 22px 0 0;
  color: var(--m-faint);
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.12em;
}
.consent-screen h1 {
  margin: 8px 0 12px;
  color: var(--m-text);
  font-size: clamp(30px, 7vw, 38px);
  font-weight: 660;
  line-height: 1.15;
  letter-spacing: -0.045em;
}
.consent-screen p {
  margin: 0;
  color: var(--m-muted);
  font-size: 15px;
  line-height: 1.65;
}
.consent-documents {
  display: grid;
  margin: 24px 0 4px;
  border-top: 1px solid var(--m-line);
}
.consent-documents a {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  min-height: 56px;
  padding: 13px 0;
  border-bottom: 1px solid var(--m-line);
  color: var(--m-text);
  text-decoration: none;
  background: none;
  border: 0;
  text-align: left;
  font: inherit;
  font-size: 15px;
  cursor: pointer;
}
.consent-documents a svg {
  flex: none;
  color: var(--m-faint);
}
.consent-check {
  display: flex;
  gap: 12px;
  align-items: flex-start;
  color: var(--m-text);
  font-size: 15px;
  line-height: 1.6;
  margin: 20px 0 4px;
}
.consent-check input {
  width: 20px;
  height: 20px;
  flex: 0 0 20px;
  accent-color: var(--m-accent-a);
  margin-top: 3px;
}
.consent-screen .consent-trial {
  margin-top: 14px;
  font-size: 13px;
}
.consent-primary {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  width: 100%;
  min-height: 52px;
  margin-top: 20px;
}
.consent-primary:disabled {
  opacity: 0.45;
  cursor: default;
}
.consent-decline,
.consent-support {
  display: flex;
  width: 100%;
  min-height: 46px;
  margin-top: 8px;
  border-radius: var(--r-md, 16px);
  color: var(--m-muted);
  font-size: 14px;
}
.consent-screen .consent-error {
  margin-top: 14px;
  color: var(--m-danger, #c65364);
}
.consent-screen :focus-visible {
  outline: 2px solid var(--m-link, var(--m-accent-a));
  outline-offset: 4px;
}
@media (max-width: 420px) {
  .consent-screen {
    width: calc(100% - 28px);
    padding: 24px 20px;
  }
}
@media (max-width: 350px) {
  .consent-screen {
    padding-inline: 16px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .consent-screen * {
    transition: none;
  }
}
</style>
