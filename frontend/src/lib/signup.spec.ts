import { describe, it, expect, vi } from 'vitest'

vi.mock('@/services/api', () => ({ api: {} }))

import { formatDays, dirFor, apiErrorType } from './signup'
import { dialCode, guessCountry, zoneForCountry, COUNTRIES, allTimeZones } from './countries'

describe('formatDays', () => {
  it('reads naturally in English', () => {
    expect(formatDays(1, 'en')).toBe('1 day')
    expect(formatDays(14, 'en')).toBe('14 days')
  })
  it('uses the right Arabic form for the number', () => {
    expect(formatDays(1, 'ar')).toBe('يوم واحد')
    expect(formatDays(2, 'ar')).toBe('يومان')
    expect(formatDays(7, 'ar')).toBe('7 أيام')
    expect(formatDays(14, 'ar')).toBe('14 يوماً')
  })
})

describe('dirFor', () => {
  it('is right-to-left only for Arabic', () => {
    expect(dirFor('ar')).toBe('rtl')
    expect(dirFor('en')).toBe('ltr')
  })
})

describe('apiErrorType', () => {
  it('reads the server error type', () => {
    expect(apiErrorType({ response: { data: { error_type: 'WrongCode' } } })).toBe('WrongCode')
    expect(apiErrorType(new Error('x'))).toBe('')
  })
})

describe('countries', () => {
  it('has unique two-letter codes with dialling codes', () => {
    const codes = COUNTRIES.map(c => c.code)
    expect(new Set(codes).size).toBe(codes.length)
    for (const c of COUNTRIES) {
      expect(c.code).toMatch(/^[A-Z]{2}$/)
      expect(c.dial).toMatch(/^\d{1,4}$/)
    }
    expect(dialCode('BH')).toBe('973')
    expect(dialCode('XX')).toBe('')
  })
  it('guesses the country from the time zone, then the language', () => {
    expect(guessCountry('Asia/Bahrain', ['en-US'])).toBe('BH')
    expect(guessCountry('Etc/Unknown', ['ar-SA'])).toBe('SA')
    expect(guessCountry('Etc/Unknown', ['en'])).toBe('')
  })
  it('suggests a zone for a country and always offers UTC', () => {
    expect(zoneForCountry('AE')).toBe('Asia/Dubai')
    expect(allTimeZones('Asia/Bahrain')).toContain('UTC')
    expect(allTimeZones('Asia/Bahrain')).toContain('Asia/Bahrain')
  })
})
