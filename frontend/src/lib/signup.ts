import { api } from '@/services/api'

// Public self sign-up and the setup wizard that follows it.

export interface SignupConfig {
  enabled: boolean
  trial_days: number
}

export interface SignupForm {
  company_name: string
  full_name: string
  email: string
  password: string
  language: 'en' | 'ar'
}

export type Industry = 'clinic' | 'school' | 'retail' | 'other'

export interface OnboardingState {
  applies: boolean
  completed: boolean
  step: number
  company_name: string
  country: string
  timezone: string
  industry: Industry | ''
  whatsapp_connected: boolean
  trial_ends_at?: string
  trial_days: number
  trial_days_left: number
}

export const SIGNUP_MIN_PASSWORD = 12
export const SETUP_STEPS = 4

/** Error type the server gives when a code is wrong, expired or used up. */
export type CodeError = 'WrongCode' | 'CodeExpired' | 'TooManyAttempts' | 'ResendTooSoon' | 'SignupPending'

let configCache: Promise<SignupConfig> | null = null

export function getSignupConfig(): Promise<SignupConfig> {
  if (!configCache) {
    configCache = api
      .get('/signup/config')
      .then(r => r.data.data as SignupConfig)
      .catch(() => {
        configCache = null
        return { enabled: false, trial_days: 14 }
      })
  }
  return configCache
}

export async function signup(form: SignupForm) {
  const r = await api.post('/signup', form)
  return r.data.data as { email: string; resend_after_secs: number; code_valid_for_mins: number }
}

export async function verifySignup(email: string, code: string) {
  const r = await api.post('/signup/verify', { email, code })
  return r.data.data
}

export async function resendSignupCode(email: string, language: string) {
  const r = await api.post('/signup/resend', { email, language })
  return r.data.data as { resend_after_secs: number }
}

export async function getOnboarding(): Promise<OnboardingState> {
  const r = await api.get('/onboarding')
  return r.data.data
}

export async function saveOnboarding(patch: Partial<Pick<OnboardingState, 'step' | 'completed' | 'company_name' | 'country' | 'timezone' | 'industry'>>): Promise<OnboardingState> {
  const r = await api.put('/onboarding', patch)
  return r.data.data
}

/**
 * Whether a person who just signed in should land on the setup wizard: an
 * admin of a company that signed up by itself and hasn't finished setting up.
 */
export async function shouldOpenSetup(canManageOrg: boolean): Promise<boolean> {
  if (!canManageOrg) return false
  try {
    const s = await getOnboarding()
    return s.applies && !s.completed
  } catch {
    return false
  }
}

/** The error type in an API error, e.g. "WrongCode". */
export function apiErrorType(error: any): string {
  return error?.response?.data?.error_type || ''
}

/** Where the sign-up email is kept between /signup and /verify. */
export const PENDING_EMAIL_KEY = 'signup_pending_email'

/** "14 days" / "14 يوماً", for the trial lines. */
export function formatDays(n: number, locale: string): string {
  if (locale === 'ar') {
    if (n === 1) return 'يوم واحد'
    if (n === 2) return 'يومان'
    if (n >= 3 && n <= 10) return `${n} أيام`
    return `${n} يوماً`
  }
  return n === 1 ? '1 day' : `${n} days`
}

/** Text direction for a language. */
export function dirFor(locale: string): 'rtl' | 'ltr' {
  return locale === 'ar' ? 'rtl' : 'ltr'
}
