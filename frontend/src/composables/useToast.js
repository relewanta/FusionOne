import { ref } from 'vue'

const toasts = ref([])
let toastIdCounter = 0
const MAX_TOASTS = 3 // Ограничиваем количество тостов на экране

export function useToast() {
  const showToast = (msg, isErr = false, duration = 4000) => {
    const id = toastIdCounter++
    
    toasts.value.push({ id, msg, isErr })

    // Если тостов больше максимума, удаляем самый старый
    if (toasts.value.length > MAX_TOASTS) {
      toasts.value.shift()
    }

    setTimeout(() => {
      removeToast(id)
    }, duration)
  }

  const removeToast = (id) => {
    toasts.value = toasts.value.filter((t) => t.id !== id)
  }

  return {
    toasts,
    showToast,
    removeToast,
  }
}
