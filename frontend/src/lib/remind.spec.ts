import { describe, it, expect } from 'vitest'
import { formatRemindAt, remindPresets, toLocalInput } from './remind'
import { applyMessageToContact } from '@/stores/contactExtras'
import type { Contact } from '@/stores/contacts'

describe('remindPresets', () => {
  const now = new Date(2026, 11, 10, 14, 20, 35) // Thu 10 Dec 2026, 2:20 pm local

  it('offers in three hours, tomorrow at nine and a week on at nine, in local time', () => {
    const [hours, tomorrow, week] = remindPresets(now)
    expect(hours.at).toEqual(new Date(2026, 11, 10, 17, 20, 0))
    expect(tomorrow.at).toEqual(new Date(2026, 11, 11, 9, 0, 0))
    expect(week.at).toEqual(new Date(2026, 11, 17, 9, 0, 0))
  })

  it('crosses the end of a month and a year', () => {
    const [, tomorrow, week] = remindPresets(new Date(2026, 11, 31, 22, 0))
    expect(tomorrow.at).toEqual(new Date(2027, 0, 1, 9, 0))
    expect(week.at).toEqual(new Date(2027, 0, 7, 9, 0))
  })
})

describe('formatRemindAt', () => {
  const now = new Date(2026, 11, 10, 14, 0)

  it('shows only the time today, the weekday this week, and the date further away', () => {
    expect(formatRemindAt(new Date(2026, 11, 10, 17, 0), 'en-GB', now)).toBe('17:00')
    expect(formatRemindAt(new Date(2026, 11, 11, 9, 0), 'en-GB', now)).toBe('Fri 9:00')
    expect(formatRemindAt(new Date(2026, 11, 24, 9, 0), 'en-GB', now)).toBe('24 Dec 9:00')
  })

  it('gives nothing for a bad value', () => {
    expect(formatRemindAt('not a date', 'en-GB', now)).toBe('')
  })
})

describe('toLocalInput', () => {
  it('is what a datetime-local input expects', () => {
    expect(toLocalInput(new Date(2026, 0, 5, 7, 3))).toBe('2026-01-05T07:03')
  })
})

describe('a new message on a chat marked done', () => {
  function doneChat(): Contact {
    return {
      id: 'c1', phone_number: '97390000001', name: 'Noor', unread_count: 0,
      done_at: '2026-12-10T10:00:00Z', done_by: 'Sara', remind_at: '2026-12-11T06:00:00Z',
    } as Contact
  }
  const at = new Date().toISOString()

  it('comes back when the patient writes', () => {
    const contact = doneChat()
    applyMessageToContact(contact, { contact_id: 'c1', direction: 'incoming', status: 'received', created_at: at, message_type: 'text', content: { body: 'Hi' } } as any)
    expect(contact.done_at).toBeUndefined()
    expect(contact.remind_at).toBeUndefined()
    expect(contact.unread_count).toBe(1)
  })

  it('stays done for a staff message or one the chatbot already handled', () => {
    const contact = doneChat()
    applyMessageToContact(contact, { contact_id: 'c1', direction: 'outgoing', status: 'sent', created_at: at, message_type: 'text', content: { body: 'OK' }, sent_by_name: 'Sara' } as any)
    applyMessageToContact(contact, { contact_id: 'c1', direction: 'incoming', status: 'read', created_at: at, message_type: 'text', content: { body: '1' } } as any)
    expect(contact.done_at).toBe('2026-12-10T10:00:00Z')
  })
})
