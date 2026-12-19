<template>
  <div class="help-center public-legal">
    <header class="help-header">
      <SiteLink site="landing" to="/" class="help-brand">{{ brand }}</SiteLink>
      <SiteLink site="user" to="/login" class="help-button help-button-small"
        >Личный кабинет <AppIcon name="arrow-up-right" :size="17"
      /></SiteLink>
    </header>
    <div class="help-layout">
      <nav
        class="help-navigation legal-navigation"
        aria-label="Документы сервиса"
      >
        <RouterLink to="/guides">← Инструкции</RouterLink>
        <RouterLink
          v-for="item in links"
          :key="item.kind"
          :to="`/documents/${item.kind}`"
          :aria-current="item.kind === kind ? 'page' : undefined"
          >{{ item.label }}</RouterLink
        >
      </nav>
      <main class="help-content" aria-live="polite">
        <ContentSkeleton v-if="loading" label="Загружаем документ…" :rows="6" />
        <div v-else-if="error" class="help-notice" role="alert">
          {{ error }} <button type="button" @click="load">Повторить</button>
        </div>
        <article v-else-if="body" class="docs-article legal-article">
          <RouterLink to="/guides" class="docs-back"
            >← Документы и инструкции</RouterLink
          >
          <header class="help-intro">
            <p class="help-eyebrow">ДОКУМЕНТЫ СЕРВИСА</p>
            <h1>{{ title }}</h1>
            <p>
              <template v-if="publishedAt"
                >Редакция опубликована {{ dateLabel }}</template
              >
              <template v-else>Ранее принятая редакция</template>
            </p>
          </header>
          <details class="legal-version-details">
            <summary>Идентификатор редакции</summary>
            <code>{{ version }}</code>
          </details>
          <nav v-if="headings.length" class="legal-toc" aria-label="Содержание">
            <a v-for="item in headings" :key="item.id" :href="`#${item.id}`">{{
              item.text
            }}</a>
          </nav>
          <div class="legal-content" v-html="renderedWithIds"></div>
          <p v-if="version !== currentVersion" class="legal-version-note">
            Вы просматриваете ранее принятую редакцию.
          </p>
        </article>
      </main>
    </div>
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import ContentSkeleton from '@/components/feedback/ContentSkeleton.vue'
import SiteLink from '@/components/SiteLink.vue'
import { renderLegalDocument } from '../renderLegalDocument'
import { legalDocumentTitle, validLegalDocument } from '../model/publicDocument'
import {
  loadPublicLegalDocument,
  loadPublicLegalMetadata,
} from '../composables/publicLegal'
import '@/features/help/help.css'

const route = useRoute()
const config = ref(null)
const body = ref('')
const error = ref('')
const loading = ref(false)
const kind = computed(() => String(route.params.kind || ''))
const version = computed(() =>
  String(route.params.version || config.value?.legal_version || ''),
)
const currentVersion = computed(() => config.value?.legal_version || '')
const title = computed(() => legalDocumentTitle(kind.value))
const brand = computed(() => config.value?.app_name || 'Калитка VPN')
const publishedAt = computed(() =>
  version.value === currentVersion.value
    ? config.value?.legal_published_at || ''
    : '',
)
const dateLabel = computed(() => {
  const date = new Date(publishedAt.value)
  return Number.isNaN(date.valueOf())
    ? ''
    : new Intl.DateTimeFormat('ru-RU', {
        dateStyle: 'long',
        timeZone: 'UTC',
      }).format(date)
})
const rendered = computed(() => renderLegalDocument(body.value))
const headings = computed(() => {
  const parser = new DOMParser()
  const doc = parser.parseFromString(rendered.value, 'text/html')
  return [...doc.querySelectorAll('h1,h2,h3')].map((el, index) => {
    const text = el.textContent || ''
    return { id: `section-${index + 1}`, text }
  })
})
const links = computed(() =>
  [
    ['terms', 'Пользовательское соглашение'],
    ['rules', 'Правила использования'],
    ['privacy', 'Политика конфиденциальности'],
  ].map(([kind, label]) => ({ kind, label })),
)

function withHeadingIds() {
  // The source is rendered from escaped canonical Markdown; IDs are stable by heading order.
  let index = 0
  return rendered.value.replace(
    /<(h[1-3])>([\s\S]*?)<\/\1>/g,
    (all, tag, content) =>
      `<${tag} id="section-${++index}">${content}</${tag}>`,
  )
}
const renderedWithIds = computed(withHeadingIds)

async function load() {
  loading.value = true
  error.value = ''
  body.value = ''
  try {
    if (!config.value) config.value = await loadPublicLegalMetadata()
    if (!validLegalDocument(kind.value, version.value))
      throw new Error('Документ не найден.')
    const response = await loadPublicLegalDocument(version.value, kind.value)
    if (typeof response !== 'string' || !response.trim())
      throw new Error('Документ пока не опубликован.')
    body.value = response
    document.title = `${title.value} — ${brand.value}`
  } catch (cause) {
    error.value =
      cause?.message === 'Документ не найден.' ||
      cause?.message === 'Документ пока не опубликован.'
        ? cause.message
        : 'Не удалось загрузить документ. Проверьте соединение и попробуйте ещё раз.'
  } finally {
    loading.value = false
  }
}

