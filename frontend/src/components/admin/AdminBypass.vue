<template>
  <section class="tf-stack" aria-label="Настройки обходного трафика">
    <p v-if="loadError" class="tf-error" role="alert">
      {{ loadError }}
      <button type="button" class="tf-text-button" @click="load">
        Повторить загрузку обхода
      </button>
    </p>
    <div v-if="loading && !loaded" class="tf-empty" role="status">
      Загружаем пакеты и настройки…
    </div>
    <template v-if="loaded">
      <form class="tf-stack tf-bypass-config" @submit.prevent="saveConfig">
        <fieldset :disabled="settingsBusy" class="tf-stack">
          <label class="tf-switch-row">
            <input
              class="tf-switch-input"
              type="checkbox"
              v-model="config.enabled"
            />
            <span class="tf-switch-control" aria-hidden="true"></span>
            <span class="tf-switch-copy">
              <span class="tf-switch-title">
                <strong>Включить обходной трафик</strong>
                <AdminTooltip label="Об обходном трафике">
                  Разрешает покупку и использование обхода. При выключении обход
                  перестаёт работать; купленный объём сохраняется. Чтобы
                  остановить только новые продажи, скройте пакеты.
                </AdminTooltip>
              </span>
            </span>
          </label>
          <fieldset class="tf-squad-fieldset">
            <legend class="tf-field-title tf-squad-legend">
              <span>Обходные группы серверов (сквады)</span>
              <AdminTooltip label="Обходные группы серверов">
                <p>
                  Выбрано: {{ config.squad_ids.length }}. Группы задают
                  доступные серверы, не цену тарифа.
                </p>
                <p>
                  Прямые и обходные группы должны использовать разные inbounds в
                  Remnawave. Конечные ноды могут быть общими.
                </p>
              </AdminTooltip>
            </legend>
            <SquadPicker
              v-model="config.squad_ids"
              :options="squads"
              :blocked="directSquads"
              blocked-label="Входит в основную подписку — исключите из обхода"
              :show-summary="false"
              :loading="squadsLoading"
              :error="squadsError"
              @retry="$emit('retry-squads')"
            />
          </fieldset>
        </fieldset>
        <p v-if="settingsError" class="tf-error" role="alert">
          {{ settingsError }}
        </p>
        <p v-if="message" class="tf-success" role="status">{{ message }}</p>
        <button
          class="tf-button tf-primary"
          :disabled="settingsBusy || !configDirty"
        >
          {{ settingsBusy ? 'Сохраняем…' : 'Сохранить настройки обхода' }}
        </button>
      </form>
      <div class="tf-pack-grid">
        <article v-for="p in packages" :key="p.id" class="tf-package">
          <div class="tf-between">
            <span
              class="tf-badge"
              :class="p.is_active ? 'selling' : 'hidden'"
              >{{
                p.is_active
                  ? savedConfig.enabled
                    ? 'В продаже'
                    : 'Готов к продаже'
                  : 'Скрыт'
              }}</span
            >
          </div>
          <div class="tf-package-metrics">
            <div>
              <span>Объём</span>
              <h3>{{ money(p.traffic_bytes / 1e9) }} <small>ГБ</small></h3>
            </div>
            <div>
              <span>Цена</span>
              <strong>{{ money(p.price) }} ₽</strong>
              <small
                >{{ money(p.price / (p.traffic_bytes / 1e9)) }} ₽ за ГБ</small
              >
            </div>
          </div>
          <button
            type="button"
            class="tf-button tf-secondary"
            :aria-label="'Изменить пакет ' + p.name"
            @click="editPackage(p)"
          >
            Изменить пакет<AppIcon name="sliders" :size="16" />
          </button>
          <button
            v-if="p.is_active"
            type="button"
            class="tf-button tf-secondary"
            @click="hidePackage(p)"
          >
            Скрыть пакет
          </button>
          <span v-if="p.is_active" class="tf-caption"
            >Изменения сохранят статус «В продаже»</span
          >
          <button
            v-if="!p.is_active"
            type="button"
            class="tf-button tf-secondary"
            :disabled="publishingPackageId === p.id || !!publishingPackageId"
            :aria-label="
              'Опубликовать пакет ' + p.name + ' для всех покупателей'
            "
            @click="publishPackage(p)"
          >
            {{ publishingPackageId === p.id ? 'Публикуем…' : 'Опубликовать' }}
          </button>
          <p v-if="publicationErrors[p.id]" class="tf-error" role="alert">
            {{ publicationErrors[p.id] }}
          </p>
        </article>
      </div>
    </template>
    <BaseModal
      :model-value="!!packageForm"
      :busy="packageBusy"
      @update:model-value="requestClose"
      :title="
        packageForm?.isNew
          ? 'Новый пакет'
          : 'Пакет ' + (packageForm?.originalName || 'трафика')
      "
      max-width="md"
      panel-class="tariff-editor"
    >
      <form
        v-if="packageForm"
        @submit.prevent="savePackage"
        class="tf-stack"
        novalidate
      >
        <div v-if="discard" class="tf-warning-box" role="alert">
          <strong>Есть несохранённые изменения</strong>
          <div class="tf-actions">
            <button
              type="button"
              class="tf-button tf-secondary"
              @click="discard = false"
            >
              Продолжить редактирование</button
            ><button
              type="button"
              class="tf-button tf-danger"
              @click="discardPackageChanges"
            >
              Закрыть без сохранения
            </button>
          </div>
        </div>
        <fieldset :disabled="packageBusy" class="tf-stack">
          <label class="tf-field"
            ><span>Название</span
            ><input v-model="packageForm.name" maxlength="100"
          /></label>
          <div class="tf-two-fields">
            <label class="tf-field"
              ><span>Объём, ГБ</span
              ><input
                v-model="packageForm.gb"
                type="number"
                min="1"
                max="1000000"
                step="1" /></label
            ><label class="tf-field"
              ><span>Цена, ₽</span
              ><input v-model="packageForm.price" inputmode="decimal"
            /></label>
          </div>
          <p class="tf-caption">
            Черновик скрыт. Публикация выполняется отдельно через подтверждённое
            действие Owner; после публикации условия пакета неизменяемы.
          </p>
        </fieldset>
        <p class="tf-caption">
          1 ГБ = 1 000 000 000 байт. Изменение объёма и цены применяется к новым
          покупкам.
        </p>
        <p v-if="packageError" class="tf-error" role="alert">
          {{ packageError }}
        </p>
        <button class="tf-button tf-primary" :disabled="packageBusy">
          {{
            packageBusy ? 'Сохраняем…' : 'Сохранить пакет ' + packageForm.name
          }}
        </button>
      </form>
    </BaseModal>
  </section>
