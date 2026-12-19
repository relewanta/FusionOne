const tg = () => window.Telegram?.WebApp

export const haptic = (type = 'success') => tg()?.HapticFeedback?.notificationOccurred?.(type)
export const hapticTap = () => tg()?.HapticFeedback?.impactOccurred?.('light')

export const notify = (message) => {
  const app = tg()
  if (app?.showAlert) app.showAlert(message)
  else alert(message)
}

export const openExternal = (url) => {
  if (!url) return
  const app = tg()
  if (app?.openLink) app.openLink(url)
  else window.open(url, '_blank')
}

export const telegramUser = () => tg()?.initDataUnsafe?.user || null

// Платформа пользователя. Сначала берём то, что сообщает сам Telegram-клиент,
// потом откатываемся на userAgent.
export const detectPlatform = () => {
  const p = String(tg()?.platform || '').toLowerCase()
  if (p.startsWith('android')) return 'android'
  if (p === 'ios') return 'ios'
  if (p === 'macos') return 'macos'
  if (p === 'tdesktop') return 'windows'

  const ua = navigator.userAgent || ''
  const nav = navigator.platform || ''
  if (/Android/i.test(ua)) return 'android'
  if (/iPhone|iPad|iPod/i.test(ua) || ['iPhone', 'iPad', 'iPod'].includes(nav)) return 'ios'
  if (/Mac/i.test(nav)) return 'macos'
  return 'windows'
}

export const PLATFORMS = {
  ios: { key: 'ios', label: 'iOS', icon: 'apple-logo' },
  android: { key: 'android', label: 'Android', icon: 'android-logo' },
  macos: { key: 'macos', label: 'macOS', icon: 'apple-logo' },
  windows: { key: 'windows', label: 'Windows', icon: 'windows-logo' },
}

// Ключи платформ в настройках vpn_apps (админка) называются иначе: macOS → mac.
export const LINK_KEY = { ios: 'ios', android: 'android', macos: 'mac', windows: 'windows' }

export const copyText = async (text) => {
  if (!text) return false
  const trigger=document.activeElement
  const success=()=>{
    if(trigger?.matches?.('button')){
      trigger.querySelector('.m-copy-badge')?.remove()
      const badge=document.createElement('span');badge.className='m-copy-badge';badge.setAttribute('aria-hidden','true');badge.innerHTML='<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="m5 12 4 4L19 6"/></svg>';trigger.append(badge)
      if(!matchMedia('(prefers-reduced-motion: reduce)').matches)badge.animate([{opacity:0},{opacity:1}],{duration:230})
      setTimeout(()=>badge.remove(),1600)
    }
    return true
  }
  try {
    await navigator.clipboard.writeText(text)
    return success()
  } catch {
    try {
      const el = document.createElement('textarea')
      el.value = text
      el.setAttribute('readonly', '')
      el.style.position = 'fixed'
      el.style.opacity = '0'
      document.body.appendChild(el)
      el.select()
      const ok = document.execCommand('copy')
      document.body.removeChild(el)
      return ok ? success() : false
    } catch {
      return false
    }
  }
}
