import { computed, ref } from 'vue'

const STORAGE_KEY = 'fusion-theme'
const isDark = ref(false)
let initialized = false

function syncDocument() {
  if (typeof document === 'undefined') return
  document.documentElement.dataset.fusionTheme = isDark.value ? 'dark' : 'light'
  const color = isDark.value ? '#101216' : '#efefec'
  for (const meta of document.querySelectorAll('meta[name="theme-color"]')) {
    meta.content = color
  }
}

function initialize() {
  if (initialized || typeof window === 'undefined') return
  initialized = true
  try {
    isDark.value = window.localStorage.getItem(STORAGE_KEY) === 'dark'
  } catch {
    isDark.value = false
  }
  syncDocument()
}

export function useFusionTheme() {
  initialize()

  function setDark(value) {
    isDark.value = Boolean(value)
    syncDocument()
    try {
      window.localStorage.setItem(STORAGE_KEY, isDark.value ? 'dark' : 'light')
    } catch {
      // Keep the current page usable when browser storage is unavailable.
    }
    if (typeof document !== 'undefined') {
      document.dispatchEvent(new Event('fusion:theme-change'))
    }
  }

  return {
    isDark: computed(() => isDark.value),
    setDark,
    toggle: () => setDark(!isDark.value),
  }
}