watch(() => [route.params.kind, route.params.version], load, {
  immediate: true,
})
</script>

<style scoped>
.public-legal {
  min-height: 100dvh;
}
.legal-navigation a {
  font-size: 13px;
}
.legal-article {
  max-width: 760px;
  margin-inline: auto;
  padding: 30px;
  border: 2px solid #171717;
  border-radius: 18px;
  color: #171717;
  background: #fff;
  box-shadow: 0 6px 0 #171717;
}
.legal-article .help-intro {
  margin-bottom: 28px;
}
.legal-article .help-intro h1 {
  max-width: 22ch;
}
.legal-article .help-intro > p:last-child {
  font-size: 13px;
  color: #62666d;
}
.legal-toc {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 14px;
  padding: 0 0 18px;
  margin: 0 0 25px;
  border-bottom: 1px solid #d3d4d2;
}
.legal-toc a {
  color: #3f5ed1;
  font-size: 13px;
  text-decoration: none;
}
.legal-toc a:hover {
  color: #e2f1ff;
}
.legal-content {
  color: #34363a;
  font-family: Manrope, Inter, system-ui, sans-serif;
  font-size: 16px;
  line-height: 1.8;
  overflow-wrap: anywhere;
}
.legal-content :deep(h1),
.legal-content :deep(h2),
.legal-content :deep(h3),
.legal-content :deep(h4) {
  margin: 1.8em 0 0.65em;
  color: #171717;
  font-weight: 650;
  line-height: 1.3;
  letter-spacing: -0.02em;
  scroll-margin-top: 24px;
}
.legal-content :deep(h1) {
  font-size: 1.65rem;
}
.legal-content :deep(h2) {
  font-size: 1.35rem;
}
.legal-content :deep(h3) {
  font-size: 1.12rem;
}
.legal-content :deep(p) {
  margin: 0 0 1em;
}
.legal-content :deep(ul),
.legal-content :deep(ol) {
  padding-left: 1.5em;
  margin: 0.5em 0 1.15em;
}
.legal-content :deep(li) {
  padding-left: 0.25em;
  margin: 0.35em 0;
}
.legal-content :deep(strong) {
  color: #171717;
}
.legal-content :deep(blockquote) {
  margin: 1.2em 0;
  padding: 0.6em 0.9em;
  border-left: 4px solid #7554d8;
  border-radius: 0 10px 10px 0;
  color: #4b4561;
  background: #f2efff;
}
.legal-content :deep(a) {
  color: #3555c4;
  text-decoration: underline;
  text-underline-offset: 3px;
}
.legal-content :deep(hr) {
  height: 1px;
  border: 0;
  background: #d3d4d2;
  margin: 2em 0;
}
.legal-table-scroll {
  max-width: 100%;
  overflow-x: auto;
}
.legal-content :deep(table) {
  border-collapse: collapse;
  min-width: 100%;
  font-size: 0.9em;
}
.legal-content :deep(th),
.legal-content :deep(td) {
  padding: 10px 12px;
  border: 1px solid #d3d4d2;
  text-align: left;
  vertical-align: top;
}
.legal-content :deep(th) {
  background: #e5eaff;
  color: #171717;
}
.legal-content :deep(td) {
  background: #fff;
}
.legal-version-note {
  padding: 12px 14px;
  border: 1.5px solid #171717;
  border-radius: 12px;
  color: #4f4a64;
  background: #f2efff;
  font-size: 13px;
}
.legal-version-details {
  margin: -13px 0 24px;
  color: #555;
  font-size: 12px;
}
.legal-version-details summary {
  cursor: pointer;
}
.legal-version-details code {
  display: block;
  margin-top: 8px;
  overflow-wrap: anywhere;
  color: #3f5ed1;
  overflow-wrap: anywhere;
}
@media (max-width: 760px) {
  .public-legal .help-layout {
    padding-top: 20px;
    grid-template-columns: 1fr;
    gap: 24px;
  }
  .legal-navigation {
    position: static;
    display: flex;
    flex-direction: row;
    gap: 7px;
    padding: 0 0 6px;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .legal-navigation::-webkit-scrollbar {
    display: none;
  }
  .legal-navigation a {
    flex: none;
    min-height: 40px;
    padding: 8px 11px;
    border: 1.5px solid #171717;
    border-radius: 999px;
    color: #171717;
    background: #fff;
  }
  .legal-article {
    padding: 19px 16px;
    border-radius: 15px;
    box-shadow: 0 5px 0 #171717;
  }
  .legal-article .help-intro h1 {
    font-size: clamp(28px, 8vw, 38px);
  }
  .legal-content {
    font-size: 15px;
    line-height: 1.72;
  }
}
</style>
