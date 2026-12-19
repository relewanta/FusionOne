import { ref } from 'vue'
import api from '@/api'
import {resetMiniappData} from './useMiniappData'

const isAuthenticated = ref(false)
const isLoading = ref(true)
const authError = ref('')

export function useTelegramAuth() {
  const authenticate = async () => {
    resetMiniappData()
    isLoading.value = true
    authError.value = ''

    try {
      // Получаем initData от Telegram клиента
      const initData = window.Telegram?.WebApp?.initData

      if (!initData) {
        throw new Error('Telegram initData отсутствует. Откройте приложение внутри Telegram.')
      }

      // Отправляем на наш новый безопасный эндпоинт
      const res = await api.post('/auth/telegram/miniapp', { initData })
      
      if (res.data.success) {
        isAuthenticated.value = true
      } else {
        throw new Error('Не удалось авторизоваться')
      }
    } catch (err) {
      authError.value = err.response?.data?.error || err.message || 'Ошибка авторизации'
      isAuthenticated.value = false
    } finally {
      isLoading.value = false
    }
  }

  return {
    isAuthenticated,
    isLoading,
    authError,
    authenticate
  }
}
