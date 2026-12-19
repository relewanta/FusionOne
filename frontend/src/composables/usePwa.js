import { computed, ref } from 'vue'

const installRequest = ref(null)
const installed = ref(false)
const updateAvailable = ref(false)
const online = ref(typeof navigator === 'undefined' ? true : navigator.onLine)
const transportUnavailable = ref(false)
let activeApp = null
let registeredApp = null
let currentRegistration = null
let pendingInstallEvent = null
let pendingInstallApp = null
let reloadAfterUpdate = false
let listenersInstalled = false
let themeQuery = null

function isStandalone() {
  return Boolean(
    window.matchMedia?.('(display-mode: standalone)').matches ||
      window.navigator.standalone,
  )
}

function manifestURL(app) {
  let theme
  try {
    theme = app === 'account' ? window.localStorage.getItem('fusion-theme') : null
  } catch {
    theme = null
  }
  if (app === 'account') theme ||= 'light'
  else {
    theme = window.matchMedia?.('(prefers-color-scheme: light)').matches
      ? 'light'
      : 'dark'
  }
  return `/api/web/pwa/manifest?app=${app}&theme=${theme}`
}

function updateManifest(app) {
  const manifest = document.querySelector('link[rel="manifest"]')
  if (manifest && app) manifest.href = manifestURL(app)
  const appleIcon = document.querySelector('link[rel="apple-touch-icon"]')
  if (appleIcon && app) {
    appleIcon.href = `/api/web/pwa/icon?app=${app}&size=180&purpose=any&v=${app === 'admin' ? 'admin-r1' : 'current'}`
  }
  let selectedTheme = null
  try {
    if (app === 'account') selectedTheme = window.localStorage.getItem('fusion-theme') || 'light'
  } catch {
    selectedTheme = null
  }
  for (const meta of document.querySelectorAll('meta[name="theme-color"]')) {
    const light = meta.media?.includes('light')
    const dark = meta.media?.includes('dark')
    if (light || dark) meta.content = app === 'admin'
      ? (light ? '#f3f5fa' : '#111522')
      : selectedTheme ? (selectedTheme === 'dark' ? '#101216' : '#efefec')
        : (light ? '#f6f7fb' : '#09090b')
  }
}

function observeRegistration(registration) {
  currentRegistration = registration
  const checkWaiting = () => {
    if (registration.waiting && navigator.serviceWorker.controller) {
      updateAvailable.value = true
    }
  }
  checkWaiting()
  registration.addEventListener('updatefound', () => {
    const worker = registration.installing
    if (!worker) return
    worker.addEventListener('statechange', () => {
      if (worker.state === 'installed' && navigator.serviceWorker.controller) {
        updateAvailable.value = true
      }
    })
  })
}

async function registerForApp(app) {
  if (!('serviceWorker' in navigator) || !window.isSecureContext) return
  if (registeredApp === app && currentRegistration) return
  registeredApp = app
  try {
    const registration = await navigator.serviceWorker.register(
      `/pwa-sw.js?app=${app}`,
      { scope: app === 'admin' ? '/admin' : '/dashboard', updateViaCache: 'none' },
    )
    observeRegistration(registration)
  } catch {
    // Installation help remains available even where service workers are blocked.
  }
}

function installListeners() {
  if (listenersInstalled) return
  listenersInstalled = true
  installed.value = isStandalone()
  themeQuery = window.matchMedia?.('(prefers-color-scheme: light)') || null
  themeQuery?.addEventListener?.('change', () => {
    if (activeApp) updateManifest(activeApp)
  })
  document.addEventListener('fusion:theme-change', () => {
    if (activeApp) updateManifest(activeApp)
  })
  window.addEventListener('beforeinstallprompt', (event) => {
    event.preventDefault()
    pendingInstallEvent = event
    pendingInstallApp = activeApp
    if (activeApp && !isStandalone()) installRequest.value = { app: activeApp, event }
  })
  window.addEventListener('appinstalled', () => {
    installed.value = true
    installRequest.value = null
    pendingInstallEvent = null
    pendingInstallApp = null
  })
  window.addEventListener('online', () => {
    online.value = true
    transportUnavailable.value = false
    if (activeApp) currentRegistration?.update().catch(() => {})
  })
  window.addEventListener('offline', () => {
    online.value = false
  })
  window.addEventListener('fusion:network-error', () => {
    if (navigator.onLine) transportUnavailable.value = true
  })
  window.addEventListener('fusion:network-recovered', () => {
    transportUnavailable.value = false
  })
  navigator.serviceWorker?.addEventListener('controllerchange', () => {
    if (!reloadAfterUpdate) return
    reloadAfterUpdate = false
    window.location.reload()
  })
}

export function activatePwaForRoute(path) {
  if (typeof window === 'undefined') return null
  installListeners()
  const app = path === '/admin' || path === '/admin.html' || path === '/admin/mfa-recovery'
    ? 'admin'
    : path === '/dashboard' ? 'account' : null
  activeApp = app
  if (app) {
    installed.value = isStandalone()
    updateManifest(app)
    registerForApp(app)
    installRequest.value = !installed.value && pendingInstallEvent && (!pendingInstallApp || pendingInstallApp === app)
      ? { app, event: pendingInstallEvent }
      : null
  }
  return app
}

export async function promptInstall(app) {
  const request = installRequest.value
  if (!request || request.app !== app || installed.value) return false
  installRequest.value = null
  await request.event.prompt()
  const result = await request.event.userChoice
  if (pendingInstallEvent === request.event) {
    pendingInstallEvent = null
    pendingInstallApp = null
  }
  if (result?.outcome === 'accepted') installed.value = true
  return result?.outcome === 'accepted'
}

export function activateWaitingUpdate() {
  if (!currentRegistration?.waiting) return false
  reloadAfterUpdate = true
  currentRegistration.waiting.postMessage({ type: 'SKIP_WAITING' })
  return true
}

export function usePwa() {
  return {
    installAvailable: computed(() => Boolean(installRequest.value)),
    installed,
    updateAvailable,
    online,
    transportUnavailable,
  }
}
