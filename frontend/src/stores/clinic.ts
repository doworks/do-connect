import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { clinicService } from '@/services/api'

export interface ClinicVisit {
  name: string
  date: string
  time?: string
  practitioner?: string
  practitioner_name: string
  color?: string
  type?: string
  status?: string
  confirmed?: boolean
}

export interface ClinicInvoice {
  name: string
  date: string
  outstanding: number
}

export interface ClinicPatient {
  name: string
  patient_name: string
  sex?: string
  age?: string
  file_number: string
  cpr_masked?: string
  language: string
  flags?: { label: string; level: 'danger' | 'warning' }[]
  next_appointment?: ClinicVisit | null
  last_visit?: ClinicVisit | null
  balance?: { due: number; credit: number; awaiting_insurance?: number; currency: string; invoices: ClinicInvoice[] } | null
  sessions?: { label: string; done: number; total: number }[]
  insurance?: { company: string; expires?: string } | null
  health_form?: { status: string; date?: string } | null
  open_tasks?: number
  // A handoff for their next visit, or (clinical staff only) a visit or procedure note.
  notes?: { text: string; by: string; at?: string; kind?: 'next_visit' | 'visit' | 'procedure' }[]
}

export interface ClinicContext {
  phone: string
  frappe_url?: string
  // Patients come main person first: chosen by staff (main_chosen) or the eldest.
  patients: ClinicPatient[]
  main_patient?: string | null
  main_chosen?: boolean
  can_create: boolean
  can_link: boolean
  can_book: boolean
  can_view_billing: boolean
  file_kinds?: string[]
}

const STORAGE_KEY = 'clinic_selected_patient'

function readSelected(): Record<string, string> {
  try {
    return JSON.parse(localStorage.getItem(STORAGE_KEY) || '{}')
  } catch {
    return {}
  }
}

export const useClinicStore = defineStore('clinic', () => {
  const context = ref<ClinicContext | null>(null)
  const isLoading = ref(false)
  const selectedName = ref('')
  let requestedPhone = ''

  const selected = computed<ClinicPatient | null>(() => {
    const patients = context.value?.patients || []
    return patients.find(p => p.name === selectedName.value) || patients[0] || null
  })

  // quiet: refresh what's shown without the loading state (after the patient replies).
  async function load(phone: string, { quiet = false } = {}) {
    requestedPhone = phone
    if (!quiet) isLoading.value = true
    try {
      const response = await clinicService.context(phone)
      // Staff may have moved to another chat while this was loading.
      if (requestedPhone !== phone) return
      context.value = response.data.data
      selectedName.value = readSelected()[phone] || ''
    } catch {
      // A failed refresh keeps what is shown; only a first load with no answer shows nothing.
      if (requestedPhone === phone && !quiet && context.value?.phone !== phone) context.value = null
    } finally {
      if (requestedPhone === phone) isLoading.value = false
    }
  }

  function clear() {
    requestedPhone = ''
    context.value = null
    selectedName.value = ''
  }

  // Which family member this chat is about, remembered per number.
  function select(patient: string) {
    selectedName.value = patient
    if (!context.value) return
    try {
      const saved = readSelected()
      saved[context.value.phone] = patient
      localStorage.setItem(STORAGE_KEY, JSON.stringify(saved))
    } catch { /* only a convenience */ }
  }

  function reload({ quiet = false } = {}) {
    if (context.value) return load(context.value.phone, { quiet })
  }

  return { context, isLoading, selected, load, clear, select, reload }
})
