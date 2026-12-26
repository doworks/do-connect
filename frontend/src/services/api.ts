import axios, { type AxiosInstance, type AxiosError, type InternalAxiosRequestConfig } from 'axios'

// Get base path from server-injected config or fallback
const basePath = ((window as any).__BASE_PATH__ ?? '').replace(/\/$/, '')
const API_BASE_URL = import.meta.env.VITE_API_URL || `${basePath}/api`

// apiAssetUrl turns a server path such as "/api/contacts/<id>/photo" into an
// address the browser can load, wherever the API is served from.
export function apiAssetUrl(path?: string | null): string | undefined {
  if (!path) return undefined
  return path.startsWith('/api/') ? API_BASE_URL + path.slice(4) : path
}

export const api: AxiosInstance = axios.create({
  baseURL: API_BASE_URL,
  timeout: 30000,
  withCredentials: true,
  headers: {
    'Content-Type': 'application/json'
  }
})

// Helper to read a cookie by name
function getCookie(name: string): string | null {
  const match = document.cookie.match(new RegExp('(?:^|; )' + name + '=([^;]*)'))
  return match ? decodeURIComponent(match[1]) : null
}

/**
 * Build standard headers for native fetch() calls.
 * Includes X-Organization-ID (for org switching) and optionally X-CSRF-Token (for mutating requests).
 */
export function getRequestHeaders(opts?: { csrf?: boolean }): Record<string, string> {
  const headers: Record<string, string> = {}
  const selectedOrgId = localStorage.getItem('selected_organization_id')
  if (selectedOrgId) {
    headers['X-Organization-ID'] = selectedOrgId
  }
  if (opts?.csrf) {
    const csrfToken = getCookie('whm_csrf')
    if (csrfToken) {
      headers['X-CSRF-Token'] = csrfToken
    }
  }
  return headers
}

// Request interceptor to add CSRF token and organization header
api.interceptors.request.use(
  (config: InternalAxiosRequestConfig) => {
    // Add CSRF token on mutating requests (cookie-based auth sends cookies automatically)
    const method = (config.method || '').toUpperCase()
    if (method === 'POST' || method === 'PUT' || method === 'DELETE' || method === 'PATCH') {
      const csrfToken = getCookie('whm_csrf')
      if (csrfToken) {
        config.headers['X-CSRF-Token'] = csrfToken
      }
    }
    // Add organization override header for org switching
    const selectedOrgId = localStorage.getItem('selected_organization_id')
    if (selectedOrgId) {
      config.headers['X-Organization-ID'] = selectedOrgId
    }
    return config
  },
  (error: AxiosError) => {
    return Promise.reject(error)
  }
)

// Token refresh mutex — ensures only one refresh runs at a time.
// Without this, multiple concurrent 401s each trigger a refresh, but the
// single-use refresh token (JTI deleted from Redis) causes all but the first
// to fail, which clears auth and logs the user out.
let isRefreshing = false
let refreshSubscribers: Array<(success: boolean) => void> = []

function onRefreshComplete(success: boolean) {
  refreshSubscribers.forEach(cb => cb(success))
  refreshSubscribers = []
}

// refreshAccessToken posts to /auth/refresh. The refresh token is single-use
// with rotation, so two tabs refreshing at once would have the loser's token
// rejected as "revoked" and get logged out. The Web Locks API serializes the
// refresh across all same-origin tabs: each tab refreshes in turn using the
// cookie rotated by the previous holder, so every refresh succeeds instead of
// racing. The in-tab `isRefreshing` mutex still dedupes concurrent 401s within
// a single tab. Falls back to a plain request where Web Locks is unavailable
// (older browsers / insecure contexts).
//
// The X-CSRF-Token header is read when the request is sent, inside the lock:
// the tab ahead of us has just set a fresh whm_access cookie, so the server's
// CSRF check applies to this refresh, and it has rotated whm_csrf too.
// Without the header the refresh was refused (403) and the user logged out.
async function refreshAccessToken(): Promise<void> {
  const doRefresh = () =>
    axios.post(`${API_BASE_URL}/auth/refresh`, {}, {
      withCredentials: true,
      headers: getRequestHeaders({ csrf: true }),
    })

  if (navigator.locks?.request) {
    await navigator.locks.request('whm-token-refresh', async () => {
      await doRefresh()
    })
  } else {
    await doRefresh()
  }
}

// Response interceptor for error handling
api.interceptors.response.use(
  (response) => response,
  async (error: AxiosError) => {
    const originalRequest = error.config as InternalAxiosRequestConfig & { _retry?: boolean }

    // Skip token refresh logic for auth endpoints, except the live
    // connection's token: it needs a valid session like any other call, and
    // without a refresh the live updates stop once the access token expires.
    const url = originalRequest?.url || ''
    const isAuthEndpoint = url.startsWith('/auth/') && url !== '/auth/ws-token'

    // Handle 401 errors - try to refresh token (but not for auth endpoints)
    if (error.response?.status === 401 && !originalRequest._retry && !isAuthEndpoint) {
      originalRequest._retry = true

      // If a refresh is already in flight, queue this request to wait for it
      if (isRefreshing) {
        return new Promise((resolve, reject) => {
          refreshSubscribers.push((success: boolean) => {
            if (success) {
              resolve(api(originalRequest))
            } else {
              reject(error)
            }
          })
        })
      }

      isRefreshing = true

      try {
        // Browser sends whm_refresh cookie automatically via withCredentials.
        // Serialized across tabs via Web Locks to avoid single-use-token races.
        await refreshAccessToken()

        // Cookies are updated by the server response — notify waiting requests
        onRefreshComplete(true)
        isRefreshing = false

        // Retry the original request
        return api(originalRequest)
      } catch {
        // Refresh failed — notify waiting requests and redirect to login
        onRefreshComplete(false)
        isRefreshing = false

        localStorage.removeItem('user')
        localStorage.removeItem('auth_token')
        localStorage.removeItem('refresh_token')
        window.location.href = basePath + '/login'
      }
    }

    return Promise.reject(error)
  }
)

