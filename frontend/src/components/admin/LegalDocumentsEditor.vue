<template>
  <section class="legal-editor" aria-labelledby="legal-editor-title">
    <h4 id="legal-editor-title">Юридические документы</h4>
    <p class="ad-caption">
      Черновик сохраняется отдельно. Публикация создаёт неизменяемую редакцию,
      обновляет ссылки и не открывает продажи.
    </p>

    <div v-if="loading" role="status">Загрузка документов…</div>
    <template v-else>
      <fieldset :disabled="busy || Boolean(historyBundle)">
        <legend>Сведения о продавце</legend>
        <label
          >Наименование продавца<input
            v-model="draft.seller.name"
            maxlength="4096"
        /></label>
        <p class="ad-caption">
          Форма: самозанятый (НПД). Для публикации нужны фактический порядок
          расчётов и возвратов.
        </p>
        <label
          >Контакт для обращений<input
            v-model="draft.seller.contact"
            maxlength="4096"
        /></label>
        <label
          >Порядок расчётов<textarea
            v-model="draft.seller.settlement_process"
            rows="3"
            maxlength="4096"
          />
        </label>
        <label
          >Порядок ручного возврата<textarea
            v-model="draft.seller.manual_refund_process"
            rows="3"
            maxlength="4096"
          />
        </label>
      </fieldset>

      <fieldset :disabled="busy || Boolean(historyBundle)">
        <legend>Тексты документов</legend>
        <label
          >Условия сервиса<textarea
            v-model="draft.terms"
            rows="10"
            maxlength="262144"
          />
        </label>
        <label
          >Правила использования<textarea
            v-model="draft.rules"
            rows="10"
            maxlength="262144"
          />
        </label>
        <label
          >Политика конфиденциальности<textarea
            v-model="draft.privacy"
            rows="10"
            maxlength="262144"
          />
        </label>
      </fieldset>

      <p v-if="dirty" class="ad-caption">Есть несохранённые изменения.</p>
      <p v-else-if="draftRevision" class="ad-caption">Черновик сохранён.</p>
      <div class="legal-actions">
        <button
          type="button"
          class="ad-button ad-secondary"
          :disabled="busy || Boolean(historyBundle)"
          @click="saveDraft"
        >
          Сохранить черновик
        </button>
        <button
          type="button"
          class="ad-button ad-secondary"
          :disabled="busy"
          @click="togglePreview"
        >
          {{ preview ? 'Скрыть предпросмотр' : 'Предпросмотр' }}
        </button>
        <button
          v-if="historyBundle"
          type="button"
          class="ad-button ad-secondary"
          :disabled="busy"
          @click="historyBundle = null"
        >
          Вернуться к черновику
        </button>
      </div>

      <section
        v-if="preview"
        class="legal-preview"
        aria-label="Предпросмотр документов"
      >
        <template v-if="previewBundle">
          <h5>{{ previewBundle.seller.name || 'Продавец не указан' }}</h5>
          <p>Контакт: {{ previewBundle.seller.contact || 'не указан' }}</p>
          <h5>Порядок расчётов</h5>
          <pre>{{
            previewBundle.seller.settlement_process || 'Не указан.'
          }}</pre>
          <h5>Порядок возврата</h5>
          <pre>{{
            previewBundle.seller.manual_refund_process || 'Не указан.'
          }}</pre>
          <h5>Условия сервиса</h5>
          <pre>{{ previewBundle.terms || 'Текст пока не заполнен.' }}</pre>
          <h5>Правила использования</h5>
          <pre>{{ previewBundle.rules || 'Текст пока не заполнен.' }}</pre>
          <h5>Политика конфиденциальности</h5>
          <pre>{{ previewBundle.privacy || 'Текст пока не заполнен.' }}</pre>
        </template>
      </section>

      <fieldset
        class="legal-confirm"
        :disabled="busy || !canPublish || Boolean(historyBundle)"
      >
        <legend>Подтверждение владельца</legend>
        <label
          ><input v-model="confirmed" type="checkbox" /> Я проверил эту редакцию
          и подтверждаю её публикацию от имени владельца.</label
        >
        <button
          type="button"
          class="ad-button"
          :disabled="
            busy || !canPublish || !confirmed || Boolean(historyBundle)
          "
          @click="publish"
        >
          Опубликовать редакцию
        </button>
      </fieldset>

      <details class="legal-history">
        <summary>
          История опубликованных редакций ({{ history.length }})
        </summary>
        <p v-if="!history.length" class="ad-caption">
          Опубликованных редакций пока нет.
        </p>
        <ol>
          <li v-for="item in history" :key="item.version">
            <strong>{{
              item.current ? 'Текущая редакция' : 'Опубликованная редакция'
            }}</strong>
            <time :datetime="item.published_at">{{
              new Date(item.published_at).toLocaleString()
            }}</time>
            <code>{{ item.version }}</code>
            <button
              type="button"
              class="ad-button ad-secondary"
              :disabled="busy"
              @click="openHistory(item.version)"
            >
              Предпросмотр редакции
            </button>
            <p v-for="kind in documentKinds" :key="kind.key">
              <a
                :href="publicUrl(item.urls[kind.key])"
                target="_blank"
                rel="noopener noreferrer"
                >{{ kind.label }}</a
              >
            </p>
          </li>
        </ol>
      </details>
    </template>

    <p v-if="error" role="alert" class="legal-error">{{ error }}</p>
    <p v-if="status" role="status">{{ status }}</p>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import api from '@/api'

