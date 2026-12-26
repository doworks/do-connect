// @vitest-environment happy-dom
import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import axios, { type AxiosAdapter, type InternalAxiosRequestConfig } from 'axios'
import { api, authService } from './api'

// Every request ends at a fake adapter: `api` requests and the plain axios
// refresh call both land here, so the test sees exactly what the server would.
type Seen = { url: string; method: string; csrf?: string }
let seen: Seen[]
let expired: boolean
let refreshStatus: number

const fake: AxiosAdapter = async (config: InternalAxiosRequestConfig) => {
  const url = (config.url || '').replace(/^.*\/api/, '')
  seen.push({ url, method: (config.method || '').toUpperCase(), csrf: config.headers?.['X-CSRF-Token'] as string | undefined })
  let status = 200
  if (url === '/auth/refresh') {
    status = refreshStatus
    if (status === 200) expired = false
  } else if (expired) {
    status = 401
  }
  const response = { data: {}, status, statusText: String(status), headers: {}, config }
  if (status >= 400) {
    const err: any = new Error(`status ${status}`)
    err.config = config
    err.response = response
    throw err
  }
  return response
}

function setCookie(value: string) {
  document.cookie = `whm_csrf=${value}; path=/`
}

describe('renewing the session', () => {
  const realLocks = Object.getOwnPropertyDescriptor(navigator, 'locks')

  beforeEach(() => {
    seen = []
    expired = true
    refreshStatus = 200
    api.defaults.adapter = fake
    axios.defaults.adapter = fake
    setCookie('first')
    window.location.href = 'http://localhost/chat'
  })

  afterEach(() => {
    if (realLocks) Object.defineProperty(navigator, 'locks', realLocks)
  })

  it('sends the CSRF token, so a second tab refreshing after the first is not refused', async () => {
    // The tab ahead of us in the Web Lock has just refreshed: the server set a
    // new whm_access (so the CSRF check applies) and a new whm_csrf cookie.
    Object.defineProperty(navigator, 'locks', {
      configurable: true,
      value: { request: async (_name: string, cb: () => Promise<void>) => { setCookie('rotated'); return cb() } },
    })

    await api.get('/contacts')

    const refresh = seen.find(s => s.url === '/auth/refresh')
    expect(refresh?.method).toBe('POST')
    expect(refresh?.csrf).toBe('rotated')
    expect(seen.map(s => s.url)).toEqual(['/contacts', '/auth/refresh', '/contacts'])
  })

  it('renews an expired session when the live connection asks for its token', async () => {
    await authService.getWSToken()
    expect(seen.map(s => s.url)).toEqual(['/auth/ws-token', '/auth/refresh', '/auth/ws-token'])
  })

  it('does not try to renew when signing in itself is refused', async () => {
    await expect(api.post('/auth/login', {})).rejects.toThrow()
    expect(seen.map(s => s.url)).toEqual(['/auth/login'])
  })

  it('sends the user to the sign-in page when renewing fails', async () => {
    refreshStatus = 401
    await api.get('/contacts').catch(() => undefined)
    expect(window.location.href).toMatch(/\/login$/)
  })
})