// API service methods
export const authService = {
  getWSToken: () => api.get('/auth/ws-token'),
  // Public: whether an invitation link still works, and for which organization.
  checkInvitation: (token: string) =>
    api.post<{ data: InvitationCheck }>('/auth/invitation', { token }),
}

export type InvitationStatus = 'pending' | 'used' | 'revoked' | 'expired' | 'invalid'

export interface InvitationCheck {
  status: InvitationStatus
  organization_name?: string
  email?: string
  expires_at?: string
}

export interface Invitation {
  id: string
  role_id: string
  role_name: string
  email?: string
  status: InvitationStatus
  expires_at: string
  used_at?: string
  revoked_at?: string
  created_at: string
  // Only in the answer to creating it; shown once.
  token?: string
}

export const invitationsService = {
  list: () => api.get<{ data: { invitations: Invitation[] } }>('/invitations'),
  create: (data: { role_id?: string; email?: string }) =>
    api.post<{ data: Invitation }>('/invitations', data),
  revoke: (id: string) => api.delete(`/invitations/${id}`),
}

export interface MobileDevice {
  id: string
  user_id: string
  user_name?: string
  user_email?: string
  name: string
  model: string
  platform: string
  app_version: string
  push_enabled: boolean
  current: boolean
  created_at: string
  last_seen_at: string
}

// Which clinic system staff login each user acts as in the patient panel.
export interface ClinicStaff { email: string; full_name: string; roles: string[]; more_roles: number }
export interface ClinicLink { user_id: string; clinic_user: string; acts_as: string; linked: boolean; staff_name?: string }
export const clinicLinksService = {
  links: () => api.get('/clinic-links'),
  searchStaff: (search: string) => api.get('/clinic-staff', { params: { search } }),
  link: (userId: string, clinicUser: string) => api.put(`/users/${userId}/clinic-user`, { clinic_user: clinicUser }),
}

export const mobileDevicesService = {
  list: (params?: { scope?: 'mine'; user_id?: string }) => api.get('/mobile/devices', { params }),
  remove: (id: string) => api.delete(`/mobile/devices/${id}`),
}

export const usersService = {
  list: (params?: { search?: string; page?: number; limit?: number; role_id?: string; online_only?: boolean }) =>
    api.get('/users', { params }),
  get: (id: string) => api.get(`/users/${id}`),
  create: (data: { email: string; password: string; full_name: string; role_id?: string }) =>
    api.post('/users', data),
  update: (id: string, data: { email?: string; password?: string; current_password?: string; full_name?: string; role_id?: string; is_active?: boolean }) =>
    api.put(`/users/${id}`, data),
  delete: (id: string) => api.delete(`/users/${id}`),
  me: () => api.get('/me'),
  updateSettings: (data: { email_notifications: boolean; new_message_alerts: boolean; campaign_updates: boolean; call_ringtone?: string }) =>
    api.put('/me/settings', data),
  updateMessageSound: (data: { message_sound: string; message_sound_volume: number | null; message_sound_when: string }) =>
    api.put('/me/message-sound', data),
  changePassword: (data: { current_password: string; new_password: string }) =>
    api.put('/me/password', data),
  updateAvailability: (isAvailable: boolean) =>
    api.put('/me/availability', { is_available: isAvailable }),
  listMyOrganizations: () => api.get('/me/organizations'),
}

export const apiKeysService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ api_keys: any[]; total?: number }>('/api-keys', { params }),
  get: (id: string) => api.get(`/api-keys/${id}`),
  create: (data: { name: string; expires_at?: string }) =>
    api.post('/api-keys', data),
  update: (id: string, data: { is_active?: boolean }) =>
    api.put(`/api-keys/${id}`, data),
  delete: (id: string) => api.delete(`/api-keys/${id}`)
}

export interface RefusedSummary {
  account_id: string
  events: number
  messages: number
  latest_at: string
  latest_reason: 'missing_signature' | 'wrong_signature'
}

export interface RefusedEvent {
  id: string
  created_at: string
  reason: 'missing_signature' | 'wrong_signature'
  message_count: number
  status_count: number
  messages?: { from: string; type: string; text?: string }[]
  accepted_at?: string
  accepted_by_name?: string
}

export const accountsService = {
  list: () => api.get('/accounts'),
  refusedSummary: () => api.get<{ data: { accounts: RefusedSummary[] } }>('/accounts/refused-events/summary'),
  refusedEvents: (id: string, params?: { page?: number; limit?: number }) =>
    api.get<{ data: { events: RefusedEvent[]; total: number } }>(`/accounts/${id}/refused-events`, { params }),
  acceptRefused: (id: string, eventId: string) => api.post(`/accounts/${id}/refused-events/${eventId}/accept`),
}

export const contactsService = {
  list: (params?: { search?: string; page?: number; limit?: number; tags?: string; filter?: string }) =>
    api.get('/contacts', { params }),
  get: (id: string) => api.get(`/contacts/${id}`),
  create: (data: any) => api.post('/contacts', data),
  update: (id: string, data: any) => api.put(`/contacts/${id}`, data),
  delete: (id: string) => api.delete(`/contacts/${id}`),
  assign: (id: string, userId: string | null) =>
    api.put(`/contacts/${id}/assign`, { user_id: userId }),
  updateTags: (id: string, tags: string[]) =>
    api.put(`/contacts/${id}/tags`, { tags }),
  getSessionData: (id: string) => api.get(`/contacts/${id}/session-data`),
  markRead: (id: string) => api.post(`/contacts/${encodeURIComponent(id)}/mark-read`),
  markUnread: (id: string) => api.post(`/contacts/${encodeURIComponent(id)}/mark-unread`),
  // Pins are personal: they order only the current user's chat list.
  pin: (id: string) => api.put(`/contacts/${encodeURIComponent(id)}/pin`),
  unpin: (id: string) => api.delete(`/contacts/${encodeURIComponent(id)}/pin`),
  // Undo a name a person typed: back to the clinic's (or WhatsApp's) name.
  resetName: (id: string) => api.delete(`/contacts/${encodeURIComponent(id)}/name`),
  // Done: off the to-do lists until the patient writes again; remindAt brings it back then.
  markDone: (id: string, remindAt?: string) =>
    api.put(`/contacts/${encodeURIComponent(id)}/done`, remindAt ? { remind_at: remindAt } : {}),
  reopen: (id: string) => api.delete(`/contacts/${encodeURIComponent(id)}/done`)
}

