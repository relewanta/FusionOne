import { ref } from 'vue'
import { webApi } from '@/api'

// Адреса лендинга и кабинета. Непустые, только если они на разных доменах
// (задан LANDING_DOMAIN в .env). Иначе '' и ссылки остаются относительными.
const landingUrl = ref('')
const userUrl = ref('')
let request = null

const load = () => {
  if (!request) {
    request = webApi.getConfig()
      .then((res) => {
        landingUrl.value = res.data?.landing_url || ''
        userUrl.value = res.data?.user_url || ''
      })
      .catch(() => {
        // Не удалось получить конфиг: остаёмся на относительных ссылках, повторим при следующем вызове
        request = null
      })
  }
  return request
}

export function useSiteUrls() {
  load()
  return { landingUrl, userUrl }
}
