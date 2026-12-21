<template>
  <main class="account-ui ac-auth onboarding-preview">
    <ContentSkeleton
      v-if="showLoading"
      label="Открываем ваш кабинет…"
      :rows="3"
    /><ConsentScreen
      v-else-if="showConsent"
      :config="screenConfig"
      :busy="busy"
      :error="screenError"
      :preview="preview"
      @accept="accept"
      @decline="decline"
      @support="openSupport"
    />
    <section v-else-if="showComplete" class="ac-card ac-empty" role="status">
      <h2>Согласие принято</h2>
      <p>В кабинете откроется следующий раздел онбординга.</p>
    </section>
    <section v-else-if="showError" class="ac-card ac-empty" role="alert">
      <p>{{ screenError }}</p>
      <button class="ac-button ac-primary" @click="load">Повторить</button>
    </section>
    <UserSupportChat
      v-if="!preview"
      v-model="supportOpen"
      :user-id="String(profile?.user?.id || '')"
    />
  </main>
</template>
<script setup>
import { authDestination } from '@/features/billing/model/orderReturn'
import { ref, computed, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { userApi, webApi } from '@/api'
import { useSiteUrls } from '@/composables/useSiteUrls'
import ConsentScreen from '@/components/account/ConsentScreen.vue'
import UserSupportChat from '@/components/support/UserSupportChat.vue'
import ContentSkeleton from '@/components/feedback/ContentSkeleton.vue'
import '@/assets/account.css'
const props = defineProps({
  preview: Boolean,
  previewStage: { type: String, default: 'consent' },
})
const emit = defineEmits([
  'preview-complete',
  'preview-retry',
  'preview-decline',
  'preview-support',
])
const router = useRouter(),
  route = useRoute()
let landingUrl = ref('')
if (!props.preview) ({ landingUrl } = useSiteUrls())
const demoConfig = {
  documents_ready: true,
  legal_version: 'demo-preview',
  terms_url: '/documents/terms',
  rules_url: '/documents/rules',
  privacy_url: '/documents/privacy',
  r1_checkout: true,
  trial_enabled: true,
  trial_ready: true,
  trial_days: 7,
  trial_devices: 3,
  trial_bypass_gb: 0,
}
const loading = ref(true),
  busy = ref(false),
  profile = ref(null),
  config = ref(null),
  error = ref(''),
  supportOpen = ref(false)
const showLoading = computed(() =>
  props.preview ? props.previewStage === 'loading' : loading.value,
)
const showConsent = computed(() =>
  props.preview
    ? props.previewStage === 'consent'
    : Boolean(
        profile.value &&
        config.value &&
        !profile.value.user.agreements_accepted,
      ),
)
const showComplete = computed(
  () => props.preview && props.previewStage === 'complete',
)
const showError = computed(() =>
  props.preview ? props.previewStage === 'error' : Boolean(error.value),
)
const screenConfig = computed(() => (props.preview ? demoConfig : config.value))
const screenError = computed(() =>
  props.preview
    ? 'Демо-состояние ошибки. Повторный запрос не отправляется.'
    : error.value,
)
async function enter() {
  // Canonical R1 completes consent through the versioned acceptance endpoint.
  if (config.value?.r1_checkout !== true) await userApi.completeOnboarding()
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
  if (props.preview) {
    emit('preview-retry')
    return
  }
  loading.value = true
  error.value = ''
  try {
    const [me, cfg] = await Promise.all([userApi.getMe(), webApi.getConfig()])
    profile.value = me.data
    config.value = cfg.data
    if (profile.value.user.agreements_accepted) await enter()
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}
async function accept() {
  if (props.preview) {
    emit('preview-complete')
    return
  }
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await userApi.acceptAgreements(config.value.legal_version, 'web')
    profile.value = (await userApi.getMe()).data
    await enter()
  } catch (e) {
    error.value = e.message
    if (e.status === 409) await load()
  } finally {
    busy.value = false
  }
}
async function decline() {
  if (props.preview) {
    emit('preview-decline')
    return
  }
  busy.value = true
  try {
    const { useUserAuth } = await import('@/composables/useUserAuth')
    await useUserAuth().logout()
    window.location.assign(landingUrl.value || '/')
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = false
  }
}
function openSupport() {
  if (props.preview) {
    emit('preview-support')
    return
  }
  supportOpen.value = true
}
onMounted(() => {
  if (!props.preview) load()
})
</script>
