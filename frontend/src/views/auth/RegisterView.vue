<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { authService, type InvitationCheck } from '@/services/api'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { toast } from 'vue-sonner'
import { MessageSquare, Loader2 } from 'lucide-vue-next'
import { brand } from '@/lib/brand'

const { t } = useI18n()
const router = useRouter()
const route = useRoute()
const authStore = useAuthStore()

const fullName = ref('')
const email = ref('')
const password = ref('')
const confirmPassword = ref('')
const isLoading = ref(false)

const inviteToken = computed(() => (route.query.invite as string) || '')
// null while the link is being checked.
const invitation = ref<InvitationCheck | null>(null)
const isChecking = ref(false)
const lockedEmail = computed(() => invitation.value?.email || '')

const invitationProblem = computed(() => {
  if (!inviteToken.value) return t('auth.invitationRequired')
  const status = invitation.value?.status
  if (!status || status === 'pending') return ''
  return t(`auth.invitation_${status}`)
})

onMounted(async () => {
  if (!inviteToken.value) return
  isChecking.value = true
  try {
    const response = await authService.checkInvitation(inviteToken.value)
    const data = (response.data as any).data || response.data
    invitation.value = data
    if (data.email) email.value = data.email
  } catch {
    invitation.value = { status: 'invalid' }
  } finally {
    isChecking.value = false
  }
})

const handleRegister = async () => {
  if (!inviteToken.value) {
    toast.error(t('auth.invitationRequired'))
    return
  }

  if (!fullName.value || !email.value || !password.value) {
    toast.error(t('auth.fillAllFields'))
    return
  }

  if (password.value !== confirmPassword.value) {
    toast.error(t('auth.passwordsMismatch'))
    return
  }

  if (password.value.length < 8) {
    toast.error(t('auth.passwordTooShort'))
    return
  }

  isLoading.value = true

  try {
    await authStore.register({
      full_name: fullName.value,
      email: email.value,
      password: password.value,
      invite: inviteToken.value
    })
    toast.success(t('auth.registrationSuccess'))
    router.push('/')
  } catch (error: any) {
    const message = error.response?.data?.message || t('auth.registrationFailed')
    toast.error(message)
  } finally {
    isLoading.value = false
  }
}
</script>

<template>
  <div class="min-h-screen flex items-center justify-center bg-gradient-to-br from-gray-900 to-gray-800 light:from-violet-50 light:to-violet-100 p-4">
    <Card class="w-full max-w-md">
      <CardHeader class="space-y-1 text-center">
        <div class="flex justify-center mb-4">
          <img v-if="brand.logo" :src="brand.logo" alt="" class="h-12 w-12 rounded-xl object-contain" />
          <div v-else class="h-12 w-12 rounded-xl bg-primary flex items-center justify-center">
            <MessageSquare class="h-7 w-7 text-primary-foreground" />
          </div>
        </div>
        <CardTitle class="text-2xl font-bold">{{ $t('auth.createAccount') }}</CardTitle>
        <CardDescription>
          {{ $t('auth.createAccountDesc') }}
        </CardDescription>
      </CardHeader>

      <!-- Checking the invitation link -->
      <CardContent v-if="isChecking || (inviteToken && !invitation)">
        <div class="flex justify-center py-6" data-test="invite-checking">
          <Loader2 class="h-6 w-6 animate-spin text-muted-foreground" />
        </div>
      </CardContent>

      <!-- No link, or a link that no longer works -->
      <template v-else-if="invitationProblem">
        <CardContent>
          <div class="text-center py-4" data-test="invite-problem">
            <p class="text-sm text-muted-foreground">
              {{ invitationProblem }}
            </p>
          </div>
        </CardContent>
        <CardFooter class="flex flex-col space-y-4">
          <RouterLink to="/login" class="w-full">
            <Button variant="outline" class="w-full">
              {{ $t('auth.signIn') }}
            </Button>
          </RouterLink>
        </CardFooter>
      </template>

      <!-- Valid invitation — show registration form -->
      <form v-else @submit.prevent="handleRegister">
        <CardContent class="space-y-4">
          <p v-if="invitation?.organization_name" class="text-sm text-center text-muted-foreground" data-test="invite-org">
            {{ $t('auth.joiningOrganization', { name: invitation.organization_name }) }}
          </p>
          <div class="space-y-2">
            <Label for="fullName">{{ $t('auth.fullName') }}</Label>
            <Input
              id="fullName"
              v-model="fullName"
              type="text"
              :placeholder="$t('auth.fullNamePlaceholder')"
              :disabled="isLoading"
              autocomplete="name"
            />
          </div>
          <div class="space-y-2">
            <Label for="email">{{ $t('common.email') }}</Label>
            <Input
              id="email"
              v-model="email"
              type="email"
              :placeholder="$t('auth.emailPlaceholder')"
              :disabled="isLoading"
              :readonly="!!lockedEmail"
              autocomplete="email"
            />
          </div>
          <div class="space-y-2">
            <Label for="password">{{ $t('auth.password') }}</Label>
            <Input
              id="password"
              v-model="password"
              type="password"
              :placeholder="$t('auth.passwordMinLength')"
              :disabled="isLoading"
              autocomplete="new-password"
            />
          </div>
          <div class="space-y-2">
            <Label for="confirmPassword">{{ $t('auth.confirmPassword') }}</Label>
            <Input
              id="confirmPassword"
              v-model="confirmPassword"
              type="password"
              :placeholder="$t('auth.confirmPasswordPlaceholder')"
              :disabled="isLoading"
              autocomplete="new-password"
            />
          </div>
        </CardContent>
        <CardFooter class="flex flex-col space-y-4">
          <Button type="submit" class="w-full" :disabled="isLoading">
            <Loader2 v-if="isLoading" class="mr-2 h-4 w-4 animate-spin" />
            {{ $t('auth.createAccountBtn') }}
          </Button>
          <p class="text-sm text-center text-muted-foreground">
            {{ $t('auth.alreadyHaveAccount') }}
            <RouterLink to="/login" class="text-primary hover:underline">
              {{ $t('auth.signIn') }}
            </RouterLink>
          </p>
        </CardFooter>
      </form>
    </Card>
  </div>
</template>
