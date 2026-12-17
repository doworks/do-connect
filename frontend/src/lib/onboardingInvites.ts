import { api } from '@/services/api'

// Sending a staff invitation from the setup wizard: creates a single-use
// invitation link locked to the email address. When email is set up on the
// server the link is also emailed there; either way the link comes back so
// it can be copied and shared by hand.

export interface InviteResult {
  /** The invitation link, to copy and share by hand if the email doesn't arrive. */
  link: string
  /** True when the server emailed the link to the person. */
  emailed: boolean
}

export function invitationLink(token: string): string {
  const basePath = ((window as any).__BASE_PATH__ ?? '').replace(/\/$/, '')
  return `${window.location.origin}${basePath}/register?invite=${encodeURIComponent(token)}`
}

export async function sendInvite(email: string, roleId: string, language = 'en'): Promise<InviteResult> {
  const response = await api.post('/invitations', { email, role_id: roleId, language })
  const data = response.data?.data ?? response.data ?? {}
  return { link: data.token ? invitationLink(data.token) : '', emailed: !!data.emailed }
}
