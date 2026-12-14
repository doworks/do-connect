import { describe, it, expect } from 'vitest'
import { splitLinks, whatsappTextToHtml } from './whatsappText'

const link = (href: string, text = href) =>
  `<a class="wa-link" href="${href}" target="_blank" rel="noopener noreferrer">${text}</a>`

describe('whatsappTextToHtml', () => {
  it('turns a maps link into a link and the place name into bold, as on the phone', () => {
    expect(whatsappTextToHtml('📍 Location: https://maps.app.goo.gl/AbCd1234Ef (*Riffa*)')).toBe(
      `📍 Location: ${link('https://maps.app.goo.gl/AbCd1234Ef')} (<strong>Riffa</strong>)`,
    )
  })

  it('works in Arabic text', () => {
    expect(whatsappTextToHtml('📍 الموقع: https://maps.app.goo.gl/x1 (*الرفاع*)')).toBe(
      `📍 الموقع: ${link('https://maps.app.goo.gl/x1')} (<strong>الرفاع</strong>)`,
    )
  })

  it('leaves trailing punctuation and closing brackets outside the link', () => {
    expect(whatsappTextToHtml('see https://a.com/x.')).toBe(`see ${link('https://a.com/x')}.`)
    expect(whatsappTextToHtml('(https://a.com/x)')).toBe(`(${link('https://a.com/x')})`)
    expect(whatsappTextToHtml('https://en.wikipedia.org/wiki/X_(Y)')).toBe(link('https://en.wikipedia.org/wiki/X_(Y)'))
    expect(whatsappTextToHtml('رابط https://a.com/x، شكرا')).toBe(`رابط ${link('https://a.com/x')}، شكرا`)
  })

  it('opens www. addresses over https', () => {
    expect(whatsappTextToHtml('www.example.org')).toBe(link('https://www.example.org', 'www.example.org'))
  })

  it('does not treat underscores inside a link as italics', () => {
    expect(whatsappTextToHtml('https://x.com/a_b_c and _this_')).toBe(`${link('https://x.com/a_b_c')} and <em>this</em>`)
  })

  it('draws italic, strike and monospace, and nested bold italic', () => {
    expect(whatsappTextToHtml('_soon_ ~old~ ```code```')).toBe('<em>soon</em> <s>old</s> <code class="wa-mono">code</code>')
    expect(whatsappTextToHtml('*_both_*')).toBe('<strong><em>both</em></strong>')
  })

  it('leaves stars and underscores that are not formatting alone', () => {
    expect(whatsappTextToHtml('2 * 3 * 4')).toBe('2 * 3 * 4')
    expect(whatsappTextToHtml('snake_case_name')).toBe('snake_case_name')
    expect(whatsappTextToHtml('* not bold *')).toBe('* not bold *')
    expect(whatsappTextToHtml('*line\nbreak*')).toBe('*line\nbreak*')
  })

  it('escapes HTML so a message can never inject markup', () => {
    expect(whatsappTextToHtml('<img src=x onerror=alert(1)> *hi*')).toBe('&lt;img src=x onerror=alert(1)&gt; <strong>hi</strong>')
    expect(whatsappTextToHtml('https://a.com/?q="><script>')).toBe(`${link('https://a.com/?q=')}&quot;&gt;&lt;script&gt;`)
    expect(whatsappTextToHtml('javascript:alert(1)')).toBe('javascript:alert(1)')
  })

  it('keeps & in links working', () => {
    expect(whatsappTextToHtml('https://a.com/?x=1&y=2')).toBe(link('https://a.com/?x=1&amp;y=2'))
  })

  it('returns an empty string for nothing', () => {
    expect(whatsappTextToHtml('')).toBe('')
    expect(whatsappTextToHtml(undefined)).toBe('')
  })
})

describe('splitLinks', () => {
  it('splits text and links in order', () => {
    expect(splitLinks('a https://b.com c')).toEqual([
      { kind: 'text', text: 'a ' },
      { kind: 'link', text: 'https://b.com', href: 'https://b.com' },
      { kind: 'text', text: ' c' },
    ])
  })
})
