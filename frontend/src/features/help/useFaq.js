import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { webApi } from '@/api'
import { parseFaq } from './content'

// Each surface reads its own published collection. Refresh on entry and
// when returning to a tab; retain the visible answers during background loads.
const source = ref(null),
  error = ref(''),
  loading = ref(false)
let pending = null,
  lastAttempt = 0
function publish(value) {
  source.value = {
    landing_faq_text:
      typeof value.landing_faq_text === 'string' ? value.landing_faq_text : '',
    account_faq_text:
      typeof value.account_faq_text === 'string' ? value.account_faq_text : '',
    account_faq_enabled: value.account_faq_enabled === true,
  }
  error.value = ''
}
function refresh() {
  if (pending) return pending
  lastAttempt = Date.now()
  loading.value = true
  pending = webApi
    .getConfig()
    .then(({ data }) => {
      publish(data)
    })
    .catch(() => {
      error.value = 'Не удалось обновить вопросы.'
    })
    .finally(() => {
      pending = null
      loading.value = false
    })
  return pending
}
export function useFaq(surface, initialText, initialEnabled) {
  const key = surface === 'landing' ? 'landing_faq_text' : 'account_faq_text'
  const enabled = computed(
    () =>
      surface === 'landing' ||
      (source.value?.account_faq_enabled ?? initialEnabled?.value ?? false),
  )
  const text = computed(() => source.value?.[key] ?? initialText?.value ?? '')
  const items = computed(() => parseFaq(text.value).items)
  function visible() {
    if (
      document.visibilityState !== 'hidden' &&
      Date.now() - lastAttempt > 1000
    ) {
      // Tab return is an explicit revalidation, not a cached public-config read.
      webApi.invalidateConfig()
      refresh()
    }
  }
  function saved(event) {
    if (event.detail) publish(event.detail)
  }
  onMounted(() => {
    refresh()
    window.addEventListener('focus', visible)
    document.addEventListener('visibilitychange', visible)
    window.addEventListener('admin:settings-saved', saved)
  })
  onBeforeUnmount(() => {
    window.removeEventListener('focus', visible)
    document.removeEventListener('visibilitychange', visible)
    window.removeEventListener('admin:settings-saved', saved)
  })
  return { items, enabled, error, loading, refresh }
}
