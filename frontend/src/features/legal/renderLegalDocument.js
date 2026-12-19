const escapeHTML = (value) =>
  String(value)
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;')

function safeHref(value) {
  const raw = String(value || '').trim()
  if (/^https?:\/\//i.test(raw)) {
    try {
      const url = new URL(raw)
      return ['http:', 'https:'].includes(url.protocol) ? url.href : ''
    } catch {
      return ''
    }
  }
  return raw.startsWith('/') && !raw.startsWith('//') ? raw : ''
}

function inline(value) {
  const links = []
  const marked = String(value).replace(
    /\[([^\]]+)\]\(([^)]+)\)/g,
    (_, label, href) => {
      const safe = safeHref(href)
      if (!safe) return label
      const token = `LEGAL_LINK_${links.length}_TOKEN`
      links.push(
        `<a href="${escapeHTML(safe)}" target="_blank" rel="noopener noreferrer">${escapeHTML(label)}</a>`,
      )
      return token
    },
  )
  let result = escapeHTML(marked)
    .replace(/`([^`]+)`/g, '<code>$1</code>')
    .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
    .replace(/__([^_]+)__/g, '<strong>$1</strong>')
    .replace(/\*([^*]+)\*/g, '<em>$1</em>')
  links.forEach((html, index) => {
    result = result.replace(`LEGAL_LINK_${index}_TOKEN`, html)
  })
  return result
}

const isTableRule = (line) =>
  /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(line)
const isBlock = (line) =>
  /^(#{1,4}\s|>\s?|[-*]\s+|\d+[.)]\s+|\s*[-*_]{3,}\s*$)/.test(line)

export function renderLegalDocument(source) {
  const lines = String(source || '')
    .replace(/\r\n?/g, '\n')
    .split('\n')
  const output = []
  let index = 0
  while (index < lines.length) {
    const line = lines[index].trim()
    if (!line) {
      index++
      continue
    }
    const heading = /^(#{1,4})\s+(.+)$/.exec(line)
    if (heading) {
      const level = Math.min(4, heading[1].length)
      output.push(`<h${level}>${inline(heading[2])}</h${level}>`)
      index++
      continue
    }
    if (/^\s*[-*_]{3,}\s*$/.test(line)) {
      output.push('<hr>')
      index++
      continue
    }
    if (
      line.startsWith('|') &&
      lines[index + 1] &&
      isTableRule(lines[index + 1])
    ) {
      const rows = [line]
      index += 2
      while (index < lines.length && lines[index].trim().startsWith('|'))
        rows.push(lines[index++].trim())
      const cells = (row) =>
        row
          .replace(/^\|/, '')
          .replace(/\|$/, '')
          .split('|')
          .map((cell) => cell.trim())
      const header = cells(rows[0])
      const body = rows.slice(1).map(cells)
      output.push(
        `<div class="legal-table-scroll"><table><thead><tr>${header.map((cell) => `<th scope="col">${inline(cell)}</th>`).join('')}</tr></thead><tbody>${body.map((row) => `<tr>${header.map((_, col) => `<td>${inline(row[col] || '')}</td>`).join('')}</tr>`).join('')}</tbody></table></div>`,
      )
      continue
    }
    if (/^>\s?/.test(line)) {
      const quote = []
      while (index < lines.length && /^>\s?/.test(lines[index].trim()))
        quote.push(lines[index++].trim().replace(/^>\s?/, ''))
      output.push(`<blockquote>${inline(quote.join(' '))}</blockquote>`)
      continue
    }
    const listMatch = /^([-*]|\d+[.)])\s+/.exec(line)
    if (listMatch) {
      const ordered = /^\d/.test(listMatch[1]),
        items = []
      while (index < lines.length) {
        const match = /^\s*(?:[-*]|\d+[.)])\s+(.+)$/.exec(lines[index])
        if (!match) break
        items.push(`<li>${inline(match[1])}</li>`)
        index++
      }
      const tag = ordered ? 'ol' : 'ul'
      output.push(`<${tag}>${items.join('')}</${tag}>`)
      continue
    }
    const paragraph = [line]
    index++
    while (
      index < lines.length &&
      lines[index].trim() &&
      !isBlock(lines[index].trim()) &&
      !(
        lines[index].trim().startsWith('|') &&
        lines[index + 1] &&
        isTableRule(lines[index + 1])
      )
    )
      paragraph.push(lines[index++].trim())
    output.push(`<p>${inline(paragraph.join(' '))}</p>`)
  }
  return output.join('')
}
