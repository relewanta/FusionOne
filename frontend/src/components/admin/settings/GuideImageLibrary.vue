<template>
  <details class="guide-image-library" @toggle="toggle">
    <summary>Библиотека изображений <span>Просмотр и очистка</span></summary>
    <div v-if="opened" class="library-content">
      <p class="ad-caption">
        Здесь все загруженные картинки инструкций. Чтобы удалить используемую
        картинку, уберите её ссылку из всех статей и черновиков, сохраните
        конфигурацию и обновите список. Удаление файла применяется сразу.
      </p>
      <div class="library-toolbar">
        <label
          >Показать
          <select
            v-model="filter"
            aria-label="Фильтр изображений"
            @change="page = 0"
          >
            <option value="all">Все изображения</option>
            <option value="unused">Неиспользуемые</option>
          </select>
        </label>
        <button
          type="button"
          class="ad-button ad-secondary"
          :disabled="loading || busy || disabled"
          @click="load"
        >
          Обновить список
        </button>
      </div>
      <p v-if="loading" role="status" class="ad-caption">
        Загружаем изображения…
      </p>
      <p v-if="loadError" class="ad-inline-error" role="alert">
        {{ loadError }}
      </p>
      <template v-if="loaded && !loadError">
        <p class="ad-caption">
          {{ images.length }} из {{ limitCount }} изображений ·
          {{ size(bytes) }} из {{ size(limitBytes) }}
        </p>
        <p v-if="message" role="status" class="library-success">
          {{ message }}
        </p>
        <p v-if="!filtered.length" class="ad-caption">
          {{
            filter === 'unused'
              ? 'Неиспользуемых изображений нет.'
              : 'Загруженных изображений пока нет.'
          }}
        </p>
        <ul v-else class="library-list" aria-label="Загруженные изображения">
          <li v-for="item in visible" :key="item.id" :data-image-id="item.id">
            <a
              v-if="!item.deleting"
              :href="guideImagePreview(item.url)"
              target="_blank"
              rel="noopener noreferrer"
              class="library-thumbnail"
              aria-label="Открыть изображение"
            >
              <img
                :src="guideImagePreview(item.url)"
                alt=""
                loading="lazy"
                decoding="async"
                width="64"
                height="64"
              />
            </a>
            <span
              v-else
              class="library-thumbnail library-pending"
              aria-hidden="true"
              >…</span
            >
            <div class="library-info">
              <strong
                >{{ item.width }} × {{ item.height }} ·
                {{ size(item.size) }}</strong
              >
              <small
                >{{ date(item.created_at) }} · {{ item.id.slice(0, 8) }}</small
              >
              <p v-if="item.deleting">
                Удаление не завершено. Повторите попытку.
              </p>
              <p v-else-if="item.used_in.length">
                В сохранённых статьях:
                {{ item.used_in.map((a) => a.title || a.slug).join(', ') }}
              </p>
              <p v-else-if="inDraft(item)">
                Есть в текущем тексте. Уберите ссылку перед удалением.
              </p>
              <p v-else>Не используется в инструкциях</p>
            </div>
            <div class="library-actions">
              <button
                type="button"
                class="ad-button ad-secondary"
                :disabled="
                  disabled || busy || item.deleting || !articles.length
                "
                @click="$emit('insert', { ...item, name: 'Изображение' })"
              >
                Вставить в текст
              </button>
              <button
                type="button"
                class="ad-button ad-danger"
                :disabled="disabled || busy || !canRemove(item)"
                :aria-label="`Удалить изображение ${item.id.slice(0, 8)}`"
                @click="askRemove(item)"
              >
                {{ item.deleting ? 'Повторить удаление' : 'Удалить с сервера' }}
              </button>
            </div>
          </li>
        </ul>
        <div v-if="filtered.length > pageSize" class="library-pages">
          <button
            type="button"
            class="ad-button ad-secondary"
            :disabled="page === 0 || busy"
            @click="page--"
          >
            Назад
          </button>
          <span
            >{{ page + 1 }} / {{ Math.ceil(filtered.length / pageSize) }}</span
          >
          <button
            type="button"
            class="ad-button ad-secondary"
            :disabled="(page + 1) * pageSize >= filtered.length || busy"
            @click="page++"
          >
            Далее
          </button>
        </div>
      </template>
    </div>
    <AdminConfirm
      v-model="confirmOpen"
      title="Удалить изображение с сервера?"
      description="Файл будет удалён без возможности восстановления. Сохранённые статьи и черновики проверяются перед удалением. Это действие не требует сохранения конфигурации."
      confirm-label="Удалить с сервера"
      :busy="busy"
      :error="deleteError"
      @confirm="remove"
    />
  </details>
