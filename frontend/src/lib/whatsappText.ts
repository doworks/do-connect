// Message text the way WhatsApp shows it on the patient's phone: web addresses become links, and
// *bold*, _italic_, ~strike~ and ```monospace``` are drawn instead of showing the symbols.
// The text is HTML-escaped first, so the result is safe for v-html.

export type TextPart =
  | { kind: 'text'; text: string }
  | { kind: 'link'; text: string; href: string }

// http(s)://… or www.…, up to the next space. Trailing punctuation is trimmed below.
const URL_PATTERN = /\b(?:https?:\/\/|www\.)[^\s<>"]+/gi
const TRAILING = /[.,;:!?'"،؛؟*_~]+$/u

function trimUrl(raw: string): string {
  let url = raw.replace(TRAILING, '')
  // Keep a closing bracket only when the link opened one, e.g. wikipedia.org/wiki/X_(Y)
  while (url.endsWith(')') && (url.match(/\(/g) || []).length < (url.match(/\)/g) || []).length) {
    url = url.slice(0, -1).replace(TRAILING, '')
  }
  return url
}

/** The text cut into plain runs and links. */
export function splitLinks(text: string): TextPart[] {
  const parts: TextPart[] = []
  let last = 0
  for (const match of text.matchAll(URL_PATTERN)) {
    const start = match.index ?? 0
    const url = trimUrl(match[0])
    if (!url || /^www\.$/i.test(url)) continue
    if (start > last) parts.push({ kind: 'text', text: text.slice(last, start) })
    parts.push({ kind: 'link', text: url, href: /^https?:\/\//i.test(url) ? url : `https://${url}` })
    last = start + url.length
  }
  if (last < text.length) parts.push({ kind: 'text', text: text.slice(last) })
  return parts
}

export function escapeHtml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

// A marker counts only at a word edge and around text that doesn't start or end with a space,
// as in WhatsApp: "*bold*" is bold, "2 * 3 * 4" and "snake_case_name" are not.
function styled(text: string, marker: string, tag: string): string {
  const m = marker === '*' ? '\\*' : marker // in a character class the marker needs no escape
  const pattern = new RegExp(`(^|[\\s\\p{P}\\p{S}])${m}(?![\\s${marker}])([^\\n]*?[^\\s${marker}])${m}(?=$|[\\s\\p{P}\\p{S}])`, 'gu')
  return text.replace(pattern, (_all, before: string, inner: string) => `${before}<${tag}>${inner}</${tag}>`)
}

function formatRun(text: string): string {
  let html = escapeHtml(text)
  html = html.replace(/```([\s\S]+?)```/g, '<code class="wa-mono">$1</code>')
  html = styled(html, '*', 'strong')
  html = styled(html, '_', 'em')
  html = styled(html, '~', 's')
  return html
}

/** Safe HTML for a message body: escaped, with links and WhatsApp formatting. */
export function whatsappTextToHtml(text: string | null | undefined): string {
  if (!text) return ''
  return splitLinks(text)
    .map((part) =>
      part.kind === 'link'
        ? `<a class="wa-link" href="${escapeHtml(part.href)}" target="_blank" rel="noopener noreferrer">${escapeHtml(part.text)}</a>`
        : formatRun(part.text),
    )
    .join('')
}
