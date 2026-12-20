import { computed, shallowRef } from 'vue'

const STORAGE_KEY = 'fusion-theme'
const mode = shallowRef('system')
const systemDark = shallowRef(false)
let initialized = false
let mediaQuery = null
let telegram = null

const isDark = computed(
  () => mode.value === 'dark' || (mode.value === 'system' && systemDark.value),
)

function syncDocument() {
  if (typeof document === 'undefined') return

  const dark = isDark.value
  const root = document.documentElement
  root.dataset.fusionTheme = dark ? 'dark' : 'light'
  root.classList.toggle('dark', dark)
  if (telegram) root.dataset.miniTheme = dark ? 'dark' : 'light'

  const color = dark ? '#101216' : '#efefec'
  for (const meta of document.querySelectorAll('meta[name="theme-color"]')) {
    meta.content = color
  }
  telegram?.setHeaderColor?.(color)
  telegram?.setBackgroundColor?.(color)
}

function readSystemTheme(fallback = false) {
  const scheme = window.Telegram?.WebApp?.colorScheme
  if (scheme === 'dark' || scheme === 'light') return scheme === 'dark'
  const media = window.matchMedia?.('(prefers-color-scheme: dark)')
  return typeof media?.matches === 'boolean' ? media.matches : fallback
}

function publishThemeChange() {
  syncDocument()
  if (typeof document !== 'undefined') {
    document.dispatchEvent(new Event('fusion:theme-change'))
  }
}

function syncSystemTheme() {
  if (mode.value !== 'system') return
  systemDark.value = readSystemTheme(systemDark.value)
  publishThemeChange()
}

function initialize() {
  if (initialized || typeof window === 'undefined') return
  initialized = true

  let savedMode = null
  try {
    savedMode = window.localStorage.getItem(STORAGE_KEY)
  } catch {
    // System preference remains available when storage is blocked.
  }
  mode.value =
    savedMode === 'dark' || savedMode === 'light' ? savedMode : 'system'

  const bootstrap = window.__fusionThemeBootstrap
  systemDark.value =
    typeof bootstrap?.systemDark === 'boolean'
      ? bootstrap.systemDark
      : readSystemTheme(Boolean(bootstrap?.systemDark))
  telegram = window.Telegram?.WebApp || null
  syncDocument()

  mediaQuery = window.matchMedia?.('(prefers-color-scheme: dark)') || null
  mediaQuery?.addEventListener?.('change', syncSystemTheme)
  telegram?.onEvent?.('themeChanged', syncSystemTheme)
}

function setDark(value) {
  initialize()
  mode.value = value ? 'dark' : 'light'
  try {
    window.localStorage.setItem(STORAGE_KEY, mode.value)
  } catch {
    // Keep the selected theme for the current page when storage is unavailable.
  }
  publishThemeChange()
}

function setSystem() {
  initialize()
  mode.value = 'system'
  try {
    window.localStorage.removeItem(STORAGE_KEY)
  } catch {
    // System preference remains active for the current page.
  }
  syncSystemTheme()
}

function refresh() {
  initialize()
  syncDocument()
}

export function useFusionTheme() {
  initialize()

  return {
    isDark,
    setDark,
    setSystem,
    refresh,
    toggle: () => setDark(!isDark.value),
  }
}
