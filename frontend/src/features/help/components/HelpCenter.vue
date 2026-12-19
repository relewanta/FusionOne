<template>
  <div class="help-center">
    <header class="help-header">
      <SiteLink site="landing" to="/" class="help-brand"
        ><BrandIdentity /></SiteLink
      ><SiteLink
        site="user"
        to="/dashboard"
        class="help-button help-button-small"
        >Личный кабинет <AppIcon name="arrow-up-right" :size="17"
      /></SiteLink>
    </header>
    <div class="help-layout">
      <nav class="help-navigation docs-navigation" aria-label="Инструкции">
        <RouterLink to="/guides" :aria-current="!slug ? 'page' : undefined"
          >Все инструкции <AppIcon name="devices" :size="18"
        /></RouterLink>
        <div class="docs-article-links">
          <h2>Документы</h2>
          <RouterLink
            v-for="item in publicDocuments"
            :key="item.kind"
            :to="`/documents/${item.kind}`"
            :aria-current="item.kind === legalKind ? 'page' : undefined"
            >{{ item.label }}</RouterLink
          >
        </div>
        <div class="docs-article-links">
          <template v-for="category in categories" :key="category"
            ><h2>{{ category }}</h2>
            <RouterLink
              v-for="item in articles.filter(
                (a) => (a.category || 'Общее') === category,
              )"
              :key="item.slug"
              :to="'/guides/' + item.slug"
              :aria-current="item.slug === slug ? 'page' : undefined"
              >{{ item.title }}</RouterLink
            ></template
          >
        </div>
      </nav>
      <main class="help-content">
        <ContentSkeleton
          v-if="loading && (slug || !catalog)"
          label="Загружаем инструкции…"
          :rows="3"
        />
        <div v-if="error" class="help-notice" role="alert">
          {{ error }} <button type="button" @click="reload">Повторить</button>
        </div>
        <section v-if="missing && !loading" class="help-empty">
          <h1>Инструкция не найдена</h1>
          <p>Возможно, ссылка изменилась или статья больше не опубликована.</p>
          <RouterLink to="/guides" class="help-button"
            >Все инструкции</RouterLink
          >
        </section>
        <template v-else-if="!slug && catalog">
          <header class="help-intro">
            <p class="help-eyebrow">ДОКУМЕНТАЦИЯ</p>
            <h1>Инструкции</h1>
            <p>
              Подключение, настройка и полезные возможности. Откройте нужную
              инструкцию — её ссылку можно сохранить или отправить другому
              человеку.
            </p>
          </header>
          <label class="help-search"
            ><AppIcon name="search" :size="20" /><span class="help-sr-only"
              >Найти инструкцию</span
            ><input
              v-model="query"
              type="search"
              placeholder="Название приложения, устройство или тема"
              maxlength="150"
          /></label>
          <div
            class="help-choices docs-filters"
            aria-label="Разделы инструкций"
          >
            <button type="button" :aria-pressed="!filter" @click="filter = ''">
              Все</button
            ><button
              v-for="category in categories"
              :key="category"
              type="button"
              :aria-pressed="filter === category"
              @click="filter = category"
            >
              {{ category }}
            </button>
          </div>
          <p class="help-result" role="status">
            Инструкций: {{ filtered.length }}
          </p>
          <div class="docs-catalog">
            <RouterLink
              v-for="item in filtered"
              :key="item.slug"
              :to="'/guides/' + item.slug"
              class="docs-entry"
              ><span class="help-eyebrow">{{ item.category || 'Общее' }}</span>
              <h2>{{ item.title }}</h2>
              <p v-if="item.summary">{{ item.summary }}</p>
              <span class="docs-entry-link"
                >Читать инструкцию
                <AppIcon name="arrow-right" :size="18" /></span
            ></RouterLink>
          </div>
          <section class="public-documents">
            <p class="help-eyebrow">ДОКУМЕНТЫ СЕРВИСА</p>
            <div class="docs-catalog">
              <RouterLink
                v-for="item in publicDocuments"
                :key="item.kind"
                :to="`/documents/${item.kind}`"
                class="docs-entry"
              >
                <h2>{{ item.label }}</h2>
                <span class="docs-entry-link"
                  >Читать документ <AppIcon name="arrow-right" :size="18"
                /></span>
              </RouterLink>
            </div>
          </section>
          <div v-if="!filtered.length" class="help-empty">
            <h2>
              {{
                articles.length
                  ? 'Ничего не найдено'
                  : 'Инструкции скоро появятся'
              }}
            </h2>
            <p>
              {{
                articles.length
                  ? 'Попробуйте другое название или выберите все разделы.'
                  : 'Пока вы можете воспользоваться настройкой в кабинете или написать в поддержку.'
              }}
            </p>
            <button
              v-if="articles.length"
              type="button"
              class="help-button"
              @click="clearSearch"
            >
              Сбросить поиск
            </button>
          </div>
        </template>
        <article v-else-if="article && !loading" class="docs-article">
          <RouterLink to="/guides" class="docs-back"
            >← Все инструкции</RouterLink
          >
          <header class="help-intro">
            <p class="help-eyebrow">{{ article.category || 'ИНСТРУКЦИЯ' }}</p>
            <h1>{{ article.title }}</h1>
            <p v-if="article.summary">{{ article.summary }}</p>
          </header>
          <CopyGuideLink :url="articleUrl" />
          <details v-if="headings.length" class="docs-toc">
            <summary>На этой странице</summary>
            <a
              v-for="heading in headings"
              :key="heading.id"
              :href="'#' + heading.id"
              >{{ heading.text }}</a
            >
          </details>
          <GuideContent :body="article.body" />
        </article>
        <footer class="help-contact">
          <div>
            <h2>Не получилось настроить?</h2>
            <p>Напишите нам, поможем разобраться.</p>
          </div>
          <SiteLink
            site="user"
            to="/dashboard?section=help&chat=1"
            class="help-button"
            >Написать в поддержку <AppIcon name="message" :size="18"
          /></SiteLink>
        </footer>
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
import BrandIdentity from '@/components/BrandIdentity.vue'
import { useSiteUrls } from '@/composables/useSiteUrls'
import { useHelpContent } from '../composables/useHelpContent'
import { loadPublicLegalMetadata } from '@/features/legal/composables/publicLegal'
import { normalizeSearch, guideBlocks } from '../content'
import GuideContent from './GuideContent.vue'
import CopyGuideLink from './CopyGuideLink.vue'
import '../help.css'
const route = useRoute(),
  { landingUrl } = useSiteUrls()
