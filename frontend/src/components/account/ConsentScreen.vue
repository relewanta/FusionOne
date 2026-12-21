<template>
  <div class="account-ui ac-auth auth-fusion consent-page">
    <header class="ac-auth-header consent-header">
      <div class="ac-brand" aria-label="КАЛИТКА VPN">
        <BrandIdentity />
      </div>
    </header>

    <main class="ac-auth-main consent-main">
      <section
        class="ac-auth-story consent-story"
        aria-labelledby="consent-title"
      >
        <h1 id="consent-title">ПЕРЕД <span>НАЧАЛОМ.</span></h1>
        <p>Пара минут на документы — и можно подключаться.</p>

        <div class="consent-art" aria-hidden="true">
          <svg viewBox="0 0 360 250" fill="none" role="presentation">
            <path
              class="consent-spark consent-spark-one"
              d="M53 69v19m-9-9h19"
            />
            <path
              class="consent-spark consent-spark-two"
              d="M304 56v15m-7-7h15"
            />
            <path class="consent-ground" d="M61 218h237" />
            <path
              class="consent-character-shadow"
              d="M112 216c8-12 22-18 39-18h48c18 0 31 6 39 18"
            />
            <path
              class="consent-body"
              d="M127 199c3-39 18-61 48-61s46 22 49 61l-23 13h-51l-23-13Z"
            />
            <path class="consent-neck" d="M160 137v-18h31v18c-8 9-22 9-31 0Z" />
            <path
              class="consent-face"
              d="M146 82c0-25 16-42 36-42s36 17 36 42v22c0 25-16 42-36 42s-36-17-36-42V82Z"
            />
            <path
              class="consent-hair"
              d="M145 83c-4-27 12-51 38-51 24 0 40 17 39 42-10-4-18-11-24-20-10 12-27 19-53 20Z"
            />
            <path
              class="consent-face-line"
              d="M160 99h1m41 0h1m-28 18c5 4 11 4 16 0"
            />
            <path
              class="consent-arm"
              d="M129 164c-17 1-27 12-31 31l-4 18m127-49c15 2 24 12 28 27"
            />
            <path
              class="consent-shield"
              d="M267 114c17 11 31 12 43 2v37c0 24-17 41-43 53-26-12-43-29-43-53v-37c12 10 26 9 43-2Z"
            />
            <path class="consent-shield-check" d="m250 151 12 12 23-25" />
          </svg>
        </div>
      </section>

      <section
        class="ac-auth-card consent-card"
        aria-label="Согласие с документами"
      >
        <p class="consent-intro">
          Ознакомьтесь с документами сервиса:
          <span v-if="links.length" class="consent-documents">
            <template v-for="(link, index) in links" :key="link.label">
              <a
                :href="link.href"
                target="_blank"
                rel="noopener noreferrer"
                @click.prevent="openDocument(link)"
                >{{ link.label }}</a><span
                v-if="index < links.length - 1"
                aria-hidden="true"
              >
                ·
              </span>
            </template>
          </span>
        </p>

        <p v-if="!ready" class="consent-notice" role="status">
          Документы пока не опубликованы. Начать пользоваться сервисом можно
          будет после их публикации. Обратитесь в поддержку.
        </p>
        <template v-else>
          <label class="consent-check">
            <input v-model="confirmed" type="checkbox" :disabled="busy" />
            <span
              >Я принимаю условия сервиса и ознакомился с политикой
              конфиденциальности.</span
            >
          </label>
          <p
            v-if="config.trial_enabled && config.trial_ready"
            class="consent-trial"
          >
            После подтверждения подключим пробный доступ на
            {{ config.trial_days }} {{ dayWord(config.trial_days)
            }}<template v-if="config.trial_bypass_gb > 0">
              и {{ config.trial_bypass_gb }} ГБ для серверов «Обход»</template
            >. Банковская карта не нужна.
          </p>
        </template>

        <p v-if="error" role="alert" class="consent-error">{{ error }}</p>
        <button
          class="ac-button ac-primary consent-primary"
          :disabled="!ready || !confirmed || busy"
          @click="$emit('accept')"
        >
          {{ busy ? 'Сохраняем подтверждение…' : 'Принимаю и продолжаю' }}
        </button>
        <button
          class="consent-decline"
          :disabled="busy"
          @click="$emit('decline')"
        >
          Не принимаю
        </button>
        <button class="consent-support" @click="$emit('support')">
          Связаться с поддержкой
        </button>
      </section>
    </main>
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import BrandIdentity from '@/components/BrandIdentity.vue'
import { dayWord } from '@/shared/lib/format'
import '@/assets/auth-fusion.css'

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
    .filter((link) => link.url)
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
function openDocument(link) {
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
.consent-page {
  width: 100%;
}

.consent-header {
  justify-content: flex-start;
}

.consent-main {
  width: min(100% - 80px, 960px);
  max-width: 960px;
  grid-template-columns: minmax(0, 1fr) minmax(360px, 0.9fr);
  gap: clamp(36px, 6vw, 76px);
  padding-block: 36px;
}

.consent-story h1 span {
  color: var(--auth-blue);
}

.consent-story > p {
  max-width: 30ch;
  margin-top: 16px;
}

.consent-art {
  width: min(100%, 360px);
  height: 230px;
  margin-top: 18px;
}

.consent-art svg {
  width: 100%;
  height: 100%;
  overflow: visible;
}

.consent-spark,
.consent-face-line,
.consent-shield-check {
  stroke-linecap: round;
  stroke-linejoin: round;
}

.consent-spark {
  stroke: var(--auth-blue);
  stroke-width: 3;
}

.consent-ground,
.consent-character-shadow {
  stroke: var(--auth-line);
  stroke-linecap: round;
  stroke-width: 3;
}

.consent-character-shadow {
  opacity: 0.7;
}

.consent-body {
  fill: var(--auth-blue);
  stroke: var(--auth-ink);
  stroke-width: 4;
  stroke-linejoin: round;
}

.consent-neck,
.consent-face {
  fill: var(--auth-surface);
  stroke: var(--auth-ink);
  stroke-width: 4;
  stroke-linejoin: round;
}

.consent-hair {
  fill: var(--auth-lime);
  stroke: var(--auth-ink);
  stroke-width: 4;
  stroke-linejoin: round;
}

.consent-face-line {
  fill: none;
  stroke: var(--auth-ink);
  stroke-width: 3;
}

.consent-arm {
  fill: none;
  stroke: var(--auth-ink);
  stroke-width: 11;
  stroke-linecap: round;
}

.consent-shield {
  fill: var(--auth-lime);
  stroke: var(--auth-ink);
  stroke-width: 4;
  stroke-linejoin: round;
}

.consent-shield-check {
  stroke: var(--auth-ink);
  stroke-width: 6;
}

.consent-card {
  width: 100%;
  padding: clamp(22px, 3vw, 34px);
}

.consent-intro {
  color: var(--auth-muted);
  font-size: 14px;
  line-height: 1.65;
}

.consent-documents a {
  color: var(--auth-blue);
  text-decoration: underline;
  text-underline-offset: 3px;
  text-decoration-thickness: 1px;
}

.consent-documents a:hover {
  text-decoration-thickness: 2px;
}

.consent-notice,
.consent-error {
  margin-top: 18px !important;
  font-size: 13px;
  line-height: 1.55;
}

.consent-check {
  display: flex;
  align-items: flex-start;
  gap: 11px;
  margin: 22px 0 0;
  color: var(--auth-ink);
  font-size: 13px;
  line-height: 1.55;
  cursor: pointer;
}

.consent-check input {
  width: 19px;
  height: 19px;
  flex: 0 0 19px;
  margin: 1px 0 0;
  padding: 0;
  accent-color: var(--auth-blue);
}

.consent-trial {
  margin-top: 12px !important;
  font-size: 12px;
}

.consent-card .consent-primary {
  width: 100%;
  margin-top: 22px;
}

.consent-card .consent-primary:disabled {
  opacity: 1;
}

.consent-decline,
.consent-support {
  display: block;
  width: 100%;
  min-height: 42px;
  margin-top: 14px;
  border: 1px solid var(--auth-line);
  border-radius: 999px;
  color: var(--auth-ink);
  background: transparent;
  font: inherit;
  font-size: 13px;
  font-weight: 700;
}

.consent-decline:hover:not(:disabled) {
  border-color: var(--auth-blue);
}

.consent-support {
  width: auto;
  min-height: 0;
  margin: 13px auto 0;
  padding: 4px 8px;
  border: 0;
  color: var(--auth-muted);
  font-size: 12px;
  font-weight: 600;
  text-decoration: underline;
  text-underline-offset: 3px;
}

.consent-card :focus-visible {
  outline: 2px solid var(--auth-blue);
  outline-offset: 4px;
}

.consent-error {
  color: #a32132 !important;
}

@media (max-width: 900px) {
  .consent-main {
    width: min(520px, calc(100% - 48px));
    gap: 10px;
    padding-block: 22px 30px;
  }

  .consent-art {
    width: min(100%, 300px);
    height: 150px;
    margin: 0 auto;
  }

  .consent-card {
    padding: 24px;
  }
}

@media (max-width: 420px) {
  .consent-main {
    width: calc(100% - 36px);
    gap: 8px;
    padding-block: 20px 24px;
  }

  .consent-art {
    height: 116px;
  }

  .consent-card {
    padding: 20px;
  }

  .consent-check {
    margin-top: 18px;
  }
}
</style>
