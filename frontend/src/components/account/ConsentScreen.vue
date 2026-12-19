<template>
  <section class="consent-screen" aria-labelledby="consent-title">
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
      class="consent-primary"
      :disabled="!ready || !confirmed || busy"
      @click="$emit('accept')"
    >
      {{ busy ? 'Сохраняем подтверждение…' : 'Принимаю и продолжаю' }}
    </button>
    <button class="consent-decline" :disabled="busy" @click="$emit('decline')">
      Не принимаю
    </button>
    <button class="consent-support" @click="$emit('support')">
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
  width: min(100% - 36px, 480px);
  margin: 32px auto;
  padding: 28px 24px;
  border: 1px solid #b9daf522;
  border-radius: 28px;
  background: linear-gradient(145deg, #222a34, #181c23);
  box-shadow: inset 0 1px 0 #ffffff08;
  color: #f5f7ff;
  box-sizing: border-box;
}
.consent-mark {
  width: 54px;
  height: 54px;
  display: grid;
  place-items: center;
  background: #b9daf510;
  border: 1px solid #b9daf529;
  border-radius: 18px;
  color: #c5e2f7;
}
.consent-eyebrow {
  font-size: 11px;
  letter-spacing: 0.12em;
  margin-top: 24px;
  color: #aabacb;
}
.consent-screen h1 {
  font-size: 32px;
  line-height: 1.15;
  letter-spacing: -0.04em;
  margin: 10px 0 16px;
}
.consent-screen p {
  font-size: 14px;
  line-height: 1.65;
  color: #bec7d4;
}
.consent-documents {
  display: grid;
  margin: 25px 0;
  border-top: 1px solid #ffffff10;
}
.consent-documents a {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  min-height: 54px;
  padding: 12px 0;
  border-bottom: 1px solid #ffffff10;
  color: #dceeff;
  text-decoration: none;
  background: none;
  border: 0;
  border-bottom: 1px solid #ffffff10;
  text-align: left;
  font: inherit;
  font-size: 14px;
  cursor: pointer;
}
.consent-documents a svg {
  flex: none;
}
.consent-check {
  display: flex;
  gap: 12px;
  align-items: flex-start;
  font-size: 14px;
  line-height: 1.6;
  margin: 22px 0;
}
.consent-check input {
  width: 19px;
  height: 19px;
  flex: 0 0 19px;
  accent-color: #a7d5f3;
  margin-top: 3px;
}
.consent-screen .consent-trial {
  font-size: 12px;
}
.consent-primary {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  width: 100%;
  min-height: 52px;
  border-radius: 100px;
  margin-top: 22px;
  background: linear-gradient(120deg, #fff, #e4f1ff);
  color: #172c42;
  font-size: 14px;
  font-weight: 600;
  padding: 12px 16px;
}
.consent-primary:disabled {
  opacity: 0.45;
  cursor: default;
}
.consent-decline,
.consent-support {
  display: block;
  width: 100%;
  min-height: 44px;
  padding: 10px;
  font-size: 13px;
  color: #b9c8d7;
}
.consent-support {
  text-decoration: underline;
  text-underline-offset: 3px;
}
.consent-screen .consent-error {
  color: #f3bacb;
}
.consent-screen :focus-visible {
  outline: 2px solid #b4d8f2;
  outline-offset: 4px;
}
@media (max-width: 350px) {
  .consent-screen {
    padding: 24px 18px;
    width: calc(100% - 24px);
  }
}
</style>
