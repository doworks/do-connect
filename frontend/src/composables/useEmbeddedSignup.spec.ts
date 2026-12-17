import { describe, it, expect, vi, beforeEach } from 'vitest'

const { get, post, toast } = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  toast: { error: vi.fn(), success: vi.fn(), warning: vi.fn(), info: vi.fn() }
}))
vi.mock('@/services/api', () => ({ api: { get, post } }))
vi.mock('vue-sonner', () => ({ toast }))

import { useEmbeddedSignup } from './useEmbeddedSignup'

let script: any
const login = vi.fn()

beforeEach(() => {
  vi.clearAllMocks()
  script = null
  vi.stubGlobal('document', {
    createElement: () => ({}),
    body: { appendChild: (el: any) => { script = el } }
  })
  vi.stubGlobal('window', { FB: { init: vi.fn(), login } })
})

async function ready(onConnected?: any, onLaunch?: any) {
  get.mockResolvedValue({ data: { data: { whatsapp_app_id: 'app1', whatsapp_config_id: 'cfg1', whatsapp_api_version: 'v24.0' } } })
  const es = useEmbeddedSignup({ onConnected, onLaunch })
  await es.fetchWhatsAppConfig()
  expect(script.src).toBe('https://connect.facebook.net/en_US/sdk.js')
  script.onload()
  return es
}

describe('useEmbeddedSignup', () => {
  it('loads the SDK with the server app id', async () => {
    const es = await ready()
    expect(es.isAvailable.value).toBe(true)
    expect(es.isConfigLoaded.value).toBe(true)
    expect((window as any).FB.init).toHaveBeenCalledWith({ appId: 'app1', cookie: true, xfbml: true, version: 'v24.0' })
    expect(es.isFBSDKLoaded.value).toBe(true)
  })

  it('is unavailable without an app id and loads no SDK', async () => {
    get.mockResolvedValue({ data: { data: {} } })
    const es = useEmbeddedSignup()
    await es.fetchWhatsAppConfig()
    expect(es.isAvailable.value).toBe(false)
    expect(es.isConfigLoaded.value).toBe(true)
    expect(script).toBeNull()
  })

  it('asks Facebook for coexistence or a new number and exchanges the code', async () => {
    const onConnected = vi.fn()
    const onLaunch = vi.fn()
    const es = await ready(onConnected, onLaunch)
    post.mockResolvedValue({ data: { data: { account: { status: 'active' }, pin: '123456' } } })

    es.launchWhatsAppSignup(true)
    expect(onLaunch).toHaveBeenCalled()
    expect(es.isConnectingFB.value).toBe(true)
    const [cb, opts] = login.mock.calls[0]
    expect(opts.config_id).toBe('cfg1')
    expect(opts.extras.featureType).toBe('whatsapp_business_app_onboarding')
    await cb({ authResponse: { code: 'c1', phone_number_id: 'p1', waba_id: 'w1' } })
    await vi.waitFor(() => expect(onConnected).toHaveBeenCalledWith({ status: 'active' }, '123456'))
    expect(post).toHaveBeenCalledWith('/accounts/exchange-token', { code: 'c1', phone_id: 'p1', waba_id: 'w1' })
    expect(es.isConnectingFB.value).toBe(false)

    es.launchWhatsAppSignup(false)
    expect(login.mock.calls[1][1].extras).toEqual({ setup: {} })
  })

  it('reports a cancelled Facebook window', async () => {
    const es = await ready()
    es.launchWhatsAppSignup(true)
    login.mock.calls[0][0]({})
    expect(toast.error).toHaveBeenCalledWith('Facebook login was cancelled')
    expect(es.isConnectingFB.value).toBe(false)
  })
})
