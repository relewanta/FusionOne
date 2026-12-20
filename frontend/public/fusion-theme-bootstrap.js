;(() => {
  let savedMode = null
  try {
    savedMode = window.localStorage.getItem('fusion-theme')
  } catch {
    // Use the system theme when storage is unavailable.
  }

  const mode =
    savedMode === 'dark' || savedMode === 'light' ? savedMode : 'system'
  const telegramScheme = window.Telegram?.WebApp?.colorScheme
  const systemDark =
    telegramScheme === 'dark'
      ? true
      : telegramScheme === 'light'
        ? false
        : Boolean(window.matchMedia?.('(prefers-color-scheme: dark)').matches)
  const dark = mode === 'dark' || (mode === 'system' && systemDark)
  const root = document.documentElement
  root.dataset.fusionTheme = dark ? 'dark' : 'light'
  root.classList.toggle('dark', dark)
  if (window.Telegram?.WebApp) root.dataset.miniTheme = dark ? 'dark' : 'light'
  document.querySelectorAll('meta[name="theme-color"]').forEach((meta) => {
    meta.content = dark ? '#101216' : '#efefec'
  })
  window.__fusionThemeBootstrap = { mode, systemDark }
})()