// Generic Import/Export Service
export interface ExportColumn {
  key: string
  label: string
}

export interface ExportConfig {
  table: string
  columns: ExportColumn[]
  default_columns: string[]
}

export interface ImportConfig {
  table: string
  required_columns: ExportColumn[]
  optional_columns: ExportColumn[]
  unique_column: string
}

export interface ImportResult {
  created: number
  updated: number
  skipped: number
  errors: number
  messages: string[]
}

export const dataService = {
  // Get export configuration for a table
  getExportConfig: (table: string) => api.get<ExportConfig>(`/export/${table}/config`),

  // Get import configuration for a table
  getImportConfig: (table: string) => api.get<ImportConfig>(`/import/${table}/config`),

  // Export data - returns CSV blob
  exportData: async (table: string, columns?: string[], filters?: Record<string, string>) => {
    const response = await api.post('/export', { table, columns, filters }, {
      responseType: 'blob'
    })
    return response
  },

  // Import data from CSV file
  importData: (table: string, file: File, updateOnDuplicate?: boolean, columnMapping?: Record<string, string>) => {
    const formData = new FormData()
    formData.append('file', file)
    formData.append('table', table)
    if (updateOnDuplicate) {
      formData.append('update_on_duplicate', 'true')
    }
    if (columnMapping) {
      formData.append('column_mapping', JSON.stringify(columnMapping))
    }
    return api.post<ImportResult>('/import', formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  }
}

// When the clinic takes calls and which staff ring.
export const callRulesService = {
  get: () => api.get('/calling/rules'),
  save: (rules: any) => api.put('/calling/rules', rules),
}

// Clinic features, answered by the clinic system through the Whatomate server.
export const clinicService = {
  context: (phone: string) => api.get('/clinic/context', { params: { phone } }),
  bookingOptions: (patient: string) => api.get('/clinic/booking-options', { params: { patient } }),
  slots: (params: { practitioner: string; date: string; appointment_type?: string; appointment?: string }) =>
    api.get('/clinic/slots', { params }),
  book: (data: any) => api.post('/clinic/book', data),
  reschedule: (data: any) => api.post('/clinic/reschedule', data),
  confirm: (appointment: string) => api.post('/clinic/confirm', { appointment }),
  unconfirm: (appointment: string) => api.post('/clinic/unconfirm', { appointment }),
  sendVisitMessage: (appointment: string, change: string) => api.post('/clinic/send-visit-message', { appointment, change }),
  cancel: (appointment: string, reason: string) => api.post('/clinic/cancel', { appointment, reason }),
  sendDocument: (doctype: string, name: string) => api.post('/clinic/send-document', { doctype, name }),
  sendHealthForm: (patient: string) => api.post('/clinic/send-health-form', { patient }),
  findPatients: (query: string) => api.get('/clinic/find-patients', { params: { query } }),
  createPatient: (data: any) => api.post('/clinic/patients', data),
  linkNumber: (patient: string, phone: string) => api.post('/clinic/link-number', { patient, phone }),
  // The person a shared number is for: the chat's name, reply language and photo follow them.
  setMainPatient: (patient: string, phone: string) => api.post('/clinic/main-patient', { patient, phone }),
  frappeLink: (base: string, doctype: string, name: string) =>
    `${base.replace(/\/$/, '')}/app/${doctype.toLowerCase().replace(/ /g, '-')}/${encodeURIComponent(name)}`,
}

export interface ForwardResult {
  contact_id: string
  status: 'sent' | 'held' | 'failed'
  reason?: string
  message_id?: string
}

export interface SavedToClinic {
  patient: string
  patient_name?: string
  kind: string
  file?: string
  by_user_id: string
  by_name: string
  at: string
}

export interface MessageSearchResult {
  message_id: string
  contact_id: string
  contact_name: string
  phone_number: string
  direction: 'incoming' | 'outgoing'
  message_type: string
  snippet: string
  created_at: string
}

export const messagesService = {
  // Messages containing some text, newest first, in the chats the user may open.
  search: (q: string, limit = 30) =>
    api.get<{ data: { results: MessageSearchResult[]; has_more: boolean } }>('/messages/search', { params: { q, limit } }),
  saveToClinic: (messageId: string, data: { patient: string; kind: string; note?: string }) =>
    api.post<{ data: SavedToClinic }>(`/messages/${messageId}/save-to-clinic`, data),
  forward: (messageId: string, contactIds: string[]) =>
    api.post<{ data: { results: ForwardResult[] } }>(`/messages/${messageId}/forward`, { contact_ids: contactIds }),
  retryMedia: (contactId: string, messageId: string) =>
    api.post(`/contacts/${contactId}/messages/${messageId}/download-media`),
  cancelHeld: (contactId: string, messageId: string) =>
    api.delete(`/contacts/${contactId}/messages/${messageId}/held`),
  list: (contactId: string, params?: { page?: number; limit?: number; before_id?: string; account?: string }) =>
    api.get(`/contacts/${contactId}/messages`, { params }),
  send: (
    contactId: string,
    data: {
      type: string
      content: any
      reply_to_message_id?: string
      whatsapp_account?: string
      // Interactive payload. Mirrors backend InteractiveContent.
      interactive?: {
        type: 'button' | 'cta_url' | 'list' | 'voice_call' | 'flow'
        body: string
        buttons?: Array<{ id: string; title: string }>
        button_text?: string
        url?: string
        // voice_call only
        display_text?: string
        ttl_minutes?: number
        // flow only
        flow_id?: string
        first_screen?: string
        header?: string
      }
    },
  ) => api.post(`/contacts/${contactId}/messages`, data),
  sendTemplate: (contactId: string, data: { template_name: string; template_params?: Record<string, string>; header_params?: Record<string, string>; button_params?: Record<string, string>; account_name?: string }, headerFile?: File) => {
    if (headerFile) {
      const formData = new FormData()
      formData.append('contact_id', contactId)
      formData.append('template_name', data.template_name)
      if (data.template_params) {
        formData.append('template_params', JSON.stringify(data.template_params))
      }
      if (data.header_params) {
        formData.append('header_params', JSON.stringify(data.header_params))
      }
      if (data.button_params) {
        formData.append('button_params', JSON.stringify(data.button_params))
      }
      if (data.account_name) {
        formData.append('account_name', data.account_name)
      }
      formData.append('header_file', headerFile)
      return api.post('/messages/template', formData, {
        headers: { 'Content-Type': 'multipart/form-data' }
      })
    }
    return api.post('/messages/template', { contact_id: contactId, ...data })
  },
  sendReaction: (contactId: string, messageId: string, emoji: string) =>
    api.post(`/contacts/${contactId}/messages/${messageId}/reaction`, { emoji })
}

export const templatesService = {
  list: (params?: { status?: string; category?: string; account?: string; search?: string; page?: number; limit?: number }) =>
    api.get<{ templates: any[]; total?: number }>('/templates', { params }),
  get: (id: string) => api.get(`/templates/${id}`),
  uploadMedia: (accountName: string, file: File) => {
    const formData = new FormData()
    formData.append('file', file)
    formData.append('account', accountName)
    return api.post('/templates/upload-media', formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  }
}

export const flowsService = {
  list: (params?: { account?: string; search?: string; page?: number; limit?: number }) =>
    api.get<{ flows: any[]; total?: number }>('/flows', { params }),
  create: (data: any) => api.post('/flows', data),
  update: (id: string, data: any) => api.put(`/flows/${id}`, data),
  delete: (id: string) => api.delete(`/flows/${id}`),
  saveToMeta: (id: string) => api.post(`/flows/${id}/save-to-meta`),
  publish: (id: string) => api.post(`/flows/${id}/publish`),
  duplicate: (id: string) => api.post(`/flows/${id}/duplicate`),
  sync: (whatsappAccount: string) => api.post('/flows/sync', { whatsapp_account: whatsappAccount })
}

export const campaignsService = {
  list: (params?: { status?: string; from?: string; to?: string; search?: string; page?: number; limit?: number }) =>
    api.get('/campaigns', { params }),
  get: (id: string) => api.get(`/campaigns/${id}`),
  create: (data: any) => api.post('/campaigns', data),
  update: (id: string, data: any) => api.put(`/campaigns/${id}`, data),
  delete: (id: string) => api.delete(`/campaigns/${id}`),
  start: (id: string) => api.post(`/campaigns/${id}/start`),
  pause: (id: string) => api.post(`/campaigns/${id}/pause`),
  cancel: (id: string) => api.post(`/campaigns/${id}/cancel`),
  retryFailed: (id: string) => api.post(`/campaigns/${id}/retry-failed`),
  // Recipients
  getRecipients: (id: string) => api.get(`/campaigns/${id}/recipients`),
  addRecipients: (id: string, recipients: Array<{ phone_number: string; recipient_name?: string; template_params?: Record<string, any> }>) =>
    api.post(`/campaigns/${id}/recipients/import`, { recipients }),
  deleteRecipient: (campaignId: string, recipientId: string) =>
    api.delete(`/campaigns/${campaignId}/recipients/${recipientId}`),
  // Media
  uploadMedia: (campaignId: string, file: File) => {
    const formData = new FormData()
    formData.append('file', file)
    return api.post(`/campaigns/${campaignId}/media`, formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  },
  getMedia: (campaignId: string) =>
    api.get(`/campaigns/${campaignId}/media`, { responseType: 'arraybuffer' })
}

export const chatbotService = {
  // Settings
  getSettings: () => api.get('/chatbot/settings'),
  updateSettings: (data: any) => api.put('/chatbot/settings', data),

  // Keywords
  listKeywords: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ rules: any[]; total?: number }>('/chatbot/keywords', { params }),
  getKeyword: (id: string) => api.get(`/chatbot/keywords/${id}`),
  createKeyword: (data: any) => api.post('/chatbot/keywords', data),
  updateKeyword: (id: string, data: any) => api.put(`/chatbot/keywords/${id}`, data),
  deleteKeyword: (id: string) => api.delete(`/chatbot/keywords/${id}`),

  // Flows
  listFlows: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ flows: any[]; total?: number }>('/chatbot/flows', { params }),
  getFlow: (id: string) => api.get(`/chatbot/flows/${id}`),
  createFlow: (data: any) => api.post('/chatbot/flows', data),
  updateFlow: (id: string, data: any) => api.put(`/chatbot/flows/${id}`, data),
  deleteFlow: (id: string) => api.delete(`/chatbot/flows/${id}`),

  // AI Contexts
  listAIContexts: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ contexts: any[]; total?: number }>('/chatbot/ai-contexts', { params }),
  getAIContext: (id: string) => api.get(`/chatbot/ai-contexts/${id}`),
  createAIContext: (data: any) => api.post('/chatbot/ai-contexts', data),
  updateAIContext: (id: string, data: any) => api.put(`/chatbot/ai-contexts/${id}`, data),
  deleteAIContext: (id: string) => api.delete(`/chatbot/ai-contexts/${id}`),

  // Agent Transfers
  listTransfers: (params?: {
    status?: string
    agent_id?: string
    team_id?: string
    limit?: number
    offset?: number
    include?: string // 'all' | 'contact,agent,team' etc.
  }) => api.get('/chatbot/transfers', { params }),
  createTransfer: (data: {
    contact_id: string
    whatsapp_account: string
    agent_id?: string
    notes?: string
    source?: string
  }) => api.post('/chatbot/transfers', data),
  pickNextTransfer: () => api.post('/chatbot/transfers/pick'),
  resumeTransfer: (id: string) => api.put(`/chatbot/transfers/${id}/resume`),
  assignTransfer: (id: string, agentId: string | null, teamId?: string | null) =>
    api.put(`/chatbot/transfers/${id}/assign`, { agent_id: agentId, team_id: teamId })
}

