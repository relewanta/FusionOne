import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useFusionTheme } from '../../src/composables/useFusionTheme.js'

const html = readFileSync(new URL('../../index.html', import.meta.url), 'utf8')
const accountHtml = readFileSync(
  new URL('../../account.html', import.meta.url),
  'utf8',
)
const miniappHtml = readFileSync(
  new URL('../../app.html', import.meta.url),
  'utf8',
)
const loader = readFileSync(
  new URL('../../src/components/account/AccountLoader.vue', import.meta.url),
  'utf8',
)
const bootstrapSource = readFileSync(
  new URL('../../public/fusion-theme-bootstrap.js', import.meta.url),
  'utf8',
)

function makeBrowser({
  saved = null,
  systemDark = false,
  telegramScheme,
} = {}) {
  const mediaListeners = new Set()
  const telegramListeners = new Map()
  const storage = new Map(saved ? [['fusion-theme', saved]] : [])
  const meta = { content: '' }
  const root = {
    dataset: {},
    classes: new Set(),
    classList: {
      toggle(name, enabled) {
        if (enabled) root.classes.add(name)
        else root.classes.delete(name)
      },
    },
  }
  const media = {
    matches: systemDark,
    addEventListener: (type, listener) =>
      type === 'change' && mediaListeners.add(listener),
  }
  const telegram = {
    colorScheme: telegramScheme,
    onEvent: (type, listener) => telegramListeners.set(type, listener),
    setHeaderColor: vi.fn(),
    setBackgroundColor: vi.fn(),
  }
  const document = {
    documentElement: root,
    querySelectorAll: () => [meta],
    dispatchEvent: vi.fn(),
  }
  const window = {
    localStorage: {
      getItem: (key) => storage.get(key) ?? null,
      setItem: (key, value) => storage.set(key, value),
      removeItem: (key) => storage.delete(key),
    },
    matchMedia: () => media,
    Telegram: telegramScheme ? { WebApp: telegram } : undefined,
  }
  return {
    document,
    media,
    mediaListeners,
    meta,
    root,
    storage,
    telegram,
    telegramListeners,
    window,
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('Fusion theme selection', () => {
  it('initializes the theme before both account entry points and colors the loader independently of lazy pages', () => {
    for (const entry of [accountHtml, miniappHtml]) {
      expect(entry.indexOf('/fusion-theme-bootstrap.js')).toBeGreaterThan(-1)
      expect(entry.indexOf('/fusion-theme-bootstrap.js')).toBeLessThan(
        entry.indexOf('</head>'),
      )
    }
    expect(miniappHtml.indexOf('telegram-web-app.js')).toBeLessThan(
      miniappHtml.indexOf('/fusion-theme-bootstrap.js'),
    )
    expect(loader).toMatch(
      /\.fusion-loader-fullscreen\s*\{[^}]*--m-bg:\s*#efefec/s,
    )
    expect(loader).toMatch(
      /html\[data-fusion-theme='dark'\] \.fusion-loader-fullscreen\s*\{[^}]*--m-bg:\s*#101216/s,
    )
  })
  it('follows Telegram/system preferences but preserves explicit user choices', () => {
    const browser = makeBrowser({ systemDark: false, telegramScheme: 'dark' })
    vi.stubGlobal('window', browser.window)
    vi.stubGlobal('document', browser.document)
    const theme = useFusionTheme()

    expect(theme.isDark.value).toBe(true)
    expect(browser.root.dataset.fusionTheme).toBe('dark')
    expect(browser.root.classes.has('dark')).toBe(true)

    browser.telegram.colorScheme = undefined
    browser.media.matches = true
    for (const listener of browser.mediaListeners) listener({ matches: false })

    expect(theme.isDark.value).toBe(true)
    browser.media.matches = false
    for (const listener of browser.mediaListeners) listener({ matches: false })
    expect(theme.isDark.value).toBe(false)
    expect(browser.root.dataset.fusionTheme).toBe('light')
    expect(browser.meta.content).toBe('#efefec')

    theme.setDark(true)
    expect(browser.storage.get('fusion-theme')).toBe('dark')
    browser.telegram.colorScheme = 'dark'
    browser.telegramListeners.get('themeChanged')()
    expect(theme.isDark.value).toBe(true)

    theme.setSystem()
    expect(browser.storage.has('fusion-theme')).toBe(false)
    browser.telegram.colorScheme = 'light'
    browser.telegramListeners.get('themeChanged')()
    expect(theme.isDark.value).toBe(false)
    browser.telegram.colorScheme = 'dark'
    browser.telegramListeners.get('themeChanged')()

    expect(theme.isDark.value).toBe(true)
    expect(browser.root.dataset.miniTheme).toBe('dark')
    expect(browser.telegram.setBackgroundColor).toHaveBeenLastCalledWith(
      '#101216',
    )
  })

  it('applies the selected theme in the document head before app scripts run', () => {
    const root = {
      dataset: {},
      classes: new Set(),
      classList: {
        toggle: (name, enabled) => enabled && root.classes.add(name),
      },
    }
    const meta = { content: '' }
    const window = {
      localStorage: { getItem: () => null },
      matchMedia: () => ({ matches: true }),
    }
    const document = {
      documentElement: root,
      querySelectorAll: () => [meta],
    }

    expect(html).toContain('<script src="/fusion-theme-bootstrap.js"></script>')
    expect(html.indexOf('/fusion-theme-bootstrap.js')).toBeLessThan(
      html.indexOf('</head>'),
    )
    expect(html.indexOf('</head>')).toBeLessThan(html.indexOf('<body'))
    runInNewContext(bootstrapSource, { document, window })

    expect(root.dataset.fusionTheme).toBe('dark')
    expect(root.classes.has('dark')).toBe(true)
    expect(meta.content).toBe('#101216')
    expect(window.__fusionThemeBootstrap).toEqual({
      mode: 'system',
      systemDark: true,
    })
  })

  it('applies a saved manual choice before the first page paint', () => {
    const root = {
      dataset: {},
      classes: new Set(),
      classList: {
        toggle: (name, enabled) =>
          enabled ? root.classes.add(name) : root.classes.delete(name),
      },
    }
    const meta = { content: '' }
    const window = {
      localStorage: { getItem: () => 'light' },
      Telegram: { WebApp: { colorScheme: 'dark' } },
      matchMedia: () => ({ matches: true }),
    }
    const document = {
      documentElement: root,
      querySelectorAll: () => [meta],
    }

    runInNewContext(bootstrapSource, { document, window })

    expect(root.dataset.fusionTheme).toBe('light')
    expect(root.classes.has('dark')).toBe(false)
    expect(root.dataset.miniTheme).toBe('light')
    expect(meta.content).toBe('#efefec')
    expect(window.__fusionThemeBootstrap).toEqual({
      mode: 'light',
      systemDark: true,
    })
  })
})
