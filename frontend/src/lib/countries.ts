// Countries for the setup wizard: ISO code and international dialling code.
// Names come from the browser (Intl.DisplayNames) in the page's language.

const RAW =
  'AF93 AL355 DZ213 AD376 AO244 AG1 AR54 AM374 AU61 AT43 AZ994 BS1 BH973 BD880 BB1 BY375 BE32 BZ501 BJ229 BT975 ' +
  'BO591 BA387 BW267 BR55 BN673 BG359 BF226 BI257 KH855 CM237 CA1 CV238 CF236 TD235 CL56 CN86 CO57 KM269 CG242 CD243 ' +
  'CR506 CI225 HR385 CU53 CY357 CZ420 DK45 DJ253 DM1 DO1 EC593 EG20 SV503 GQ240 ER291 EE372 SZ268 ET251 FJ679 FI358 ' +
  'FR33 GA241 GM220 GE995 DE49 GH233 GR30 GD1 GT502 GN224 GW245 GY592 HT509 HN504 HK852 HU36 IS354 IN91 ID62 IR98 ' +
  'IQ964 IE353 IT39 JM1 JP81 JO962 KZ7 KE254 KI686 KW965 KG996 LA856 LV371 LB961 LS266 LR231 LY218 LI423 LT370 LU352 ' +
  'MO853 MG261 MW265 MY60 MV960 ML223 MT356 MH692 MR222 MU230 MX52 FM691 MD373 MC377 MN976 ME382 MA212 MZ258 MM95 NA264 ' +
  'NR674 NP977 NL31 NZ64 NI505 NE227 NG234 MK389 NO47 OM968 PK92 PW680 PS970 PA507 PG675 PY595 PE51 PH63 PL48 PT351 ' +
  'QA974 RO40 RU7 RW250 KN1 LC1 VC1 WS685 SM378 ST239 SA966 SN221 RS381 SC248 SL232 SG65 SK421 SI386 SB677 SO252 ' +
  'ZA27 KR82 SS211 ES34 LK94 SD249 SR597 SE46 CH41 SY963 TW886 TJ992 TZ255 TH66 TL670 TG228 TO676 TT1 TN216 TR90 ' +
  'TM993 TV688 UG256 UA380 AE971 GB44 US1 UY598 UZ998 VU678 VE58 VN84 YE967 ZM260 ZW263'

export interface Country {
  code: string
  dial: string
}

export const COUNTRIES: Country[] = RAW.split(' ').map(s => ({ code: s.slice(0, 2), dial: s.slice(2) }))

const dialByCode = new Map(COUNTRIES.map(c => [c.code, c.dial]))

export function dialCode(country: string): string {
  return dialByCode.get(country) || ''
}

export function countryName(code: string, locale: string): string {
  try {
    const names = new Intl.DisplayNames([locale], { type: 'region' })
    return names.of(code) || code
  } catch {
    return code
  }
}

/** Countries sorted by name in the given language. */
export function sortedCountries(locale: string): Array<Country & { name: string }> {
  const collator = new Intl.Collator(locale)
  return COUNTRIES.map(c => ({ ...c, name: countryName(c.code, locale) })).sort((a, b) => collator.compare(a.name, b.name))
}

// The main time zone of each country, for countries with one zone (or one
// clearly most-used zone). Used to suggest a time zone after a country is
// picked, and the other way round to guess the country from the browser.
const ZONE_BY_COUNTRY: Record<string, string> = {
  AE: 'Asia/Dubai', BH: 'Asia/Bahrain', SA: 'Asia/Riyadh', KW: 'Asia/Kuwait', QA: 'Asia/Qatar', OM: 'Asia/Muscat',
  JO: 'Asia/Amman', LB: 'Asia/Beirut', IQ: 'Asia/Baghdad', SY: 'Asia/Damascus', YE: 'Asia/Aden', PS: 'Asia/Gaza',
  EG: 'Africa/Cairo', MA: 'Africa/Casablanca', DZ: 'Africa/Algiers', TN: 'Africa/Tunis', LY: 'Africa/Tripoli',
  SD: 'Africa/Khartoum', TR: 'Europe/Istanbul', IR: 'Asia/Tehran', PK: 'Asia/Karachi', IN: 'Asia/Kolkata',
  BD: 'Asia/Dhaka', LK: 'Asia/Colombo', NP: 'Asia/Kathmandu', PH: 'Asia/Manila', SG: 'Asia/Singapore',
  MY: 'Asia/Kuala_Lumpur', TH: 'Asia/Bangkok', VN: 'Asia/Ho_Chi_Minh', JP: 'Asia/Tokyo', KR: 'Asia/Seoul',
  CN: 'Asia/Shanghai', HK: 'Asia/Hong_Kong', TW: 'Asia/Taipei', GB: 'Europe/London', IE: 'Europe/Dublin',
  FR: 'Europe/Paris', DE: 'Europe/Berlin', ES: 'Europe/Madrid', IT: 'Europe/Rome', NL: 'Europe/Amsterdam',
  BE: 'Europe/Brussels', CH: 'Europe/Zurich', AT: 'Europe/Vienna', SE: 'Europe/Stockholm', NO: 'Europe/Oslo',
  DK: 'Europe/Copenhagen', FI: 'Europe/Helsinki', PL: 'Europe/Warsaw', PT: 'Europe/Lisbon', GR: 'Europe/Athens',
  RO: 'Europe/Bucharest', UA: 'Europe/Kyiv', NG: 'Africa/Lagos', KE: 'Africa/Nairobi', ZA: 'Africa/Johannesburg',
  GH: 'Africa/Accra', ET: 'Africa/Addis_Ababa', NZ: 'Pacific/Auckland', AR: 'America/Argentina/Buenos_Aires',
  CO: 'America/Bogota', PE: 'America/Lima', CL: 'America/Santiago', VE: 'America/Caracas'
}

export function zoneForCountry(country: string): string {
  return ZONE_BY_COUNTRY[country] || ''
}

/** The browser's own time zone, e.g. "Asia/Bahrain". */
export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  } catch {
    return 'UTC'
  }
}

/** A best guess at the person's country: from the browser's time zone, else its language region. */
export function guessCountry(zone = browserTimeZone(), languages: readonly string[] = navigator.languages || [navigator.language]): string {
  for (const [code, z] of Object.entries(ZONE_BY_COUNTRY)) {
    if (z === zone) return code
  }
  for (const lang of languages) {
    const region = lang.split('-')[1]?.toUpperCase()
    if (region && dialByCode.has(region)) return region
  }
  return ''
}

/** Every time zone the browser knows, with the given one included. */
export function allTimeZones(include?: string): string[] {
  let zones: string[] = []
  try {
    zones = (Intl as any).supportedValuesOf?.('timeZone') || []
  } catch {
    zones = []
  }
  if (!zones.length) zones = Object.values(ZONE_BY_COUNTRY).concat('UTC')
  const set = new Set(zones)
  if (include) set.add(include)
  if (!set.has('UTC')) set.add('UTC')
  return [...set].sort()
}
