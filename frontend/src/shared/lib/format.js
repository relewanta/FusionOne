export const money = (value) =>
  Number(value || 0).toLocaleString('ru-RU', { maximumFractionDigits: 2 })

export const formatDate = (value) => {
  if (!value) return '—'
  return new Date(value).toLocaleDateString('ru-RU', {
    day: 'numeric',
    month: 'long',
    year: 'numeric',
  })
}

export const formatDateTime = (value) => {
  const timestamp = Date.parse(value)
  if (!Number.isFinite(timestamp)) return '—'
  return new Intl.DateTimeFormat('ru-RU', {
    day: 'numeric',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    timeZoneName: 'short',
  }).format(timestamp)
}

export const plural = (n, one, few, many) => {
  const abs = Math.abs(Number(n || 0)) % 100
  const last = abs % 10
  if (abs > 10 && abs < 20) return many
  if (last === 1) return one
  if (last >= 2 && last <= 4) return few
  return many
}

export const dayWord = (n) => plural(n, 'день', 'дня', 'дней')
export const deviceWord = (n) =>
  plural(n, 'устройство', 'устройства', 'устройств')

// Название периода по длительности тарифа в днях: 30 → «1 месяц», 365 → «1 год».
export const periodLabel = (days) => {
  const d = Number(days || 0)
  if (d === 360 || (d > 0 && d % 365 === 0)) {
    const years = d === 360 ? 1 : d / 365
    return `${years} ${plural(years, 'год', 'года', 'лет')}`
  }
  if (d > 0 && d % 30 === 0) {
    const months = d / 30
    return `${months} ${plural(months, 'месяц', 'месяца', 'месяцев')}`
  }
  return `${d} ${dayWord(d)}`
}

export const formatShortDate = (value) =>
  value
    ? new Date(value).toLocaleDateString('ru-RU', {
        day: 'numeric',
        month: 'long',
      })
    : ''
