<template>
  <AccountDialog
    :model-value="modelValue"
    title="Устройства на следующий период"
    :busy="saving"
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <p v-if="loading">Загружаем условия…</p>
    <p v-else-if="error" role="alert">{{ error }}</p>
    <template v-if="view">
      <p>
        Текущий оплаченный лимит: {{ view.current_limit }}. Он сохранится до
        {{ effectiveDate }}.
      </p>
      <p v-if="view.fixed_target_limit">
        Следующее право уже закреплено. Его оплаченный лимит:
        {{ view.fixed_target_limit }}.
      </p>
      <p v-else>
        Этот выбор сохранится для следующей покупки. Новый оплаченный срок
        автоматически не создаётся.
      </p>
      <label
        >Следующий лимит
        <input
          v-model.number="target"
          type="number"
          min="3"
          :max="view.current_limit - 1"
          :disabled="saving || !!view.fixed_target_limit || !view.can_schedule"
        />
      </label>
      <p>
        Выберите остающиеся устройства: {{ selected.length }} из {{ required }}.
        Сейчас ни одно устройство отключено не будет.
      </p>
      <label v-for="device in view.devices" :key="device.id" class="ac-between">
        <span
          >Устройство #{{ device.slot }} ·
          {{
            device.slot <= 3 ? 'базовое место' : 'дополнительное место'
          }}</span
        >
        <input
          v-model="selected"
          type="checkbox"
          :value="device.id"
          :disabled="saving || !view.can_schedule"
        />
      </label>
      <button class="ac-button ac-primary" :disabled="!canSave" @click="save">
        {{ saving ? 'Сохраняем…' : 'Сохранить выбор' }}
      </button>
      <p v-if="!view.can_schedule">
        Уменьшение сейчас недоступно. Уже закреплённые права не изменяются.
      </p>
    </template>
  </AccountDialog>
</template>
<script setup>
import { computed, ref, watch } from 'vue'
import { useR1DeviceCommands } from '../composables/useR1DeviceCommands'
import AccountDialog from '@/components/account/AccountDialog.vue'
import { deviceDecreaseRequest } from '../model/device-decrease'
const commands = useR1DeviceCommands()
const props = defineProps({ modelValue: Boolean })
const emit = defineEmits(['update:modelValue', 'saved'])
const view = ref(null),
  selected = ref([]),
  target = ref(3)
const loading = ref(false),
  saving = ref(false),
  error = ref('')
let requestID = ''
const required = computed(() =>
  Math.min(view.value?.devices.length || 0, Number(target.value) || 0),
)
const effectiveDate = computed(() =>
  view.value
    ? new Intl.DateTimeFormat('ru-RU', {
        dateStyle: 'medium',
        timeStyle: 'short',
        timeZone: 'UTC',
      }).format(new Date(view.value.effective_at)) + ' UTC'
    : '',
)
const request = computed(() => {
  try {
    return deviceDecreaseRequest(
      view.value,
      target.value,
      selected.value,
      requestID,
    )
  } catch {
    return null
  }
})
const canSave = computed(
  () => !!request.value && !loading.value && !saving.value,
)
watch(
  () => props.modelValue,
  async (open) => {
    if (!open) return
    view.value = null
    error.value = ''
    selected.value = []
    loading.value = true
    try {
      const data = await commands.decrease()
      if (!props.modelValue) return
      view.value = data
      target.value =
        data.fixed_target_limit ||
        (data.plan?.period_id === data.period_id
          ? data.plan.target_limit
          : 0) ||
        Math.max(3, data.current_limit - 1)
      if (
        data.plan?.period_id === data.period_id &&
        data.plan.registry_hash === data.registry_hash
      )
        selected.value = [...data.plan.keep_device_ids]
      requestID = globalThis.crypto.randomUUID()
    } catch (e) {
      error.value = e.message || 'Условия временно недоступны.'
    } finally {
      loading.value = false
    }
  },
)
async function save() {
  if (!canSave.value) return
  saving.value = true
  error.value = ''
  try {
    await commands.saveDecrease(request.value)
    emit('saved')
    emit('update:modelValue', false)
  } catch (e) {
    error.value = e.message || 'Не удалось сохранить выбор. Обновите данные.'
  } finally {
    saving.value = false
  }
}
</script>
