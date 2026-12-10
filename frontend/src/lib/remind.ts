// When "remind me" brings a chat marked done back. Times are the browser's
// local time, so "tomorrow at 9" means 9 in the morning where staff are.

export interface RemindPreset {
  key: 'hours' | 'tomorrow' | 'week'
  at: Date
}

const MORNING_HOUR = 9

function atMorning(day: Date): Date {
  const at = new Date(day)
  at.setHours(MORNING_HOUR, 0, 0, 0)
  return at
}

export function remindPresets(now = new Date()): RemindPreset[] {
  const inHours = new Date(now.getTime() + 3 * 60 * 60 * 1000)
  inHours.setSeconds(0, 0)
  const tomorrow = new Date(now)
  tomorrow.setDate(now.getDate() + 1)
  const week = new Date(now)
  week.setDate(now.getDate() + 7)
  return [
    { key: 'hours', at: inHours },
    { key: 'tomorrow', at: atMorning(tomorrow) },
    { key: 'week', at: atMorning(week) },
  ]
}

// "Thu 9:00 AM" this week, "18 Dec, 9:00 AM" further away.
export function formatRemindAt(value: string | Date, locale?: string, now = new Date()): string {
  const at = typeof value === 'string' ? new Date(value) : value
  if (Number.isNaN(at.getTime())) return ''
  const time = at.toLocaleTimeString(locale, { hour: 'numeric', minute: '2-digit' })
  const sameDay = at.toDateString() === now.toDateString()
  if (sameDay) return time
  const days = (at.getTime() - now.getTime()) / 86_400_000
  const day = days >= 0 && days < 6
    ? at.toLocaleDateString(locale, { weekday: 'short' })
    : at.toLocaleDateString(locale, { day: 'numeric', month: 'short' })
  return `${day} ${time}`
}

// The value for an <input type="datetime-local"> (local time, to the minute).
export function toLocalInput(at: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${at.getFullYear()}-${pad(at.getMonth() + 1)}-${pad(at.getDate())}T${pad(at.getHours())}:${pad(at.getMinutes())}`
}
