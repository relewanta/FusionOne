import { onMounted, onBeforeUnmount, ref } from 'vue'
import { webApi } from '@/api'
import { monthlyPricing } from '../model/monthlyPricing'

export function useMonthlyPricing() {
  const pricing = ref(null)
  const abort = new AbortController()
  onMounted(async () => {
    try {
      const { data } = await webApi.getPricing({ signal: abort.signal })
      if (!abort.signal.aborted) pricing.value = monthlyPricing(data)
    } catch {
      if (!abort.signal.aborted) pricing.value = null
    }
  })
  onBeforeUnmount(() => abort.abort())
  return pricing
}
