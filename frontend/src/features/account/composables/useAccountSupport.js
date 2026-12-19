import { ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useSupportInboxPolling } from '@/composables/useSupportInbox'
export function useAccountSupport(profile) {
  const router = useRouter(),
    route = useRoute()
  const supportDrawerOpen = ref(false)
  const { state: supportState, stateError: supportStateError } =
    useSupportInboxPolling(() => profile.value?.user?.id)
  const openSupportChat = () => {
    supportDrawerOpen.value = true
  }
  watch(
    () => [route.query.chat, profile.value?.user?.id],
    ([chat, id]) => {
      if (chat === '1' && id) supportDrawerOpen.value = true
    },
    { immediate: true },
  )
  watch(supportDrawerOpen, (open) => {
    if (!open && route.query.chat) {
      const query = { ...route.query }
      delete query.chat
      router.replace({ query })
    }
  })
  return { supportDrawerOpen, supportState, supportStateError, openSupportChat }
}
