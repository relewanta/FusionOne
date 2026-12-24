<template>
  <main class="account-ui ac-auth">
    <ConsentScreen
      v-if="!loading && profile && config && !profile.user.agreements_accepted"
      :config="config"
      :busy="busy"
      :error="error"
      @accept="accept"
      @decline="decline"
      @support="supportOpen = true"
    />
    <section
      v-else-if="!loading && error"
      class="ac-card ac-empty"
      role="alert"
    >
      <p>{{ error }}</p>
      <button class="ac-button ac-primary" @click="load">Повторить</button>
    </section>
    <UserSupportChat
      v-model="supportOpen"
      :user-id="String(profile?.user?.id || '')"
    />
  </main>
</template>
<script setup>
import { authDestination } from '@/features/billing/model/orderReturn'
import { completeLegacyOnboarding } from '@/app/accountEntry'
import { ref, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { userApi, webApi } from '@/api'
import { useUserAuth } from '@/composables/useUserAuth'
import { useSiteUrls } from '@/composables/useSiteUrls'
import ConsentScreen from '@/components/account/ConsentScreen.vue'
import UserSupportChat from '@/components/support/UserSupportChat.vue'
import { finishAccountEntry } from '@/app/accountEntry'
import '@/assets/account.css'
const router = useRouter(),
  route = useRoute(),
  { logout } = useUserAuth(),
  { landingUrl } = useSiteUrls()
const loading = ref(true),
  busy = ref(false),
  profile = ref(null),
  config = ref(null),
  error = ref(''),
  supportOpen = ref(false)
async function enter() {
  // Canonical R1 completes consent through the versioned acceptance endpoint.
  if (config.value?.r1_checkout !== true)
    profile.value = await completeLegacyOnboarding(
      userApi.completeOnboarding,
      userApi.getMe,
    )
  await router.replace({
    path: authDestination(route.query.order),
    query: {
      ...route.query,
      section: profile.value.has_active_vpn
        ? 'connect'
        : profile.value.trial_pending
          ? 'overview'
          : 'billing',
    },
  })
}
async function load() {
  loading.value = true
  error.value = ''
  let redirected = false
  try {
    const [me, cfg] = await Promise.all([userApi.getMe(), webApi.getConfig()])
    profile.value = me.data
    config.value = cfg.data
    if (profile.value.user.agreements_accepted) {
      await enter()
      redirected = true
    }
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
    if (!redirected) finishAccountEntry()
  }
}
async function accept() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await userApi.acceptAgreements(config.value.legal_version, 'web')
    loading.value = true
    profile.value = (await userApi.getMe()).data
    await enter()
  } catch (e) {
    loading.value = false
    error.value = e.message
    if (e.status === 409) await load()
  } finally {
    busy.value = false
  }
}
async function decline() {
  busy.value = true
  try {
    await logout()
    window.location.assign(landingUrl.value || '/')
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = false
  }
}
onMounted(load)
</script>