export interface CannedResponseButton {
  id: string
  title: string
  type?: 'reply' | 'url' | 'phone' | 'voice_call' | 'flow'
  url?: string
  phone_number?: string
  ttl_minutes?: number
  flow_id?: string
  screen?: string
}

export interface CannedResponse {
  id: string
  name: string
  shortcut: string
  content: string
  category: string
  is_active: boolean
  usage_count: number
  buttons?: CannedResponseButton[]
  created_at: string
  updated_at: string
}

interface CannedResponseUpsertPayload {
  name?: string
  shortcut?: string
  content?: string
  category?: string
  is_active?: boolean
  buttons?: CannedResponseButton[]
}

export const cannedResponsesService = {
  list: (params?: { category?: string; search?: string; active_only?: string; page?: number; limit?: number }) =>
    api.get<{ canned_responses: CannedResponse[]; total?: number }>('/canned-responses', { params }),
  get: (id: string) => api.get<CannedResponse>(`/canned-responses/${id}`),
  create: (data: CannedResponseUpsertPayload & { name: string; content: string }) =>
    api.post('/canned-responses', data),
  update: (id: string, data: CannedResponseUpsertPayload) =>
    api.put(`/canned-responses/${id}`, data),
  delete: (id: string) => api.delete(`/canned-responses/${id}`),
  use: (id: string) => api.post(`/canned-responses/${id}/use`)
}

