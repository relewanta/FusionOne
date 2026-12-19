<script setup>
import { ref, onMounted } from 'vue'
import api from '@/api'

const state = ref(null)
const busy = ref(false)
const error = ref('')
async function load() {
  try {
    const response = await api.get('/admin/trial-switch')
    state.value = response.data
  } catch {
    error.value =
      'Настройка trial отсутствует. Требуются утверждённые условия и бюджет.'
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
    await load()
  } catch {
    error.value =
      'Не удалось изменить trial. Проверьте утверждённый бюджет и обновите страницу.'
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
    <p v-if="error" role="alert">{{ error }}</p>
  </div>
</template>
