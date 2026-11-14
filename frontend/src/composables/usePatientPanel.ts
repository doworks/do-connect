import { ref, watch } from 'vue'
import { useContactsStore } from '@/stores/contacts'
import { useClinicStore } from '@/stores/clinic'

// The clinic record for the open chat (PatientStrip) and the side panel with
// the patient's details and clinic actions (PatientPanel). Nothing shows when
// no clinic system is set up.
export function usePatientPanel() {
  const contactsStore = useContactsStore()
  const clinic = useClinicStore()
  const patientPanelView = ref('overview')
  const isPatientPanelOpen = ref(false)

  watch(() => contactsStore.currentContact?.phone_number, (phone) => {
    if (phone) clinic.load(phone)
    else clinic.clear()
  }, { immediate: true })

  // A patient's reply can confirm or change their visit in the clinic system (a reminder's
  // Yes or No): refresh the panel shortly after one arrives, once the clinic has handled it.
  let refreshTimer: ReturnType<typeof setTimeout> | undefined
  watch(() => {
    const list = contactsStore.messages
    const last = list[list.length - 1]
    return `${contactsStore.currentContact?.id || ''}|${last?.direction === 'incoming' ? last.id : ''}`
  }, (now, before) => {
    const [contact, message] = now.split('|')
    const [previousContact] = (before || '').split('|')
    if (!message || contact !== previousContact) return
    clearTimeout(refreshTimer)
    refreshTimer = setTimeout(() => clinic.reload({ quiet: true }), 3000)
  })

  function openPatientPanel(view: string) {
    patientPanelView.value = view
    isPatientPanelOpen.value = true
  }

  return { patientPanelView, isPatientPanelOpen, openPatientPanel }
}
