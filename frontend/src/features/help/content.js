// Editable FAQ content is rendered as plain text.
export function plainText(value) {
  return String(value || '')
    .replace(/<br\s*\/?>/gi, '\n')
    .replace(/<[^>]*>/g, '')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#39;|&#x27;/gi, "'")
    .replace(/&nbsp;/g, ' ')
    .replace(/&amp;/g, '&')
    .trim()
}
export function parseFaq(value) {
  const source = String(value || ''),
    items = [],
    seen = new Set()
  const re = /<b>([\s\S]*?)<\/b>([\s\S]*?)(?=<b>|$)/gi
  let match
  while ((match = re.exec(source))) {
    const q = plainText(match[1]),
      a = plainText(match[2]),
      key = normalizeSearch(q)
    if (!q) continue
    if (!a) continue
    if (!seen.has(key)) {
      items.push({ q, a })
      seen.add(key)
    }
  }
  return { items }
}
const escape = (value) =>
  String(value)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
export function serializeFaq(items) {
  return [
    ...items
      .filter((i) => i.q.trim() || i.a.trim())
      .map((i) => `<b>${escape(i.q.trim())}</b>\n${escape(i.a.trim())}`),
  ]
    .filter(Boolean)
    .join('\n\n')
}
export function normalizeSearch(value) {
  return String(value || '')
    .toLocaleLowerCase('ru')
    .replace(/ё/g, 'е')
    .replace(/\s+/g, ' ')
    .trim()
}
export function safeGuideUrl(value) {
  if (typeof value !== 'string' || /[\\\x00-\x20]/.test(value)) return ''
  if (value.startsWith('/') && !value.startsWith('//')) return value
  try {
    const url = new URL(value)
    return ['https:', 'http:'].includes(url.protocol) &&
      !url.username &&
      !url.password
      ? url.href
      : ''
  } catch {
    return ''
  }
}

// A small, explicit Markdown subset. Text always stays in Vue text nodes.
export function guideInline(text) {
  const result = [],
    re = /\[([^\]\n]+)\]\(([^\s)]+)\)|\*\*([^*\n]+)\*\*|`([^`\n]+)`/g
  let cursor = 0,
    match
  while ((match = re.exec(text))) {
    if (match.index > cursor)
      result.push({ type: 'span', text: text.slice(cursor, match.index) })
    if (match[1]) {
      const href = /^#[a-z0-9-]+$/.test(match[2])
        ? match[2]
        : safeGuideUrl(match[2])
      result.push(
        href
          ? { type: 'a', text: match[1], href }
          : { type: 'span', text: match[0] },
      )
    } else
      result.push({
        type: match[3] ? 'strong' : 'code',
        text: match[3] || match[4],
      })
    cursor = re.lastIndex
  }
  if (cursor < text.length)
    result.push({ type: 'span', text: text.slice(cursor) })
  return result
}
export function guideBlocks(body) {
  const lines = String(body || '')
      .replace(/\r\n?/g, '\n')
      .split('\n'),
    blocks = []
  let i = 0,
    heading = 0
  const list = (line) => /^(\d+[.)]|[-*])\s+(.+)$/.exec(line)
  const special = (line) => /^(#{1,3}\s|```|!\[)/.test(line) || list(line)
  while (i < lines.length) {
    if (!lines[i].trim()) {
      i++
      continue
    }
    const line = lines[i].trim()
    if (line.startsWith('```')) {
      const content = []
      i++
      while (i < lines.length && !lines[i].trim().startsWith('```'))
        content.push(lines[i++])
      if (i < lines.length) i++
      blocks.push({ type: 'code', text: content.join('\n') })
      continue
    }
    const title = /^(#{1,3})\s+(.+)$/.exec(line)
    if (title) {
      blocks.push({
        type: 'heading',
        level: title[1].length === 3 ? 'h3' : 'h2',
        text: title[2],
        id: 'section-' + ++heading,
      })
      i++
      continue
    }
    const image =
      /^!\[([^\]]*)\]\(([^\s)]+)(?:\s+=(\d{1,5})x(\d{1,5}))?\)$/.exec(line)
    if (image && safeGuideUrl(image[2])) {
      blocks.push({
        type: 'image',
        alt: image[1],
        src: safeGuideUrl(image[2]),
        width:
          Number(image[3]) > 0 && Number(image[3]) <= 20000
            ? Number(image[3])
            : undefined,
        height:
          Number(image[4]) > 0 && Number(image[4]) <= 20000
            ? Number(image[4])
            : undefined,
      })
      i++
      continue
    }
    const item = list(line)
    if (item) {
      const ordered = /^\d/.test(item[1]),
        items = []
      while (i < lines.length) {
        const next = list(lines[i].trim())
        if (!next || /^\d/.test(next[1]) !== ordered) break
        items.push(next[2])
        i++
      }
      blocks.push({ type: ordered ? 'ol' : 'ul', items })
      continue
    }
    const paragraph = [lines[i++]]
    while (i < lines.length && lines[i].trim() && !special(lines[i].trim()))
      paragraph.push(lines[i++])
    blocks.push({ type: 'paragraph', text: paragraph.join('\n') })
  }
  return blocks
}
