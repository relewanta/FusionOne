<template>
  <div v-if="!online || transportUnavailable" class="pwa-network-notice" role="status" aria-live="polite">
    <span>{{ online ? 'Не удалось связаться с сервисом. Проверьте подключение.' : 'Нет подключения к интернету. Данные могут быть устаревшими.' }}</span>
    <button type="button" :disabled="!online" @click="retry">Повторить</button>
  </div>
  <div v-if="updateAvailable" class="pwa-update-notice" role="status" aria-live="polite">
    <span>Доступна новая версия приложения.</span>
    <button type="button" @click="update">Обновить</button>
    <button type="button" class="pwa-update-later" aria-label="Позже" @click="dismiss">Позже</button>
  </div>
</template>

<script setup>
import { watch } from 'vue'
import { useRoute } from 'vue-router'
import { activatePwaForRoute, activateWaitingUpdate, usePwa } from '@/composables/usePwa'

const route = useRoute()
const { online, transportUnavailable, updateAvailable } = usePwa()
watch(() => route.path, (path) => activatePwaForRoute(path), { immediate: true })

function retry() {
  window.location.reload()
}
function dismiss() {
  updateAvailable.value = false
}
function update() {
  if (!window.confirm('Сохраните изменения и завершите оплату перед перезапуском приложения. Продолжить обновление?')) return
  if (!activateWaitingUpdate()) updateAvailable.value = false
}
</script>
