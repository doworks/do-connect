import { ref, computed } from 'vue'
import { toast } from 'vue-sonner'
import { api } from '@/services/api'
import { getErrorMessage } from '@/lib/api-utils'

declare global {
  interface Window {
    FB: any
  }
}

export interface EmbeddedSignupConfig {
  app_id: string
  config_id: string
  api_version: string
}

export interface EmbeddedSignupOptions {
  /** Runs just before Facebook's window opens (e.g. to close a chooser dialog). */
  onLaunch?: () => void
  /** Runs after the code was exchanged and the account saved. */
  onConnected?: (account: any, pin?: string) => void | Promise<void>
}

/**
 * Meta's Embedded Signup: loads the Facebook SDK with the app id from
 * GET /embedded-signup/config, opens Facebook's window and exchanges the
 * returned code for a connected WhatsApp account.
 */
export function useEmbeddedSignup(options: EmbeddedSignupOptions = {}) {
  const whatsappConfig = ref<EmbeddedSignupConfig | null>(null)
  const isConfigLoaded = ref(false)
  const isFBSDKLoaded = ref(false)
  const isConnectingFB = ref(false)

  /** The server has a Meta app set up, so Embedded Signup can be offered. */
  const isAvailable = computed(() => !!(whatsappConfig.value?.app_id && whatsappConfig.value?.config_id))

  async function fetchWhatsAppConfig() {
    try {
      const response = await api.get('/embedded-signup/config')
      whatsappConfig.value = {
        app_id: response.data.data.whatsapp_app_id,
        config_id: response.data.data.whatsapp_config_id,
        api_version: response.data.data.whatsapp_api_version || 'v21.0'
      }
      if (whatsappConfig.value.app_id && whatsappConfig.value.config_id) {
        loadFacebookSDK()
      }
    } catch (error: any) {
      console.error('Failed to fetch WhatsApp config:', error)
    } finally {
      isConfigLoaded.value = true
    }
  }

  function loadFacebookSDK() {
    if (isFBSDKLoaded.value || !whatsappConfig.value?.app_id) return

    const script = document.createElement('script')
    script.src = 'https://connect.facebook.net/en_US/sdk.js'
    script.async = true
    script.defer = true
    script.onload = () => {
      window.FB.init({
        appId: whatsappConfig.value!.app_id,
        cookie: true,
        xfbml: true,
        version: whatsappConfig.value!.api_version
      })
      isFBSDKLoaded.value = true
    }
    document.body.appendChild(script)
  }

  function launchWhatsAppSignup(isCoexistence: boolean = true) {
    if (!isFBSDKLoaded.value) {
      toast.error('Facebook SDK not loaded yet. Please wait...')
      return
    }

    if (!whatsappConfig.value) {
      toast.error('WhatsApp configuration not loaded')
      return
    }

    options.onLaunch?.()
    isConnectingFB.value = true

    const loginOptions: any = {
      config_id: whatsappConfig.value.config_id,
      response_type: 'code',
      override_default_response_type: true
    }

    if (isCoexistence) {
      loginOptions.extras = {
        setup: {},
        featureType: 'whatsapp_business_app_onboarding',
        sessionInfoVersion: '3',
        version: 'v3'
      }
    } else {
      loginOptions.extras = {
        setup: {}
      }
    }

    window.FB.login(
      (response: any) => {
        if (response.authResponse) {
          const code = response.authResponse.code
          const phoneNumberId = response.authResponse.phone_number_id
          const wabaId = response.authResponse.waba_id

          if (!code) {
            toast.error('Incomplete data from Facebook: missing authorization code')
            isConnectingFB.value = false
            return
          }

          exchangeCodeForToken(code, phoneNumberId, wabaId)
        } else if (response.error) {
          console.error('Facebook SDK error:', response.error)
          toast.error(`Facebook error: ${response.error.message || 'Unknown error'}`)
          isConnectingFB.value = false
        } else {
          toast.error('Facebook login was cancelled')
          isConnectingFB.value = false
        }
      },
      loginOptions
    )
  }

  async function exchangeCodeForToken(code: string, phoneNumberId: string, wabaId: string) {
    try {
      const response = await api.post('/accounts/exchange-token', {
        code,
        phone_id: phoneNumberId,
        waba_id: wabaId
      })

      const account = response.data.data.account
      const pin = response.data.data.pin

      if (account.status === 'pending_registration') {
        toast.warning('Account created. Phone registration required.')
      } else if (account.status === 'active') {
        toast.success('WhatsApp account connected successfully!')
        if (pin) {
          toast.info(`Your 2FA PIN: ${pin}. Please save it securely.`, { duration: 10000 })
        }
      }

      await options.onConnected?.(account, pin)
    } catch (error: any) {
      console.error('Failed to exchange Facebook code for access token:', error)
      toast.error(getErrorMessage(error, 'Failed to connect WhatsApp account'))
    } finally {
      isConnectingFB.value = false
    }
  }

  return {
    whatsappConfig,
    isConfigLoaded,
    isAvailable,
    isFBSDKLoaded,
    isConnectingFB,
    fetchWhatsAppConfig,
    launchWhatsAppSignup
  }
}