</template>
<script setup>
import { computed, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { adminBypassApi } from '@/api'
import BaseModal from '@/components/ui/BaseModal.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import AdminTooltip from './shared/AdminTooltip.vue'
import SquadPicker from './tariffs/SquadPicker.vue'
import {
  decimal,
  money,
  newId,
  uuidPattern,
} from '@/features/admin-tariffs/model/catalog'
const props = defineProps({
  squads: { type: Array, default: () => [] },
  squadsLoading: Boolean,
  squadsError: String,
  directSquads: { type: Array, default: () => [] },
})
const emit = defineEmits([
  'config-saved',
  'retry-squads',
  'dirty-change',
  'busy-change',
])
const config = ref({ enabled: false, squad_ids: [] }),
  savedConfig = ref({ enabled: false, squad_ids: [] }),
  packages = ref([]),
  loaded = ref(false),
  loading = ref(false),
  loadError = ref(''),
  settingsBusy = ref(false),
  settingsError = ref(''),
  message = ref('')
const configDirty = computed(
  () => JSON.stringify(config.value) !== JSON.stringify(savedConfig.value),
)
const packageForm = ref(null),
  packageInitial = ref(''),
  packageBusy = ref(false),
  packageError = ref(''),
  discard = ref(false)
const publishingPackageId = ref(''),
  publicationErrors = ref({})
const publicationCommands = new Map()
const packageDirty = computed(
  () =>
    packageForm.value &&
    JSON.stringify(packageForm.value) !== packageInitial.value,
)
watch(
  () => Boolean(configDirty.value || packageDirty.value),
  (value) => emit('dirty-change', value),
  { immediate: true },
)
watch(
  () => Boolean(settingsBusy.value || packageBusy.value),
  (value) => emit('busy-change', value),
  { immediate: true },
)
async function load() {
  if (loading.value) return
  loading.value = true
  loadError.value = ''
  try {
    const { data } = await adminBypassApi.get()
    if (
      typeof data?.config?.enabled !== 'boolean' ||
      !Array.isArray(data.config.squad_ids) ||
      typeof data.config.revision !== 'string' ||
      !data.config.revision ||
      !Array.isArray(data.packages)
    )
      throw Error('Не удалось получить полный список настроек обхода.')
    savedConfig.value = structuredClone(data.config)
    config.value = structuredClone(data.config)
    packages.value = data.packages
    loaded.value = true
    emit('config-saved', data.config)
  } catch (e) {
    loadError.value = e.message
  } finally {
    loading.value = false
  }
}
async function saveConfig() {
  if (settingsBusy.value || !loaded.value || !configDirty.value) return
  settingsError.value = ''
  message.value = ''
  if (
    config.value.enabled &&
    (props.squadsLoading ||
      props.squadsError ||
      !config.value.squad_ids.length ||
      config.value.squad_ids.some((id) => !uuidPattern.test(id)))
  ) {
    settingsError.value =
      'Для продажи выберите обходные группы из загруженного списка панели.'
    return
  }
  if (
    config.value.enabled &&
    config.value.squad_ids.some(
      (id) =>
        props.directSquads.includes(id) ||
        !props.squads.some((s) => s.id === id),
    )
  ) {
    settingsError.value =
      'Выберите существующие обходные группы, не входящие в подписки.'
    return
  }
  settingsBusy.value = true
  const data = {
    enabled: config.value.enabled,
    squad_ids: [...config.value.squad_ids],
    expected_revision: savedConfig.value.revision,
  }
  try {
    const { data: result } = await adminBypassApi.saveConfig(data)
    if (
      typeof result?.config?.enabled !== 'boolean' ||
      !Array.isArray(result.config.squad_ids) ||
      typeof result.config.revision !== 'string' ||
      !result.config.revision
    )
      throw Error('Настройки сохранены; перечитайте состояние обхода.')
    config.value = structuredClone(result.config)
    savedConfig.value = structuredClone(result.config)
    message.value = 'Настройки обхода сохранены'
    emit('config-saved', result.config)
  } catch (e) {
    settingsError.value = e.message
  } finally {
    settingsBusy.value = false
  }
}
function editPackage(p = null) {
  packageForm.value = p
    ? { ...p, originalName: p.name, gb: p.traffic_bytes / 1e9, isNew: false }
    : {
        id: newId(),
        name: '',
        gb: 10,
        price: 10,
        is_active: false,
        isNew: true,
      }
  packageInitial.value = JSON.stringify(packageForm.value)
  packageError.value = ''
  discard.value = false
}
function openNewPackage() {
  editPackage()
}
function requestClose(value) {
  if (value || packageBusy.value) return
  if (packageDirty.value) {
    discard.value = true
    return
  }
  packageForm.value = null
}
function discardPackageChanges() {
  packageForm.value = null
  discard.value = false
}
async function savePackage() {
  if (packageBusy.value || !packageForm.value) return
  packageError.value = ''
  message.value = ''
  const p = packageForm.value,
    price = decimal(p.price),
    gb = Number(p.gb)
  if (
    !p.name.trim() ||
    [...p.name.trim()].length > 100 ||
    !Number.isInteger(gb) ||
    gb < 1 ||
    gb > 1e6 ||
    !Number.isFinite(price) ||
    price < 0 ||
    price > 1e9 ||
    price <= 0
  ) {
    packageError.value =
      'Проверьте название, целый объём от 1 до 1 000 000 ГБ и положительную цену с точностью до копеек.'
    return
  }
  packageBusy.value = true
  const body = {
    name: p.name.trim(),
    traffic_bytes: gb * 1e9,
    price,
    is_active: Boolean(p.is_active),
    expected_revision: p.isNew ? 'new' : p.revision || '',
  }
  try {
    const { data } = await adminBypassApi.savePackage(p.id, body)
    if (data?.id !== p.id)
      throw Error(
        'Сервер не подтвердил сохранение пакета. Обновите список перед повторной попыткой.',
      )
    const record = data
    const index = packages.value.findIndex((item) => item.id === p.id)
    if (index >= 0) packages.value[index] = record
    else packages.value.push(record)
    packages.value.sort((a, b) => a.traffic_bytes - b.traffic_bytes)
    message.value = 'Пакет ' + body.name + ' сохранён'
    packageForm.value = null
  } catch (e) {
    packageError.value = e.message
  } finally {
    packageBusy.value = false
  }
}
async function hidePackage(p) {
  if (publishingPackageId.value) return
  publishingPackageId.value = p.id
  try {
    await adminBypassApi.savePackage(p.id, {
      ...p,
      expected_revision: p.revision,
      is_active: false,
      hide: true,
    })
    await load()
    message.value = 'Пакет скрыт для новых покупок'
  } catch (e) {
    publicationErrors.value = { ...publicationErrors.value, [p.id]: e.message }
  } finally {
    publishingPackageId.value = ''
  }
}
async function publishPackage(p) {
  if (publishingPackageId.value || !p?.id || p.is_active) return
  if (!savedConfig.value.enabled) {
    publicationErrors.value = {
      ...publicationErrors.value,
      [p.id]:
        'Сначала включите обход и сохраните настройки; пакет останется скрытым.',
    }
    return
  }
  if (
    !window.confirm(
      `Опубликовать пакет «${p.name}»? Он станет виден и доступен для покупки всем посетителям.`,
    )
  )
    return
  const revision = Number(p.revision)
  if (!Number.isSafeInteger(revision) || revision < 1) {
    publicationErrors.value = {
      ...publicationErrors.value,
      [p.id]: 'Не удалось проверить версию пакета. Обновите список.',
    }
    return
  }
  if (!publicationCommands.has(p.id)) publicationCommands.set(p.id, newId())
  publishingPackageId.value = p.id
  publicationErrors.value = { ...publicationErrors.value, [p.id]: '' }
  try {
    await adminBypassApi.publishPackage(
      p.id,
      revision,
      publicationCommands.get(p.id),
    )
    await load()
    if (loadError.value) {
      publicationErrors.value = {
        ...publicationErrors.value,
        [p.id]:
          'Публикация подтверждена, но перечитать каталог не удалось. Обновите список; не создавайте дубликат пакета.',
      }
      return
    }
    publicationCommands.delete(p.id)
    message.value = 'Пакет опубликован и доступен покупателям'
  } catch (e) {
    publicationErrors.value = {
      ...publicationErrors.value,
      [p.id]:
        e.message ||
        'Результат публикации неизвестен. Обновите список перед повторной попыткой.',
    }
  } finally {
    publishingPackageId.value = ''
  }
}
function beforeUnload(event) {
  if (
    configDirty.value ||
    packageDirty.value ||
    packageBusy.value ||
    settingsBusy.value
  ) {
    event.preventDefault()
    event.returnValue = ''
  }
}
onMounted(() => {
  load()
  window.addEventListener('beforeunload', beforeUnload)
})
onBeforeUnmount(() => window.removeEventListener('beforeunload', beforeUnload))
defineExpose({ openNewPackage })
</script>