const documentKinds = [
  { key: 'terms', label: 'Условия сервиса' },
  { key: 'rules', label: 'Правила использования' },
  { key: 'privacy', label: 'Политика конфиденциальности' },
]
const emptyBundle = () => ({
  seller: {
    name: '',
    form: 'self_employed',
    contact: '',
    settlement_process: '',
    manual_refund_process: '',
    approval_ref: '',
  },
  terms: '',
  rules: '',
  privacy: '',
})
const draft = reactive(emptyBundle())
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const status = ref('')
const preview = ref(false)
const confirmed = ref(false)
const draftRevision = ref('')
const initialSnapshot = ref('')
const currentRevision = ref(0)
const publicLandingUrl = ref('')
const history = ref([])
const historyBundle = ref(null)
const previewBundle = computed(() => historyBundle.value || draft)
const dirty = computed(() => snapshot(draft) !== initialSnapshot.value)
const canPublish = computed(
  () =>
    !dirty.value &&
    Boolean(draftRevision.value) &&
    Boolean(
      draft.seller.name.trim() &&
      draft.seller.contact.trim() &&
      draft.seller.settlement_process.trim() &&
      draft.seller.manual_refund_process.trim() &&
      draft.terms.trim() &&
      draft.rules.trim() &&
      draft.privacy.trim(),
    ),
)

