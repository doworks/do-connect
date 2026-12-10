import type { useContactsStore } from '@/stores/contacts'

// The most older pages to load looking for one message (100 messages each
// at most), so a message that isn't there can't load a chat's whole history.
const MAX_PAGES = 30

// Loads older messages of the open chat until messageId is among them.
// True when it is there to scroll to.
export async function loadUntilMessage(
  store: ReturnType<typeof useContactsStore>,
  contactId: string,
  messageId: string,
  account?: string,
): Promise<boolean> {
  for (let page = 0; page < MAX_PAGES; page++) {
    if (store.currentContact?.id !== contactId) return false
    if (store.messages.some(m => m.id === messageId)) return true
    // Scrolling up may be loading a page already: wait for it rather than skip.
    for (let wait = 0; store.isLoadingOlderMessages && wait < 50; wait++) {
      await new Promise(resolve => setTimeout(resolve, 100))
    }
    if (store.messages.some(m => m.id === messageId)) return true
    if (!store.hasMoreMessages) return false
    const before = store.messages.length
    await store.fetchOlderMessages(contactId, account)
    if (store.messages.length === before) return false
  }
  return store.messages.some(m => m.id === messageId)
}
