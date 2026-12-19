import { ref, computed } from 'vue'
import { userApi, userAuthApi } from '@/api'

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

  const validateSession = async () => {
    try {
      const res = await userApi.getMe()
      isLoggedIn.value = true
      localStorage.setItem('user_logged_in', 'true')
      return res.data
    } catch (error) {
      if (error.status === 401) {
        isLoggedIn.value = false
        localStorage.removeItem('user_logged_in')
      }
      throw error
    }
  }

  const logout = async () => {
    // Keep the client state when the server could not revoke the session.
    // Clearing it here would make the UI claim logout succeeded while the
    // HttpOnly cookie remained valid.
    try {
      await userAuthApi.logout()
    } catch (error) {
      // A server-confirmed 401 means this cookie can no longer authorize.
      if (error.status === 401) {
        isLoggedIn.value = false
        localStorage.removeItem('user_logged_in')
      }
      throw error
    }
    isLoggedIn.value = false
    localStorage.removeItem('user_logged_in')
  }

  return {
    isLoggedIn,
    sendCode,
    verifyCode,
    validateSession,
    logout,
  }
}