function snapshot(bundle) {
  const copy = JSON.parse(JSON.stringify(bundle))
  copy.seller.approval_ref = ''
  return JSON.stringify(copy)
}
function takeDraft(bundle) {
  Object.assign(draft, emptyBundle(), bundle, {
    seller: { ...emptyBundle().seller, ...bundle.seller, approval_ref: '' },
  })
  initialSnapshot.value = snapshot(draft)
}
async function load() {
  loading.value = true
  error.value = ''
  try {
    const [{ data: saved }, { data: editions }, { data: publicConfig }] =
      await Promise.all([
        api.get('/admin/legal/draft'),
        api.get('/admin/legal/revisions'),
        api.get('/web/config'),
      ])
    takeDraft(saved.bundle || emptyBundle())
    draftRevision.value = saved.revision || ''
    currentRevision.value = editions.current_revision || 0
    history.value = editions.items || []
    publicLandingUrl.value = publicConfig.landing_url || ''
  } catch (e) {
    error.value = e.message || 'Не удалось загрузить документы.'
  } finally {
    loading.value = false
  }
}
async function saveDraft() {
  if (busy.value || !dirty.value) return
  busy.value = true
  error.value = ''
  status.value = ''
  try {
    const { data } = await api.put('/admin/legal/draft', {
      bundle: { ...draft, seller: { ...draft.seller, approval_ref: '' } },
      expected_revision: draftRevision.value,
    })
    draftRevision.value = data.revision
    initialSnapshot.value = snapshot(draft)
    status.value = 'Черновик сохранён.'
    confirmed.value = false
  } catch (e) {
    error.value =
      e.message || 'Не удалось сохранить черновик. Обновите данные и повторите.'
  } finally {
    busy.value = false
  }
}
function togglePreview() {
  preview.value = !preview.value
}
async function openHistory(version) {
  busy.value = true
  error.value = ''
  try {
    const { data } = await api.get(`/admin/legal/revisions/${version}`)
    historyBundle.value = data.bundle
    preview.value = true
  } catch (e) {
    error.value = e.message || 'Не удалось загрузить редакцию.'
  } finally {
    busy.value = false
  }
}
function publicUrl(path) {
  if (!path) return '#'
  return new URL(path, publicLandingUrl.value || window.location.origin).href
}
async function publish() {
  if (busy.value || !canPublish.value || !confirmed.value) return
  busy.value = true
  error.value = ''
  status.value = ''
  try {
    const bundle = JSON.parse(JSON.stringify(draft))
    bundle.seller.approval_ref = `owner_ui_${crypto.randomUUID()}`
    const { data } = await api.post('/admin/legal/publication', {
      command: {
        ID: crypto.randomUUID(),
        Reason: 'owner_ui_confirmed_legal_publication',
        ExpectedRevision: currentRevision.value,
      },
      bundle,
      confirmed: true,
    })
    currentRevision.value = data.revision
    confirmed.value = false
    status.value =
      'Редакция опубликована; действующая версия и публичные ссылки обновлены.'
    await load()
  } catch (e) {
    error.value =
      e.message ||
      'Публикация не выполнена. Проверьте владельца, MFA и текущую редакцию.'
  } finally {
    busy.value = false
  }
}
watch(
  () => snapshot(draft),
  () => {
    confirmed.value = false
  },
)
onMounted(load)
</script>

<style scoped>
.legal-editor {
  display: grid;
  gap: 12px;
  margin-block: 18px;
}
.legal-editor h4,
.legal-editor h5,
.legal-editor p {
  margin: 0;
}
.legal-editor fieldset,
.legal-preview,
.legal-history {
  display: grid;
  gap: 10px;
  min-width: 0;
  padding: 14px;
  border: 1px solid var(--admin-border, #ffffff24);
  border-radius: 12px;
}
.legal-editor label {
  display: grid;
  gap: 6px;
}
.legal-editor input:not([type='checkbox']),
.legal-editor textarea {
  width: 100%;
  box-sizing: border-box;
  padding: 9px 10px;
  border: 1px solid var(--admin-border, #ffffff35);
  border-radius: 8px;
  background: var(--admin-surface, #171b22);
  color: inherit;
  font: inherit;
}
.legal-editor textarea {
  resize: vertical;
  font-family: inherit;
}
.legal-editor :is(input, textarea, button, summary, a):focus-visible {
  outline: 2px solid #9bd5ff;
  outline-offset: 2px;
}
.legal-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.legal-confirm {
  margin-top: 8px;
}
.legal-confirm label {
  display: flex;
  align-items: flex-start;
}
.legal-preview pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font: inherit;
}
.legal-history ol {
  display: grid;
  gap: 12px;
  margin: 0;
  padding-left: 22px;
}
.legal-history li {
  display: grid;
  gap: 6px;
  overflow-wrap: anywhere;
}
.legal-history time {
  color: inherit;
}
.legal-error {
  color: #ffb4b4;
}
</style>