const { catalog, article, loading, error, missing, load } = useHelpContent()
const legalConfig = ref(null)
const publicDocuments = computed(() => {
  const config = legalConfig.value || {}
  return [
    ['terms', 'Пользовательское соглашение и оферта', config.terms_url],
    ['rules', 'Правила использования', config.rules_url],
    ['privacy', 'Политика конфиденциальности', config.privacy_url],
  ]
    .filter(([, , href]) =>
      /^\/api\/public\/legal\/[a-f0-9]{64}\/(terms|rules|privacy)$/.test(
        href || '',
      ),
    )
    .map(([kind, label]) => ({ kind, label }))
})
const legalKind = computed(() => String(route.params.kind || ''))
loadPublicLegalMetadata()
  .then((data) => {
    legalConfig.value = data
  })
  .catch(() => {})
const slug = computed(() =>
  typeof route.params.slug === 'string' ? route.params.slug : '',
)
const articles = computed(() => catalog.value?.articles || [])
const categories = computed(() => [
  ...new Set(articles.value.map((a) => a.category || 'Общее')),
])
const query = ref(''),
  filter = ref('')
const filtered = computed(() => {
  const words = normalizeSearch(query.value).split(' ').filter(Boolean)
  return articles.value.filter(
    (a) =>
      (!filter.value || (a.category || 'Общее') === filter.value) &&
      words.every((w) =>
        normalizeSearch(a.title + ' ' + a.summary + ' ' + a.category).includes(
          w,
        ),
      ),
  )
})
const headings = computed(() =>
  guideBlocks(article.value?.body).filter((b) => b.type === 'heading'),
)
const articleUrl = computed(
  () =>
    new URL('/guides/' + slug.value, landingUrl.value || window.location.origin)
      .href,
)
function clearSearch() {
  query.value = ''
  filter.value = ''
}
function reload() {
  load(slug.value)
}
watch(slug, reload, { immediate: true })
watch([article, catalog, missing], () => {
  document.title = `${article.value?.title || (missing.value ? 'Инструкция не найдена' : 'Инструкции')} — ${catalog.value?.app_name || 'Калитка VPN'}`
})
</script>
