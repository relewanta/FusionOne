import { ref, computed } from 'vue'
import { userAuthApi } from '@/api'

const isLoggedIn = ref(localStorage.getItem('user_logged_in') === 'true')

if (typeof window !== 'undefined') {
  window.addEventListener('storage', (event) => {
    if (event.key === 'user_logged_in') {
      isLoggedIn.value = event.newValue === 'true'
    }
  })
}

export function useUserAuth() {
  const sendCode = async (email) => {
    const res = await userAuthApi.sendCode(email)
    return res.data
  }

  const verifyCode = async (email, code) => {
    const res = await userAuthApi.verifyCode(email, code)
    if (res.data.success) {
      isLoggedIn.value = true
      localStorage.setItem('user_logged_in', 'true')
      return res.data
    }
    throw new Error('Неверный ответ сервера')
  }

  const logout = async () => {
    try {
      await userAuthApi.logout()
    } catch (e) {} // Игнорируем ошибку сети
    
    isLoggedIn.value = false
    localStorage.removeItem('user_logged_in')
  }

  return {
    isLoggedIn,
    sendCode,
    verifyCode,
    logout,
  }
}