export const agentAnalyticsService = {
  getSummary: (params?: { from?: string; to?: string; agent_id?: string }) =>
    api.get('/analytics/agents', { params }),
  // Per person and per day, in the organization's timezone. Needs analytics:read.
  getStaffReport: (params: { from: string; to: string }) =>
    api.get('/analytics/staff', { params })
}

// Meta WhatsApp Analytics Types
export type MetaAnalyticsType =
  | 'analytics'
  | 'conversation_analytics'
  | 'pricing_analytics'
  | 'template_analytics'
  | 'call_analytics'

export type MetaGranularity = 'HALF_HOUR' | 'DAY' | 'MONTH'

export interface MetaAnalyticsAccount {
  id: string
  name: string
  phone_id: string
}

export interface MetaMessagingDataPoint {
  start: number
  end: number
  sent: number
  delivered: number
}

interface MetaConversationDataPoint {
  start: number
  end: number
  conversation: number
  conversation_type: string
  conversation_direction: string
  conversation_category: string
  cost: number
}

export interface MetaPricingDataPoint {
  start: number
  end: number
  volume: number
  cost: number
  country?: string              // Country code (IN, US, etc.)
  pricing_type?: string         // FREE_CUSTOMER_SERVICE, FREE_ENTRY_POINT, REGULAR
  pricing_category?: string     // MARKETING, UTILITY, AUTHENTICATION, SERVICE, etc.
  tier?: string                 // Pricing tier
}

interface MetaTemplateCostItem {
  type: string    // amount_spent, cost_per_delivered, cost_per_url_button_click
  value?: number  // The cost value
}

interface MetaTemplateClickItem {
  type: string           // quick_reply_button, unique_url_button
  button_content: string // The button text
  count: number          // Number of clicks
}

export interface MetaTemplateDataPoint {
  start: number
  end: number
  template_id: string
  sent: number
  delivered: number
  read: number
  replied?: number
  clicked?: MetaTemplateClickItem[]  // Array of button click details
  cost?: MetaTemplateCostItem[]
}

export interface MetaCallDataPoint {
  start: number
  end: number
  count: number
  cost: number
  average_duration: number
  direction?: string // USER_INITIATED or BUSINESS_INITIATED
}

interface MetaAnalyticsData {
  id: string
  analytics?: {
    granularity: string
    data_points: MetaMessagingDataPoint[]
  }
  conversation_analytics?: {
    granularity: string
    data_points: MetaConversationDataPoint[]
  }
  pricing_analytics?: {
    granularity: string
    data_points: MetaPricingDataPoint[]
  }
  template_analytics?: {
    granularity: string
    data_points: MetaTemplateDataPoint[]
  }
  call_analytics?: {
    granularity: string
    data_points: MetaCallDataPoint[]
  }
}

export interface MetaAnalyticsResponse {
  account_id: string
  account_name: string
  data: MetaAnalyticsData | null
  template_names?: Record<string, string> // meta_template_id -> template name
  currency?: string // ISO 4217 code the WABA is billed in, from Meta
}

export const metaAnalyticsService = {
  get: (params: {
    account_id?: string
    analytics_type: MetaAnalyticsType
    start: string
    end: string
    granularity?: MetaGranularity
    template_ids?: string
  }) => api.get<{ accounts: MetaAnalyticsResponse[]; cached: boolean }>('/analytics/meta', { params }),

  getAccounts: () => api.get<{ accounts: MetaAnalyticsAccount[] }>('/analytics/meta/accounts'),

  refresh: () => api.post('/analytics/meta/refresh')
}

// Dashboard Widgets (customizable analytics)
export interface DashboardWidget {
  id: string
  name: string
  description: string
  data_source: string
  metric: string
  field: string
  filters: Array<{ field: string; operator: string; value: string }>
  display_type: string
  chart_type: string
  group_by_field: string
  show_change: boolean
  color: string
  size: string
  display_order: number
  grid_x: number
  grid_y: number
  grid_w: number
  grid_h: number
  config: Record<string, any>
  is_shared: boolean
  is_default: boolean
  is_owner: boolean
  created_by: string
  created_at: string
  updated_at: string
}

export interface WidgetData {
  widget_id: string
  value: number
  change: number
  prev_value: number
  chart_data: Array<{ label: string; value: number }>
  data_points: Array<{ label: string; value: number; color?: string }>
  grouped_series?: {
    labels: string[]
    datasets: Array<{ label: string; data: number[] }>
  }
  table_rows?: Array<{
    id: string
    label: string
    sub_label: string
    status: string
    direction?: string
    created_at: string
  }>
}

interface DataSourceInfo {
  name: string
  label: string
  fields: string[]
}

