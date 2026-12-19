import { ref, onUnmounted } from 'vue'
import { adminTariffsApi } from '@/api'
export function useTrialTariffs() {
  const tariffs = ref([]),
    loading = ref(false),
    error = ref('')
  let alive = true,
    request = null
  async function load() {
    if (request) return request
    loading.value = true
    error.value = ''
    request = (async () => {
      try {
        const { data } = await adminTariffsApi.getTariffs()
        if (!Array.isArray(data)) throw Error('Неполный список тарифов')
        if (alive) tariffs.value = data
      } catch {
        if (alive)
          error.value =
            'Не удалось загрузить тарифы. Повторите загрузку перед выбором серверов.'
      } finally {
        if (alive) loading.value = false
        request = null
      }
    })()
    return request
  }
  onUnmounted(() => {
    alive = false
  })
  return { tariffs, loading, error, load }
}
