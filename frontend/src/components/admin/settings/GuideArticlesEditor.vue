<template>
  <div class="articles-editor">
    <div class="articles-toolbar">
      <p class="ad-caption">
        У каждой инструкции — отдельная страница и постоянная ссылка. Публикация
        и снятие с публикации применяются после сохранения конфигурации.
      </p>
      <button
        type="button"
        class="ad-button ad-secondary"
        :disabled="articles.length >= 60 || imageUploading"
        @click="add"
      >
        Добавить инструкцию
      </button>
    </div>
    <div v-if="articles.length" class="articles-workspace">
      <nav class="articles-list" aria-label="Редактируемые инструкции">
        <button
          v-for="(item, index) in articles"
          :key="index"
          type="button"
          :aria-pressed="index === selected"
          :disabled="imageUploading"
          @click="selectArticle(index)"
        >
          <strong>{{ item.title || 'Без названия' }}</strong
          ><small>{{
            item.published ? 'Публикация включена' : 'Черновик'
          }}</small>
        </button>
      </nav>
      <section
        v-if="current"
        class="article-editor"
        aria-label="Редактор инструкции"
      >
        <header class="article-editor-actions">
          <span>{{ selected + 1 }} / {{ articles.length }}</span
          ><button
            type="button"
            class="ad-button ad-secondary"
            :aria-pressed="preview"
            :disabled="imageUploading"
            @click="preview = !preview"
          >
            {{
              preview ? 'Редактировать текст' : 'Предпросмотр статьи'
            }}</button
          ><button
            type="button"
            class="ad-button ad-danger"
            :disabled="imageUploading"
            @click="removeOpen = true"
          >
            Удалить инструкцию
          </button>
        </header>
        <label class="article-field"
          >Заголовок<input
            v-model="current.title"
            type="text"
            maxlength="160"
            placeholder="Happ на iPhone: подключение VPN"
        /></label>
        <div class="article-editor-grid">
          <label class="article-field"
            >Раздел<input
              v-model="current.category"
              type="text"
              maxlength="80"
              placeholder="Например, iPhone и iPad"
              list="guide-categories" /></label
          ><label class="article-field"
            >Адрес страницы<input
              v-model="current.slug"
              :readonly="!isNew && savedSlugs.includes(current.slug)"
              type="text"
              maxlength="80"
              pattern="[a-z0-9]+(-[a-z0-9]+)*"
          /></label>
        </div>
        <datalist id="guide-categories">
          <option
            v-for="category in categories"
            :key="category"
            :value="category"
          />
        </datalist>
        <p class="ad-caption">
          Адрес: /guides/{{ current.slug }}. После сохранения адрес
          закрепляется, чтобы отправленные ссылки продолжали работать.
        </p>
        <label class="article-field"
          >Краткое описание<textarea
            v-model="current.summary"
            rows="2"
            maxlength="500"
            placeholder="Что пользователь сможет сделать по этой инструкции"
          />
        </label>
        <label class="article-publish"
          ><input v-model="current.published" type="checkbox" /><span
            >Опубликовать инструкцию после сохранения</span
          ></label
        >
        <CopyGuideLink :url="url" :disabled="!canShare" />
        <p v-if="!canShare" class="ad-caption">
          Чтобы отправить рабочую ссылку, опубликуйте инструкцию и сохраните
          конфигурацию.
        </p>
        <GuideImageUploader
          :key="uploadKey"
          :disabled="libraryBusy"
          @uploaded="imageInserted"
          @busy-change="imageBusy"
        />
        <div v-if="preview" class="article-preview">
          <h2>{{ current.title }}</h2>
          <p>{{ current.summary }}</p>
          <GuideContent :body="current.body" admin-preview />
        </div>
        <template v-else>
          <label class="article-field"
            >Текст инструкции<textarea
              v-model="current.body"
              ref="bodyInput"
              class="article-body"
              rows="18"
              maxlength="30000"
              placeholder="## Установите приложение&#10;&#10;1. Откройте магазин приложений.&#10;2. Установите Happ.&#10;&#10;[Ссылка на приложение](https://...)"
            />
          </label>
          <p class="ad-caption">
            До 30 000 символов. Поддерживаются ## заголовки, нумерованные шаги,
            списки, **выделение**, ссылки [текст](https://...) и изображения
            отдельной строкой ![описание](https://...). HTML не выполняется.
          </p></template
        >
      </section>
    </div>
    <div v-else class="ad-caption">
      Инструкций пока нет. Создайте первую, добавьте текст и включите
      публикацию.
    </div>
    <GuideImageLibrary
      :articles="articles"
      :saved-articles="savedArticles"
      :refresh-token="imageRefresh"
      :disabled="uploadBusy"
      @busy-change="libraryBusy = $event"
      @insert="imageInserted"
    />
    <AdminConfirm
      v-model="removeOpen"
      title="Удалить инструкцию?"
      description="После сохранения статья исчезнет с сайта, а её ссылка перестанет открываться. Можно вместо удаления снять публикацию."
      confirm-label="Удалить инструкцию"
      @confirm="remove"
    />
  </div>
</template>
<script setup>
import { computed, ref, toRaw, nextTick, watch } from 'vue'
import { useSiteUrls } from '@/composables/useSiteUrls'
import GuideImageUploader from './GuideImageUploader.vue'
import GuideImageLibrary from './GuideImageLibrary.vue'
import { insertGuideImage } from '@/utils/guideImage'
import GuideContent from '@/features/help/components/GuideContent.vue'
import CopyGuideLink from '@/features/help/components/CopyGuideLink.vue'
import AdminConfirm from '../shared/AdminConfirm.vue'
const props = defineProps({
  modelValue: { type: Array, default: () => [] },
  savedSlugs: { type: Array, default: () => [] },
  publishedSlugs: { type: Array, default: () => [] },
  savedArticles: { type: Array, default: () => [] },
})
const emit = defineEmits(['update:modelValue', 'busy-change'])
const bodyInput = ref(null),
  uploadBusy = ref(false),
  libraryBusy = ref(false),
  imageRefresh = ref(0)
const imageUploading = computed(() => uploadBusy.value || libraryBusy.value)
watch(imageUploading, (value) => emit('busy-change', value), { flush: 'sync' })
const selected = ref(0),
  preview = ref(false),
  removeOpen = ref(false),
  { landingUrl } = useSiteUrls()
const articles = computed({
  get: () => props.modelValue,
  set: (value) => emit('update:modelValue', value),
})
const current = computed(
  () => articles.value[selected.value] || articles.value[0],
)
const uploadKeys = new WeakMap()
const uploadKey = computed(() => {
  const article = current.value && toRaw(current.value)
  if (!article) return ''
  if (!uploadKeys.has(article)) uploadKeys.set(article, crypto.randomUUID())
  return uploadKeys.get(article)
})
const fresh = new WeakSet()
const isNew = computed(() =>
  Boolean(current.value && fresh.has(toRaw(current.value))),
)
const categories = computed(() => [
  ...new Set(articles.value.map((a) => a.category).filter(Boolean)),
])
const url = computed(
  () =>
    new URL(
      '/guides/' + (current.value?.slug || ''),
      landingUrl.value || window.location.origin,
    ).href,
)
const canShare = computed(
  () =>
    current.value?.published &&
    !isNew.value &&
    props.publishedSlugs.includes(current.value.slug),
)
function imageBusy(value) {
  uploadBusy.value = value
}
async function imageInserted(asset) {
  imageRefresh.value++
  if (!current.value) return
  const body = current.value.body || ''
  const insertion = insertGuideImage(
    body,
    bodyInput.value?.selectionEnd ?? body.length,
    asset,
    asset.name,
  )
  current.value.body = insertion.body
  await nextTick()
  bodyInput.value?.setSelectionRange(insertion.cursor, insertion.cursor)
}
function selectArticle(index) {
  selected.value = index
  preview.value = false
}
function add() {
  const next = [
    ...articles.value,
    {
      slug: 'instruction-' + crypto.randomUUID().slice(0, 8),
      title: 'Новая инструкция',
      summary: '',
      category: 'Общее',
      body: '',
      published: false,
    },
  ]
  fresh.add(next[next.length - 1])
  articles.value = next
  selected.value = next.length - 1
  preview.value = false
}
function remove() {
  if (!current.value) return
  const index = articles.value.indexOf(current.value)
  articles.value = articles.value.filter((_, i) => i !== index)
  selected.value = Math.max(0, index - 1)
  removeOpen.value = false
}
</script>
<style scoped>
.articles-editor {
  display: grid;
  gap: 22px;
  min-width: 0;
}
.articles-toolbar {
  display: flex;
  gap: 18px;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
}
.articles-toolbar p {
  flex: 1;
  min-width: 180px;
}
.articles-workspace {
  display: grid;
  gap: 22px;
  min-width: 0;
}
.articles-list {
  display: flex;
  overflow: auto;
  gap: 8px;
  padding-bottom: 6px;
}
.articles-list button {
  flex: 0 0 185px;
  display: grid;
  gap: 7px;
  text-align: left;
  padding: 14px;
  border: 1px solid var(--admin-kit-line-soft, var(--ad-line));
  border-radius: var(--admin-kit-radius-md, 12px);
  background: rgba(255, 255, 255, 0.025);
}
.articles-list button[aria-pressed='true'] {
  background: var(--admin-kit-accent-bg, rgba(174, 177, 214, 0.09));
  border-color: var(--admin-kit-accent, var(--ad-blue));
}
.articles-list strong {
  font-size: 13px;
  line-height: 1.5;
}
.articles-list small {
  font-size: 11px;
  color: var(--admin-kit-muted, var(--ad-muted));
}
.article-editor {
  display: grid;
  gap: 18px;
  min-width: 0;
}
.article-editor-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.article-editor-actions > span {
  flex: 1;
  font-size: 12px;
  color: var(--admin-kit-muted, var(--ad-muted));
}
.article-field {
  display: grid;
  gap: 8px;
  min-width: 0;
  color: var(--admin-kit-muted, var(--ad-muted));
  font-size: 12px;
}
.article-field :is(input, textarea) {
  width: 100%;
  min-width: 0;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: var(--admin-kit-radius-md, 12px);
  background: rgba(12, 13, 16, 0.72);
  color: var(--admin-kit-text, var(--ad-text));
  padding: 12px;
  font-size: 14px;
  line-height: 1.65;
  resize: vertical;
}
.article-field input[readonly] {
  color: var(--admin-kit-dim, var(--ad-muted));
}
.article-field :is(input, textarea):focus {
  outline: 2px solid var(--admin-kit-accent, var(--ad-blue));
  outline-offset: 2px;
}
.article-editor-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
}
.article-publish {
  display: flex;
  gap: 12px;
  align-items: center;
  font-size: 14px;
  line-height: 1.5;
  padding: 16px;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: 12px;
}
.article-publish input {
  width: 18px;
  height: 18px;
  flex: none;
  accent-color: var(--admin-kit-accent, var(--ad-blue));
}
.article-body {
  font-family: ui-monospace, monospace;
  min-height: 330px;
}
.article-preview {
  padding: 24px;
  background: var(--admin-kit-card, var(--ad-surface));
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: var(--admin-kit-radius-lg, 14px);
}
.article-preview > h2 {
  font-size: 27px;
  line-height: 1.3;
  color: var(--admin-kit-text, var(--ad-text));
  margin-bottom: 14px;
}
.article-preview > p {
  font-size: 14px;
  color: var(--admin-kit-muted, var(--ad-muted));
}
@media (max-width: 600px) {
  .article-editor-grid {
    grid-template-columns: 1fr;
  }
  .article-preview {
    padding: 16px;
  }
  .article-editor-actions .ad-button {
    font-size: 12px;
    padding: 10px;
  }
  .articles-toolbar > .ad-button {
    width: 100%;
  }
}
</style>
