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
          <img class="consent-mascot" :src="consentMascot" alt="" />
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
                :aria-disabled="preview ? 'true' : undefined"
                @click.prevent="!preview && openDocument(link)"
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
import consentMascot from '@/assets/kalitka-mascot-03.webp'
import { dayWord } from '@/shared/lib/format'
import '@/assets/auth-fusion.css'

const props = defineProps({
  config: { type: Object, default: () => ({}) },
  busy: Boolean,
  error: String,
  preview: Boolean,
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
  margin: 18px auto 0;
}

.consent-mascot {
  display: block;
  width: 100%;
  height: auto;
  object-fit: contain;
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
    width: min(100%, 260px);
  }

  .consent-card {
    padding: 20px;
  }

  .consent-check {
    margin-top: 18px;
  }
}
</style>