export interface LayoutItem {
  id: string
  grid_x: number
  grid_y: number
  grid_w: number
  grid_h: number
}

export const widgetsService = {
  list: () => api.get<{ widgets: DashboardWidget[] }>('/widgets'),
  create: (data: {
    name: string
    description?: string
    data_source: string
    metric: string
    field?: string
    filters?: Array<{ field: string; operator: string; value: string }>
    display_type?: string
    chart_type?: string
    group_by_field?: string
    show_change?: boolean
    color?: string
    size?: string
    config?: Record<string, any>
    is_shared?: boolean
  }) => api.post<DashboardWidget>('/widgets', data),
  update: (id: string, data: Partial<{
    name: string
    description: string
    data_source: string
    metric: string
    field: string
    filters: Array<{ field: string; operator: string; value: string }>
    display_type: string
    chart_type: string
    group_by_field: string
    show_change: boolean
    color: string
    size: string
    config: Record<string, any>
    is_shared: boolean
  }>) => api.put<DashboardWidget>(`/widgets/${id}`, data),
  delete: (id: string) => api.delete(`/widgets/${id}`),
  getAllData: (params?: { from?: string; to?: string }) =>
    api.get<{ data: Record<string, WidgetData> }>('/widgets/data', { params }),
  getDataSources: () => api.get<{
    data_sources: DataSourceInfo[]
    metrics: string[]
    display_types: string[]
    operators: Array<{ value: string; label: string }>
  }>('/widgets/data-sources'),
  saveLayout: (layout: LayoutItem[]) =>
    api.post('/widgets/layout', { layout })
}

export const organizationService = {
  getSettings: () => api.get('/org/settings'),
  updateSettings: (data: {
    mask_phone_numbers?: boolean
    default_country_code?: string
    unlock_template_en?: string
    unlock_template_ar?: string
    timezone?: string
    date_format?: string
    name?: string
    calling_enabled?: boolean
    max_call_duration?: number
    transfer_timeout_secs?: number
    hold_music_file?: string
    ringback_file?: string
    incoming_call_mode?: string
    ring_no_answer?: string
    waiting_sound?: string
    decline_ends_call?: boolean
    message_sound_enabled?: boolean
    message_sound?: string
    message_sound_volume?: number
    message_sound_when?: string
    meta_app_id?: string
    meta_config_id?: string
    meta_app_secret?: string
  }) => api.put('/org/settings', data),
  uploadOrgAudio: (file: File, type: 'hold_music' | 'ringback') => {
    const formData = new FormData()
    formData.append('file', file)
    return api.post(`/org/audio?type=${type}`, formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  }
}

// Organizations
export interface Organization {
  id: string
  name: string
  slug?: string
  created_at: string
}

export const organizationsService = {
  list: () => api.get<{ organizations: Organization[] }>('/organizations'),
  create: (data: { name: string }) => api.post('/organizations', data),
  // Members
  addMember: (data: { user_id?: string; email?: string; role_id?: string }) =>
    api.post('/organizations/members', data),
}

export interface Webhook {
  id: string
  name: string
  url: string
  events: string[]
  headers: Record<string, string>
  is_active: boolean
  has_secret: boolean
  created_at: string
  updated_at: string
}

export interface WebhookEvent {
  value: string
  label: string
  description: string
}

export interface Team {
  id: string
  name: string
  description: string
  assignment_strategy: 'round_robin' | 'load_balanced' | 'manual'
  per_agent_timeout_secs: number
  is_active: boolean
  member_count: number
  members?: TeamMember[]
  created_by_id?: string
  created_by_name?: string
  updated_by_id?: string
  updated_by_name?: string
  created_at: string
  updated_at: string
}

export interface TeamMember {
  id: string
  team_id?: string
  user_id: string
  role: 'manager' | 'agent'
  last_assigned_at: string | null
  // Flat structure from API
  full_name: string
  email: string
  is_available: boolean
  // Optional nested user for local additions
  user?: {
    id: string
    full_name: string
    email: string
    is_available: boolean
  }
}

export const teamsService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ teams: Team[] }>('/teams', { params }),
  get: (id: string) => api.get<{ team: Team }>(`/teams/${id}`),
  create: (data: {
    name: string
    description?: string
    assignment_strategy?: 'round_robin' | 'load_balanced' | 'manual'
    per_agent_timeout_secs?: number
  }) => api.post<{ team: Team }>('/teams', data),
  update: (id: string, data: {
    name?: string
    description?: string
    assignment_strategy?: 'round_robin' | 'load_balanced' | 'manual'
    per_agent_timeout_secs?: number
    is_active?: boolean
  }) => api.put<{ team: Team }>(`/teams/${id}`, data),
  delete: (id: string) => api.delete(`/teams/${id}`),
  // Members
  listMembers: (teamId: string) => api.get<{ members: TeamMember[] }>(`/teams/${teamId}/members`),
  addMember: (teamId: string, data: { user_id: string; role?: 'manager' | 'agent' }) =>
    api.post<{ member: TeamMember }>(`/teams/${teamId}/members`, data),
  removeMember: (teamId: string, userId: string) =>
    api.delete(`/teams/${teamId}/members/${userId}`)
}

// Audit Logs
export interface AuditLogChange {
  field: string
  old_value: any
  new_value: any
}

export interface AuditLogEntry {
  id: string
  resource_type: string
  resource_id: string
  user_id: string
  user_name: string
  action: 'created' | 'updated' | 'deleted'
  changes: AuditLogChange[]
  created_at: string
}

export const auditLogsService = {
  get: (id: string) =>
    api.get<AuditLogEntry>(`/audit-logs/${id}`),
  list: (params?: {
    resource_type?: string
    resource_id?: string
    user_id?: string
    action?: string
    from?: string
    to?: string
    page?: number
    limit?: number
  }) =>
    api.get<{ audit_logs: AuditLogEntry[]; total: number }>('/audit-logs', { params }),
}

export interface WebhookDelivery {
  id: string
  event: string
  status: 'pending' | 'delivered' | 'failed'
  attempts: number
  last_error?: string
  last_status_code?: number
  next_attempt_at?: string
  delivered_at?: string
  created_at: string
}

