import { api } from '@/services/api'

// Sending a staff invitation from the setup wizard. The invitations API is
// being built separately; this is the one place that calls it, so wiring it
// to the final route and shape only touches this function.

export interface InviteResult {
  /** The invitation link, to copy and share by hand if the email doesn't arrive. */
  link: string
}

export async function sendInvite(email: string, roleId: string): Promise<InviteResult> {
  const response = await api.post('/invitations', { email, role_id: roleId })
  const data = response.data?.data ?? response.data ?? {}
  return { link: data.link ?? '' }
}
