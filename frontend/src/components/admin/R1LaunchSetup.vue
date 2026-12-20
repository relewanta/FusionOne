<template>
  <details class="ad-stack">
    <summary>Первоначальная настройка продаж</summary>
    <p>
      Документы и товары управляются отдельно от открытия продаж. Публикация
      документов не включает продажи.
    </p>
    <label
      >Файл каталога<input
        type="file"
        accept=".json,application/json"
        @change="load($event, 'catalog')"
    /></label>
    <div v-if="catalog">
      <p>
        Основной тариф: {{ money(catalog.initialize.offer.base_minor) }} /
        {{ catalog.initialize.offer.duration_days }} дней; дополнительное место:
        {{ money(catalog.initialize.offer.seat_rate_minor) }} за тот же период.
      </p>
      <p v-for="item in catalog.initialize.bypass" :key="item.id">
        {{ Number(item.bytes) / 1000000000 }} GB — {{ money(item.price_minor) }}
      </p>
    </div>
    <LegalDocumentsEditor />
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="status" role="status">{{ status }}</p>
    <div class="launch-actions">
      <button
        class="ad-button"
        :disabled="busy || !catalog"
        @click="initialize"
      >
        1. Создать черновой каталог
      </button>
      <button class="ad-button" :disabled="busy" @click="consent">
        Настроить согласия
      </button>
      <button
        class="ad-button"
        :disabled="busy || !catalog"
        @click="publishCatalog"
      >
        Опубликовать товары
      </button>
    </div>
    <p>
      После успешных проверок используйте действие «Изменить остановку продаж»
      ниже. При ошибке проверки направлений дождитесь обновления и повторите
      действие.
    </p>
  </details>
</template>

<script setup>
import { ref } from 'vue'
import api from '@/api'
import LegalDocumentsEditor from './LegalDocumentsEditor.vue'

const catalog = ref(null),
  busy = ref(false),
  error = ref(''),
  status = ref('')
const consentCommand = { id: crypto.randomUUID(), reason: 'owner_paid_consent' }
const commands = new Map()
const money = (value) => `${(Number(value) / 100).toFixed(2)} ₽`
async function load(event, kind) {
  error.value = ''
  try {
    const file = event.target.files?.[0]
    if (!file || file.size > 600 * 1024)
      throw new Error('Выберите подготовленный файл не более 600 КБ.')
    const data = JSON.parse(await file.text())
    if (kind === 'catalog') {
      if (
        !data.initialize?.id ||
        !data.initialize?.offer?.id ||
        !Array.isArray(data.initialize.bypass)
      )
        throw new Error('Некорректный файл каталога.')
      catalog.value = data
    }
  } catch (e) {
    catalog.value = null
    error.value = e.message || 'Не удалось прочитать файл.'
  }
}
async function run(fn, message) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  status.value = ''
  try {
    await fn()
    status.value = message
  } catch (e) {
    error.value =
      e.message || 'Действие не выполнено; проверьте готовность и повторите.'
  } finally {
    busy.value = false
  }
}
function publication(kind, id) {
  const key = `${kind}:${id}`
  if (!commands.has(key))
    commands.set(key, {
      ID: crypto.randomUUID(),
      Reason: 'owner_approved_launch',
      ExpectedRevision: 1,
      [kind === 'offer' ? 'OfferID' : 'PackageID']: id,
    })
  return { [kind]: commands.get(key) }
}
const initialize = () =>
  run(
    () => api.post('/admin/catalog/publication', catalog.value),
    'Черновой каталог создан; товары ещё не опубликованы.',
  )
const consent = () =>
  run(
    () => api.post('/admin/legal/paid-consent', consentCommand),
    'Согласия настроены; бесплатный trial выключен.',
  )
const publishCatalog = () =>
  run(async () => {
    await api.post(
      '/admin/catalog/publication',
      publication('offer', catalog.value.initialize.offer.id),
    )
    for (const item of catalog.value.initialize.bypass)
      await api.post(
        '/admin/catalog/publication',
        publication('bypass', item.id),
      )
  }, 'Товары опубликованы; продажи остаются закрытыми до отдельного действия.')
</script>

<style scoped>
details,
label {
  display: grid;
  gap: 10px;
}
summary {
  cursor: pointer;
  font-weight: 600;
}
.launch-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}
input {
  max-width: 100%;
}
</style>