export const webhooksService = {
  deliveries: (id: string, params?: { status?: string; page?: number; limit?: number }) =>
    api.get(`/webhooks/${id}/deliveries`, { params }),
  resendDelivery: (id: string, deliveryId: string) =>
    api.post(`/webhooks/${id}/deliveries/${deliveryId}/resend`),
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ webhooks: Webhook[]; available_events: WebhookEvent[]; total?: number }>('/webhooks', { params }),
  get: (id: string) => api.get<Webhook>(`/webhooks/${id}`),
  create: (data: {
    name: string
    url: string
    events: string[]
    headers?: Record<string, string>
    secret?: string
  }) => api.post<Webhook>('/webhooks', data),
  update: (id: string, data: {
    name?: string
    url?: string
    events?: string[]
    headers?: Record<string, string>
    secret?: string
    is_active?: boolean
  }) => api.put<Webhook>(`/webhooks/${id}`, data),
  delete: (id: string) => api.delete(`/webhooks/${id}`),
  test: (id: string) => api.post(`/webhooks/${id}/test`)
}

export interface CustomAction {
  id: string
  name: string
  icon: string
  action_type: 'webhook' | 'url' | 'javascript'
  config: {
    url?: string
    method?: string
    headers?: Record<string, string>
    body?: string
    open_in_new_tab?: boolean
    code?: string
  }
  is_active: boolean
  display_order: number
  created_at: string
  updated_at: string
}

export interface ActionResult {
  success: boolean
  message?: string
  redirect_url?: string
  clipboard?: string
  toast?: {
    message: string
    type: 'success' | 'error' | 'info' | 'warning'
  }
  data?: Record<string, any>
}

export const customActionsService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ custom_actions: CustomAction[]; total?: number }>('/custom-actions', { params }),
  get: (id: string) => api.get<CustomAction>(`/custom-actions/${id}`),
  create: (data: {
    name: string
    icon?: string
    action_type: 'webhook' | 'url' | 'javascript'
    config: Record<string, any>
    is_active?: boolean
    display_order?: number
  }) => api.post<CustomAction>('/custom-actions', data),
  update: (id: string, data: {
    name?: string
    icon?: string
    action_type?: 'webhook' | 'url' | 'javascript'
    config?: Record<string, any>
    is_active?: boolean
    display_order?: number
  }) => api.put<CustomAction>(`/custom-actions/${id}`, data),
  delete: (id: string) => api.delete(`/custom-actions/${id}`),
  execute: (id: string, contactId: string) =>
    api.post<ActionResult>(`/custom-actions/${id}/execute`, { contact_id: contactId })
}

// Roles and Permissions
export interface Permission {
  id: string
  resource: string
  action: string
  description: string
  key: string // "resource:action"
}

export interface Role {
  id: string
  name: string
  description: string
  is_system: boolean
  is_default: boolean
  permissions: string[] // ["resource:action", ...]
  user_count: number
  created_at: string
  updated_at: string
}

export const rolesService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ roles: Role[] }>('/roles', { params }),
  get: (id: string) => api.get<Role>(`/roles/${id}`),
  create: (data: { name: string; description?: string; is_default?: boolean; permissions: string[] }) =>
    api.post<Role>('/roles', data),
  update: (id: string, data: { name?: string; description?: string; is_default?: boolean; permissions?: string[] }) =>
    api.put<Role>(`/roles/${id}`, data),
  delete: (id: string) => api.delete(`/roles/${id}`)
}

export const permissionsService = {
  list: () => api.get<{ permissions: Permission[] }>('/permissions')
}

// Tags
export interface Tag {
  name: string
  color: string
  created_at: string
  updated_at: string
}

export const tagsService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ tags: Tag[]; total?: number; page?: number; limit?: number }>('/tags', { params }),
  create: (data: { name: string; color?: string }) =>
    api.post<Tag>('/tags', data),
  update: (name: string, data: { name?: string; color?: string }) =>
    api.put<Tag>(`/tags/${encodeURIComponent(name)}`, data),
  delete: (name: string) => api.delete(`/tags/${encodeURIComponent(name)}`)
}

// Conversation Notes
export interface ConversationNote {
  id: string
  contact_id: string
  created_by_id: string
  created_by_name: string
  content: string
  created_at: string
  updated_at: string
}

export const notesService = {
  list: (contactId: string, params?: { limit?: number; before?: string }) =>
    api.get<{ notes: ConversationNote[]; total: number; has_more: boolean }>(`/contacts/${contactId}/notes`, { params }),
  create: (contactId: string, data: { content: string }) =>
    api.post<ConversationNote>(`/contacts/${contactId}/notes`, data),
  update: (contactId: string, noteId: string, data: { content: string }) =>
    api.put<ConversationNote>(`/contacts/${contactId}/notes/${noteId}`, data),
  delete: (contactId: string, noteId: string) =>
    api.delete(`/contacts/${contactId}/notes/${noteId}`)
}

// Calling - Call Logs & IVR Flows
export interface CallLog {
  id: string
  organization_id: string
  whatsapp_account: string
  contact_id: string
  whatsapp_call_id: string
  caller_phone: string
  direction: 'incoming' | 'outgoing'
  status: 'ringing' | 'answered' | 'completed' | 'missed' | 'rejected' | 'failed' | 'initiating' | 'accepted' | 'transferring'
  duration: number
  ivr_flow_id?: string
  ivr_path?: Record<string, any>
  agent_id?: string
  started_at?: string
  answered_at?: string
  ended_at?: string
  disconnected_by?: 'client' | 'agent' | 'system'
  error_message?: string
  recording_s3_key?: string
  recording_duration?: number
  contact?: {
    id: string
    phone_number: string
    profile_name: string
  }
  agent?: {
    id: string
    full_name: string
    email: string
  }
  ivr_flow?: IVRFlow
  created_at: string
  updated_at: string
}

// v2 Node-based IVR Flow types
export type IVRNodeType = 'greeting' | 'menu' | 'gather' | 'http_callback' | 'transfer' | 'goto_flow' | 'timing' | 'hangup'