</template>
<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { adminSettingsApi } from '@/api'
import { guideImagePreview } from '@/utils/guideImage'
import AdminConfirm from '../shared/AdminConfirm.vue'
const props = defineProps({
  articles: { type: Array, default: () => [] },
  refreshToken: { type: Number, default: 0 },
  savedArticles: { type: Array, default: () => [] },
  disabled: Boolean,
})
const emit = defineEmits(['busy-change', 'insert'])
const opened = ref(false),
  loaded = ref(false),
  loading = ref(false),
  busy = ref(false)
const images = ref([]),
  bytes = ref(0),
  limitBytes = ref(512 * 1024 * 1024),
  limitCount = ref(2000)
const filter = ref('all'),
  page = ref(0),
  pageSize = 12
const loadError = ref(''),
  deleteError = ref(''),
  message = ref(''),
  confirmOpen = ref(false),
  target = ref(null)
let controller,
  alive = true
const draftImageIDs = computed(
  () =>
    new Set(
      props.articles.flatMap((article) =>
        [
          ...(article.body || '').matchAll(
            /\/api\/(?:web|admin)\/guide-images\/([a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12})/gi,
          ),
        ].map((match) => match[1].toLowerCase()),
      ),
    ),
)
function inDraft(item) {
  return draftImageIDs.value.has(item.id)
}
const canRemove = (item) => !item.used_in.length && !inDraft(item)
const filtered = computed(() =>
  images.value.filter((item) => filter.value === 'all' || canRemove(item)),
)
const visible = computed(() =>
  filtered.value.slice(page.value * pageSize, (page.value + 1) * pageSize),
)
watch(
  () => filtered.value.length,
  () => {
    page.value = Math.min(
      page.value,
      Math.max(0, Math.ceil(filtered.value.length / pageSize) - 1),
    )
  },
)
async function load() {
  if (busy.value || !alive) return
  controller?.abort()
  controller = new AbortController()
  const signal = controller.signal
  loading.value = true
  loadError.value = ''
  try {
    const { data } = await adminSettingsApi.getGuideImages(signal)
    if (signal.aborted || !alive) return
    if (!Array.isArray(data?.images))
      throw Error('Список изображений не получен. Повторите попытку.')
    images.value = data.images
    bytes.value = data.bytes
    limitBytes.value = data.limit_bytes
    limitCount.value = data.limit_count
    loaded.value = true
  } catch (e) {
    if (!signal.aborted && alive)
      loadError.value = e.message || 'Не удалось загрузить изображения.'
  } finally {
    if (!signal.aborted && alive) loading.value = false
  }
}
function toggle(event) {
  // Nested disclosure widgets must not change the library's own state.
  if (event.target !== event.currentTarget) return
  opened.value = event.target.open
  if (opened.value) load()
}
watch(
  () => [props.refreshToken, props.savedArticles],
  () => {
    if (opened.value) load()
  },
)
function askRemove(item) {
  if (!canRemove(item) || props.disabled || busy.value) return
  target.value = item
  deleteError.value = ''
  confirmOpen.value = true
}
async function remove() {
  if (!target.value || busy.value || props.disabled) return
  if (!canRemove(target.value)) {
    deleteError.value =
      'Изображение есть в тексте. Уберите ссылку и сохраните конфигурацию.'
    return
  }
  busy.value = true
  emit('busy-change', true)
  message.value = ''
  deleteError.value = ''
  controller?.abort()
  loading.value = false
  const item = target.value
  let refresh = false
  try {
    await adminSettingsApi.deleteGuideImage(item.id,item.revision)
    if (!alive) return
    images.value = images.value.filter((image) => image.id !== item.id)
    bytes.value = Math.max(0, bytes.value - item.size)
    confirmOpen.value = false
    message.value = 'Изображение удалено с сервера. Место освобождено.'
  } catch (e) {
    if (!alive) return
    deleteError.value =
      e.message || 'Не удалось удалить изображение. Повторите попытку.'
    refresh = true
  } finally {
    busy.value = false
    if (alive) {
      emit('busy-change', false)
      if (refresh) await load()
    }
  }
}
function size(value) {
  return value >= 1024 * 1024
    ? `${(value / (1024 * 1024)).toLocaleString('ru-RU', { maximumFractionDigits: 1 })} МБ`
    : `${Math.max(1, Math.ceil(value / 1024))} КБ`
}
function date(value) {
  return new Date(value).toLocaleDateString('ru-RU', {
    day: 'numeric',
    month: 'short',
    year: 'numeric',
  })
}
onBeforeUnmount(() => {
  alive = false
  controller?.abort()
  emit('busy-change', false)
})
</script>
<style scoped>
.guide-image-library {
  min-width: 0;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: var(--admin-kit-radius-lg, 14px);
  background: var(--admin-kit-card, var(--ad-surface));
}
summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 18px;
  cursor: pointer;
  font-size: 14px;
  color: var(--admin-kit-text, var(--ad-text));
  list-style: none;
}
summary::-webkit-details-marker {
  display: none;
}
summary:focus-visible {
  outline: 2px solid var(--admin-kit-accent, var(--ad-blue));
  outline-offset: 2px;
  border-radius: 10px;
}
summary::after {
  content: '';
  width: 8px;
  height: 8px;
  flex: none;
  border-right: 1.5px solid currentColor;
  border-bottom: 1.5px solid currentColor;
  transform: rotate(45deg) translateY(-2px);
  transition: transform 150ms ease;
}
.guide-image-library[open] > summary::after {
  transform: rotate(225deg) translate(-2px, -1px);
}
summary span {
  display: inline-block;
  margin-left: auto;
  font-size: 12px;
  color: var(--admin-kit-muted, var(--ad-muted));
  text-align: right;
}
.library-content {
  padding: 0 18px 18px;
  display: grid;
  gap: 16px;
  min-width: 0;
}
.library-toolbar,
.library-pages {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}
.library-toolbar label {
  flex: 1;
  display: grid;
  gap: 8px;
  font-size: 12px;
  color: #aeb9c8;
  min-width: 150px;
}
.library-toolbar select {
  background: rgba(12, 13, 16, 0.72);
  color: var(--admin-kit-text, var(--ad-text));
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: var(--admin-kit-radius-md, 12px);
  padding: 12px;
  font-size: 14px;
}
.library-list {
  list-style: none;
  margin: 0;
  padding: 0;
  min-width: 0;
}
.library-list li {
  display: grid;
  grid-template-columns: 64px minmax(0, 1fr);
  align-items: start;
  gap: 12px;
  padding: 16px 0;
  border-top: 1px solid var(--admin-kit-line-soft, var(--ad-line));
  min-width: 0;
}
.library-thumbnail {
  width: 64px;
  height: 64px;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: var(--admin-kit-radius-sm, 9px);
  overflow: hidden;
  background: var(--admin-kit-bg, var(--ad-bg));
}
.library-thumbnail img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.library-pending {
  display: grid;
  place-items: center;
}
.library-info {
  display: grid;
  gap: 7px;
  min-width: 0;
}
.library-info strong {
  font-size: 13px;
  color: var(--admin-kit-text, var(--ad-text));
}
.library-info small,
.library-info p {
  font-size: 12px;
  line-height: 1.6;
  color: var(--admin-kit-muted, var(--ad-muted));
  overflow-wrap: anywhere;
}
.library-actions {
  grid-column: 1 / -1;
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.library-actions button {
  min-height: 44px;
  font-size: 12px;
}
.library-pages {
  justify-content: center;
  font-size: 13px;
}
.library-success {
  color: #aadfc6;
  font-size: 13px;
}
@media (max-width: 480px) {
  .library-content {
    padding: 0 12px 12px;
  }
  summary {
    padding: 16px 12px;
  }
  summary span { display: none; }
  .library-actions button {
    flex: 1;
  }
}
</style>
