import { subscriptionQuote } from '@/features/billing/model/pricing'
import { computed, onMounted, onBeforeUnmount, nextTick, ref, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate, useRouter } from 'vue-router'
import { adminTariffsApi } from '@/api'
import { useToast } from '@/composables/useToast'
import {
  decimal,
  newId,
  normalizeSquads,
  payload,
  tariffDraft,
  tariffErrors,
} from '../model/catalog'

export function useTariffCatalog() {
  const { showToast } = useToast()
  const router = useRouter(),
    bypassDirty = ref(false),
    bypassBusy = ref(false),
    leaveNotice = ref(false)
  let leaveTarget = null,
    allowLeave = false
  const tab = ref('plans'),
    filter = ref('all'),
    search = ref(''),
    tariffs = ref([]),
    loaded = ref(false),
    loading = ref(false),
    listError = ref('')
  const availableSquads = ref([]),
    squadsLoading = ref(false),
    squadsError = ref(''),
    policy = ref({ enabled: false, squad_ids: [] }),
    policyLoaded = ref(false)
  const directSquads = computed(() => [
    ...new Set(tariffs.value.flatMap((t) => t.squad_uuids || [])),
  ])
  const filters = [
    { id: 'all', label: 'Все' },
    { id: 'active', label: 'В продаже' },
    { id: 'hidden', label: 'Скрытые' },
  ]
  const filtered = computed(() =>
    tariffs.value
      .filter(
        (t) =>
          (filter.value === 'all' ||
            t.is_active === (filter.value === 'active')) &&
          [t.name, t.description]
            .join(' ')
            .toLowerCase()
            .includes(search.value.toLowerCase()),
      )
      .sort(
        (a, b) =>
          a.sort_order - b.sort_order ||
          a.duration_days - b.duration_days ||
          a.id.localeCompare(b.id),
      ),
  )
  const modalOpen = ref(false),
    editingId = ref(null),
    form = ref({}),
    originalWasActive = ref(false),
    saving = ref(false),
    submitted = ref(false),
    saveError = ref(''),
    discard = ref(false),
    initial = ref(''),
    previewDevices = ref(3),
    previewDiscount = ref(0)
  const deleteTarget = ref(null),
    deleting = ref(false),
    deleteError = ref('')
  const publishingId = ref(''),
    publicationErrors = ref({})
  const publicationCommands = new Map()
  watch(deleteTarget, () => {
    deleteError.value = ''
  })
  const dirty = computed(
    () =>
      modalOpen.value && JSON.stringify(payload(form.value)) !== initial.value,
  )
  const errors = computed(() => {
    if (!submitted.value) return {}
    const e = tariffErrors(form.value)
    if (form.value.is_active) {
      if (squadsLoading.value || squadsError.value || !policyLoaded.value)
        e.squad_uuids =
          'Дождитесь загрузки групп и настроек обхода. Скрытый тариф можно сохранить без публикации.'
      else if (
        form.value.squad_uuids.some((id) => policy.value.squad_ids.includes(id))
      )
        e.squad_uuids = 'Обходные группы не должны входить в основную подписку.'
      else if (
        form.value.squad_uuids.some(
          (id) => !availableSquads.value.some((s) => s.id === id),
        )
      )
        e.squad_uuids =
          'Некоторые выбранные группы отсутствуют в панели. Уберите их перед продажей.'
    }
    return e
  })
  const previewPrice = computed(() => {
    const base = decimal(form.value.price),
      extra = decimal(form.value.extra_device_price),
      discount = Number(previewDiscount.value),
      count = Math.max(
        Number(form.value.included_devices) || 1,
        previewDevices.value,
      )
    if (
      !Number.isFinite(base) ||
      !Number.isFinite(extra) ||
      !Number.isInteger(discount) ||
      discount < 0 ||
      discount > 100
    )
      return NaN
    return subscriptionQuote(
      {
        price: base,
        included_devices: Number(form.value.included_devices),
        extra_device_price: extra,
      },
      count,
      discount,
    ).amount
  })
  watch(
    () => form.value.included_devices,
    (n) => {
      if (previewDevices.value < Number(n)) previewDevices.value = Number(n)
    },
  )
  async function fetchTariffs() {
    if (loading.value) return
    loading.value = true
    listError.value = ''
    try {
      const { data } = await adminTariffsApi.getTariffs()
      if (!Array.isArray(data))
        throw Error('Сервер вернул неверный список тарифов.')
      tariffs.value = data
      loaded.value = true
    } catch (e) {
      listError.value = e.message || 'Не удалось загрузить тарифы.'
    } finally {
      loading.value = false
    }
  }
  async function fetchSquads() {
    if (squadsLoading.value) return
    squadsLoading.value = true
    squadsError.value = ''
    try {
      const { data } = await adminTariffsApi.getSquads()
      availableSquads.value = normalizeSquads(data)
    } catch {
      squadsError.value =
        'Не удалось загрузить группы серверов. Существующий выбор сохранён.'
    } finally {
      squadsLoading.value = false
    }
  }
  function groupSummary(t) {
    return (t.squad_uuids || [])
      .map(
        (id) =>
          availableSquads.value.find((s) => s.id === id)?.name ||
          'Группа ' + id.slice(0, 8),
      )
      .join(', ')
  }
  function openModal(t = null, copy = false) {
    editingId.value = t && !copy ? t.id : null
    originalWasActive.value = Boolean(t && !copy && t.is_active)
    form.value = tariffDraft(tariffs.value, t, copy)
    initial.value = JSON.stringify(payload(form.value))
    submitted.value = false
    saveError.value = ''
    discard.value = false
    previewDevices.value = Number(form.value.included_devices)
    previewDiscount.value = 0
    modalOpen.value = true
  }
  function requestClose(value) {
    if (value || saving.value) return
    if (dirty.value) {
      discard.value = 'close'
      return
    }
    modalOpen.value = false
  }
  function reloadRequest() {
    discard.value = 'reload'
  }
  async function confirmDiscard() {
    if (discard.value !== 'reload') {
      discard.value = false
      modalOpen.value = false
      return
    }
    discard.value = false
    saving.value = true
    try {
      const { data } = await adminTariffsApi.getTariffs()
      if (!Array.isArray(data)) throw Error('Неверный ответ сервера.')
      const saved = data.find(
        (t) => t.id === (editingId.value || form.value.id),
      )
      if (!saved)
        throw Error(
          'Сохранённый тариф не найден. Ваш черновик остаётся в редакторе.',
        )
      tariffs.value = data
      openModal(saved)
      showToast('Загружена сохранённая версия')
    } catch (e) {
      saveError.value = e.message
    } finally {
      saving.value = false
    }
  }
  async function submitTariff() {
    if (saving.value) return
    submitted.value = true
    saveError.value = ''
    if (Object.keys(errors.value).length) {
      showToast('Проверьте отмеченные поля', true)
      await nextTick()
      document.querySelector('.tariff-editor [aria-invalid="true"]')?.focus()
      return
    }
    saving.value = true
    try {
      const { data } = editingId.value
        ? await adminTariffsApi.updateTariff(
            editingId.value,
            payload(form.value),
          )
        : await adminTariffsApi.createTariff(payload(form.value))
      if (!data?.id)
        throw Error(
          'Сервер не подтвердил сохранение. Обновите список перед повторной попыткой.',
        )
      const index = tariffs.value.findIndex((t) => t.id === data.id)
      if (index >= 0) tariffs.value[index] = data
      else tariffs.value.push(data)
      showToast(editingId.value ? 'Тариф обновлён' : 'Тариф создан')
      modalOpen.value = false
      initial.value = JSON.stringify(payload(form.value))
    } catch (e) {
      saveError.value =
        e.message ||
        'Не удалось сохранить тариф. Черновик сохранён в редакторе.'
    } finally {
      saving.value = false
    }
  }
  async function confirmDelete() {
    if (deleting.value || !deleteTarget.value) return
    deleting.value = true
    deleteError.value = ''
    try {
      await adminTariffsApi.deleteTariff(
        deleteTarget.value.id,
        deleteTarget.value.revision,
      )
      tariffs.value = tariffs.value.filter(
        (t) => t.id !== deleteTarget.value.id,
      )
      deleteTarget.value = null
      showToast('Тариф удалён')
    } catch (e) {
      deleteError.value = e.message
    } finally {
      deleting.value = false
    }
  }
  async function publishTariff(tariff) {
    if (publishingId.value || !tariff?.id || tariff.is_active) return
    const approved = window.confirm(
      `Опубликовать «${tariff.name}»? Тариф станет виден и доступен для покупки всем посетителям.`,
    )
    if (!approved) return
    const revision = Number(tariff.revision)
    if (!Number.isSafeInteger(revision) || revision < 1) {
      publicationErrors.value = {
        ...publicationErrors.value,
        [tariff.id]: 'Не удалось проверить версию тарифа. Обновите список.',
      }
      return
    }
    if (!publicationCommands.has(tariff.id))
      publicationCommands.set(tariff.id, newId())
    publishingId.value = tariff.id
    publicationErrors.value = { ...publicationErrors.value, [tariff.id]: '' }
    try {
      await adminTariffsApi.publishTariff(
        tariff.id,
        revision,
        publicationCommands.get(tariff.id),
      )
      await fetchTariffs()
      publicationCommands.delete(tariff.id)
      showToast('Тариф опубликован и доступен покупателям')
    } catch (e) {
      publicationErrors.value = {
        ...publicationErrors.value,
        [tariff.id]:
          e.message ||
          'Результат публикации неизвестен. Обновите список перед повторной попыткой.',
      }
    } finally {
      publishingId.value = ''
    }
  }
  function beforeUnload(event) {
    if (
      dirty.value ||
      saving.value ||
      deleting.value ||
      bypassDirty.value ||
      bypassBusy.value
    ) {
      event.preventDefault()
      event.returnValue = ''
    }
  }
  function protectRoute(to) {
    if (allowLeave) return true
    if (saving.value || deleting.value || bypassBusy.value) {
      showToast('Дождитесь завершения сохранения', true)
      return false
    }
    if (dirty.value || bypassDirty.value) {
      leaveTarget = to
      leaveNotice.value = true
      return false
    }
    return true
  }
  function confirmLeave() {
    leaveNotice.value = false
    allowLeave = true
    router.push(leaveTarget)
  }
  onBeforeRouteLeave(protectRoute)
  onBeforeRouteUpdate((to, from) =>
    to.query.tab === from.query.tab ? true : protectRoute(to),
  )
  onMounted(() => {
    fetchTariffs()
    fetchSquads()
    window.addEventListener('beforeunload', beforeUnload)
  })
  onBeforeUnmount(() =>
    window.removeEventListener('beforeunload', beforeUnload),
  )

  function setBypassPolicy(config) {
    policy.value = config
    policyLoaded.value = true
  }

  return {
    tab,
    openModal,
    tariffs,
    filters,
    filter,
    search,
    loading,
    fetchTariffs,
    listError,
    loaded,
    filtered,
    groupSummary,
    deleteTarget,
    availableSquads,
    directSquads,
    squadsLoading,
    squadsError,
    bypassDirty,
    bypassBusy,
    fetchSquads,
    setBypassPolicy,
    policy,
    leaveNotice,
    confirmLeave,
    modalOpen,
    saving,
    requestClose,
    editingId,
    originalWasActive,
    submitTariff,
    discard,
    confirmDiscard,
    saveError,
    reloadRequest,
    form,
    errors,
    decimal,
    previewDevices,
    previewDiscount,
    previewPrice,
    deleting,
    deleteError,
    confirmDelete,
    publishTariff,
    publishingId,
    publicationErrors,
  }
}