export interface IVRNodePosition {
  x: number
  y: number
}

export interface IVRNode {
  id: string
  type: IVRNodeType
  label: string
  position: IVRNodePosition
  config: Record<string, any>
}

export interface IVREdge {
  from: string
  to: string
  condition: string
}

export interface IVRFlowData {
  version: 2
  nodes: IVRNode[]
  edges: IVREdge[]
  entry_node: string
}

// v2 Node-based Chatbot Flow types. Mirrors IVR's graph shape with a
// chat-specific node-type union. Only types listed in the union are
// implemented today; others land in Phase 3.
export type ChatNodeType =
  | 'start'
  | 'message'
  | 'buttons'
  | 'end'
  | 'prompt'
  | 'api_call'
  | 'condition'
  | 'timing'
  | 'set_variable'
  | 'ai_response'
  | 'transfer'
  | 'webhook'
  | 'goto_flow'
  | 'whatsapp_flow'

export interface ChatNode {
  id: string
  type: ChatNodeType
  label: string
  position: IVRNodePosition
  config: Record<string, any>
}

export interface ChatEdge {
  from: string
  to: string
  condition: string
}

export interface ChatFlowGraph {
  version: 2
  nodes: ChatNode[]
  edges: ChatEdge[]
  entry_node: string
}

export interface IVRFlow {
  id: string
  organization_id: string
  whatsapp_account: string
  name: string
  description: string
  is_active: boolean
  is_call_start: boolean
  is_outgoing_end: boolean
  menu: IVRFlowData
  welcome_audio_url: string
  created_at: string
  updated_at: string
}

export interface CallTransfer {
  id: string
  organization_id: string
  call_log_id: string
  whatsapp_call_id: string
  caller_phone: string
  contact_id: string
  whatsapp_account: string
  status: 'waiting' | 'connected' | 'completed' | 'abandoned' | 'no_answer'
  team_id?: string
  agent_id?: string
  initiating_agent_id?: string
  transferred_at: string
  connected_at?: string
  completed_at?: string
  hold_duration: number
  talk_duration: number
  ivr_path?: Record<string, any>
  contact?: {
    id: string
    phone_number: string
    profile_name: string
  }
  agent?: {
    id: string
    full_name: string
    email: string
  }
  initiating_agent?: {
    id: string
    full_name: string
    email: string
  }
  team?: {
    id: string
    name: string
  }
  call_log?: CallLog
  created_at: string
  updated_at: string
}

// Outgoing Calls
export interface CallPermission {
  id: string
  contact_id: string
  whatsapp_account: string
  status: 'pending' | 'accepted' | 'declined' | 'expired'
  message_id?: string
  requested_at: string
  responded_at?: string
  expires_at?: string
}

export const outgoingCallsService = {
  initiate: (data: { contact_id: string; whatsapp_account: string; sdp_offer: string }) =>
    api.post<{ call_log_id: string; sdp_answer: string }>('/calls/outgoing', data),
  hangup: (callLogId: string) =>
    api.post(`/calls/outgoing/${callLogId}/hangup`),
  requestPermission: (data: { contact_id: string; whatsapp_account: string }) =>
    api.post<{ permission_id: string }>('/calls/permission-request', data),
  getPermission: (contactId: string, whatsappAccount: string) =>
    api.get<CallPermission>(`/calls/permission/${contactId}`, { params: { whatsapp_account: whatsappAccount } }),
  getICEServers: () =>
    api.get<{ ice_servers: Array<{ urls: string[]; username?: string; credential?: string }> }>('/calls/ice-servers'),
}

export const callLogsService = {
  list: (params?: { status?: string; account?: string; contact_id?: string; direction?: string; ivr_flow_id?: string; phone?: string; from?: string; to?: string; page?: number; limit?: number }) =>
    api.get<{ call_logs: CallLog[]; total: number }>('/call-logs', { params }),
  get: (id: string) => api.get<CallLog>(`/call-logs/${id}`),
  getRecordingURL: (id: string) =>
    api.get<{ url: string; duration: number }>(`/call-logs/${id}/recording`),
  hold: (id: string) =>
    api.post<{ status: string }>(`/call-logs/${id}/hold`),
  resume: (id: string) =>
    api.post<{ status: string }>(`/call-logs/${id}/resume`),
}

export const callTransfersService = {
  list: (params?: { status?: string; page?: number; limit?: number }) =>
    api.get<{ call_transfers: CallTransfer[]; total: number }>('/call-transfers', { params }),
  get: (id: string) => api.get<CallTransfer>(`/call-transfers/${id}`),
  connect: (id: string, sdpOffer: string) =>
    api.post<{ sdp_answer: string }>(`/call-transfers/${id}/connect`, { sdp_offer: sdpOffer }),
  hangup: (id: string) =>
    api.post(`/call-transfers/${id}/hangup`),
  initiate: (data: { call_log_id: string; team_id: string; agent_id?: string }) =>
    api.post<{ status: string }>('/call-transfers/initiate', data),
}

export const ivrFlowsService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ ivr_flows: IVRFlow[]; total: number }>('/ivr-flows', { params }),
  get: (id: string) => api.get<IVRFlow>(`/ivr-flows/${id}`),
  create: (data: { whatsapp_account: string; name: string; description?: string; is_call_start?: boolean; menu: IVRFlowData; welcome_audio_url?: string }) =>
    api.post<IVRFlow>('/ivr-flows', data),
  update: (id: string, data: { name?: string; description?: string; is_active?: boolean; is_call_start?: boolean; is_outgoing_end?: boolean; menu?: IVRFlowData; welcome_audio_url?: string }) =>
    api.put<IVRFlow>(`/ivr-flows/${id}`, data),
  delete: (id: string) => api.delete(`/ivr-flows/${id}`),
  uploadAudio: (file: File) => {
    const formData = new FormData()
    formData.append('file', file)
    return api.post('/ivr-flows/audio', formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  },
  getAudioUrl: (filename: string) => `${api.defaults.baseURL}/ivr-flows/audio/${encodeURIComponent(filename)}`
}

export default api
