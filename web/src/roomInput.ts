import type {T} from './i18n'

const roomDigits = /^[1-9][0-9]{0,19}$/
const maxUint64 = 18446744073709551615n
const urlCandidatePattern = /(?:https?:\/\/[^\s\u3000-\u303f\uff00-\uffef)\]]+|(?<![a-z0-9._:/@-])live\.bilibili\.com\/[^\s\u3000-\u303f\uff00-\uffef)\]]*)/gi

function validRoomID(value: string): boolean {
  if (!roomDigits.test(value)) return false
  try {
    return BigInt(value) <= maxUint64
  } catch {
    return false
  }
}

export function parseRoomInput(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  if (validRoomID(trimmed)) return trimmed
  for (const match of trimmed.matchAll(urlCandidatePattern)) {
    const token = match[0]
    const href = /^https?:\/\//i.test(token) ? token : 'https://' + token
    try {
      const u = new URL(href)
      if ((u.protocol !== 'http:' && u.protocol !== 'https:') || u.hostname.toLowerCase() !== 'live.bilibili.com' || u.username || u.password || u.port) {
        continue
      }
      const parts = u.pathname.split('/').filter(Boolean)
      const start = parts.length > 0 && /^(?:blanc|h5)$/i.test(parts[0]) ? 1 : 0
      if (parts.length === start + 1 && validRoomID(parts[start])) return parts[start]
    } catch {
      continue
    }
  }
  return ''
}

const punctuationLabels: Record<string, string> = {
  Minus: '-',
  Equal: '=',
  BracketLeft: '[',
  BracketRight: ']',
  Backslash: '\\',
  Semicolon: ';',
  Quote: "'",
  Comma: ',',
  Period: '.',
  Slash: '/',
  Backquote: '`',
  Escape: 'Esc',
  Tab: 'Tab',
  NumpadAdd: 'Num +',
  NumpadSubtract: 'Num -',
  NumpadMultiply: 'Num *',
  NumpadDivide: 'Num /',
  NumpadDecimal: 'Num .',
}

export function formatKeyCode(code: string, t: T): string {
  if (!code) return '—'
  if (code === 'Space') return t('keySpace')
  if (code === 'ArrowUp') return t('keyUp')
  if (code === 'ArrowDown') return t('keyDown')
  if (code === 'ArrowLeft') return t('keyLeft')
  if (code === 'ArrowRight') return t('keyRight')
  if (code === 'Enter' || code === 'NumpadEnter') return t('keyEnter')
  if (code === 'Backspace') return t('keyBackspace')
  if (/^Key[A-Z]$/.test(code)) return code.slice(3)
  if (/^Digit[0-9]$/.test(code)) return code.slice(5)
  if (/^Numpad[0-9]$/.test(code)) return 'Num ' + code.slice(6)
  return punctuationLabels[code] || code
}
