<script setup>
import { ref, onMounted } from 'vue'
import api from '@/api'

const state = ref(null)
const busy = ref(false)
const error = ref('')
async function load() {
  state.value = null
  error.value = ''
  try {
    const response = await api.get('/admin/trial-switch')
    state.value = response.data
    return true
  } catch {
    error.value =
      'Не удалось прочитать сохранённое состояние trial. Переключатель недоступен.'
    return false
  }
}
async function toggle() {
  if (!state.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    await api.post('/admin/trial-switch', {
      id: crypto.randomUUID(),
      enabled: !state.value.enabled,
      revision: state.value.revision,
    })
    if (!(await load())) {
      error.value =
        'Сервер принял изменение, но новое состояние не удалось перечитать. Обновите страницу перед дальнейшими действиями.'
    }
  } catch {
    state.value = null
    error.value =
      'Не удалось сохранить trial. Обновите состояние и проверьте доступность настройки.'
  } finally {
    busy.value = false
  }
}
onMounted(load)
</script>
<template>
  <div class="sales-inline-control">
    <span>Бесплатный trial</span>
    <button
      v-if="state"
      type="button"
      class="sales-inline-switch"
      role="switch"
      aria-label="Бесплатный trial"
      :aria-checked="state.enabled"
      :disabled="busy"
      @click="toggle"
    >
      {{ state.enabled ? 'Включён' : 'Выключен' }}
    </button>
    <div v-if="error" role="alert">
      <p>{{ error }}</p>
      <button type="button" :disabled="busy" @click="load">
        Перечитать состояние
      </button>
    </div>
  </div>
</template>
