import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { toast } from 'vue-sonner'
import { contactsService } from '@/services/api'
import { getErrorMessage } from '@/lib/api-utils'
import { useContactsStore, type Contact } from '@/stores/contacts'
import { useAuthStore } from '@/stores/auth'
import { useUsersStore } from '@/stores/users'

// The chat whose rename box is open; one box serves the list and the header.
const renameTarget = ref<Contact | null>(null)
// The chat whose "remind me" box is open.
const remindTarget = ref<Contact | null>(null)

// Read / unread, pin and rename from the chat list and the chat header, and
// who a chat belongs to.
export function useContactActions() {
  const router = useRouter()
  const { t } = useI18n()
  const contactsStore = useContactsStore()
  const authStore = useAuthStore()
  const usersStore = useUsersStore()

  async function markContactUnread(contact: Contact) {
    try {
      await contactsService.markUnread(contact.id)
      contactsStore.markContactUnread(contact.id)
      if (contactsStore.currentContact?.id === contact.id) router.push({ name: 'chat-conversation' })
    } catch (error) {
      toast.error(getErrorMessage(error, t('chat.markUnreadFailed')))
    }
  }

  async function markContactReadFromList(contact: Contact) {
    try {
      await contactsService.markRead(contact.id)
      contactsStore.markContactRead(contact.id)
    } catch (error) {
      toast.error(getErrorMessage(error, t('chat.markUnreadFailed')))
    }
  }

  // The owner fields of a contact once it is assigned to userId (or to nobody).
  function assigneeFields(userId: string | null) {
    return {
      assigned_user_id: userId || undefined,
      assigned_user_name: userId
        ? (userId === authStore.user?.id ? authStore.user?.full_name : usersStore.users.find(u => u.id === userId)?.full_name)
        : undefined
    }
  }

  // Apply changed fields to the chat's list row and, if open, the chat itself.
  function patchContact(id: string, changes: Partial<Contact>) {
    const row = contactsStore.contacts.find(c => c.id === id)
    if (row) Object.assign(row, changes)
    if (contactsStore.currentContact?.id === id) {
      contactsStore.currentContact = { ...contactsStore.currentContact, ...changes }
    }
  }

  async function togglePin(contact: Contact) {
    const pinned = !contact.pinned
    try {
      await (pinned ? contactsService.pin(contact.id) : contactsService.unpin(contact.id))
      patchContact(contact.id, { pinned })
    } catch (error) {
      toast.error(getErrorMessage(error, t('chat.pinFailed')))
    }
  }

  function openRename(contact: Contact | null) {
    renameTarget.value = contact
  }

  function closeRename() {
    renameTarget.value = null
  }

  // Fields of a saved contact that a rename changes.
  function nameFields(data: any): Partial<Contact> {
    return { name: data.name, profile_name: data.profile_name, metadata: data.metadata || {} }
  }

  async function renameContact(contact: Contact, name: string): Promise<boolean> {
    try {
      const response = await contactsService.update(contact.id, { profile_name: name })
      patchContact(contact.id, nameFields(response.data.data))
      toast.success(t('chat.renamed'))
      return true
    } catch (error) {
      toast.error(getErrorMessage(error, t('chat.renameFailed')))
      return false
    }
  }

  async function resetContactName(contact: Contact): Promise<boolean> {
    try {
      const response = await contactsService.resetName(contact.id)
      patchContact(contact.id, nameFields(response.data.data))
      toast.success(t('chat.renamed'))
      return true
    } catch (error) {
      toast.error(getErrorMessage(error, t('chat.renameFailed')))
      return false
    }
  }

  // Fields a done / reopen answer changes on the chat.
  function doneFields(data: any): Partial<Contact> {
    return {
      done_at: data.done_at || undefined,
      done_by: data.done_by || undefined,
      remind_at: data.remind_at || undefined,
      reminded_at: data.reminded_at || undefined,
      waiting_since: data.waiting_since || undefined,
      marked_unread: !!data.marked_unread,
      unread_count: data.unread_count ?? 0,
    }
  }

  // Done: off the to-do lists until the patient writes again, or until remindAt.
  async function markDone(contact: Contact, remindAt?: Date): Promise<boolean> {
    try {
      const response = await contactsService.markDone(contact.id, remindAt?.toISOString())
      patchContact(contact.id, doneFields(response.data.data))
      contactsStore.fetchContacts()
      toast.success(remindAt ? t('chat.doneWithReminder') : t('chat.markedDone'), {
        action: { label: t('chat.undo'), onClick: () => reopen(contact, true) },
      })
      return true
    } catch (error) {
      toast.error(getErrorMessage(error, t('chat.doneFailed')))
      return false
    }
  }

  async function reopen(contact: Contact, quiet = false): Promise<boolean> {
    try {
      const response = await contactsService.reopen(contact.id)
      patchContact(contact.id, doneFields(response.data.data))
      contactsStore.fetchContacts()
      if (!quiet) toast.success(t('chat.reopened'))
      return true
    } catch (error) {
      toast.error(getErrorMessage(error, t('chat.doneFailed')))
      return false
    }
  }

  function openRemind(contact: Contact | null) {
    remindTarget.value = contact
  }

  const canRename = authStore.hasPermission('contacts', 'write')

  return {
    markContactUnread, markContactReadFromList, assigneeFields,
    togglePin, renameTarget, openRename, closeRename, renameContact, resetContactName, canRename,
    markDone, reopen, remindTarget, openRemind,
  }
}
