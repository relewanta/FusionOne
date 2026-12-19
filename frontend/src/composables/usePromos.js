import { ref } from 'vue'
import { adminMarketingApi } from '@/api'
import { useToast } from '@/composables/useToast'

export function usePromos() {
  const { showToast } = useToast()

  const mailingFormRef = ref(null)
  const mailLoading = ref(false)

  const promo = ref({
    code: '',
    type: 'days',
    val: 15,
    uses: 100,
    exp_days: 30,
    only_new: false,
  })

  const promos = ref([])
  const promosLoading = ref(false)
  const promoStatusFilter = ref('active')

  const deletePromoModal = ref({
    open: false,
    code: '',
    loading: false,
  })

  const fetchPromos = async () => {
    promosLoading.value = true
    try {
      const res = await adminMarketingApi.getPromos(promoStatusFilter.value)
      promos.value = res.data
    } catch (err) {
      showToast('Ошибка загрузки промокодов', true)
    } finally {
      promosLoading.value = false
    }
  }

  const submitMailing = async ({ text, buttons }) => {
    if (!text.trim()) {
      showToast('Введите текст рассылки', true)
      return
    }

    mailLoading.value = true
    try {
      await adminMarketingApi.sendMailing({ text, buttons })
      showToast('Рассылка успешно добавлена в очередь')
      if (mailingFormRef.value) {
        mailingFormRef.value.reset()
      }
    } catch (err) {
      showToast(err.message, true)
    } finally {
      mailLoading.value = false
    }
  }

  const submitPromo = async () => {
    if (!promo.value.code.trim()) {
      showToast('Укажите код промокода', true)
      return
    }

    try {
      await adminMarketingApi.createPromo({
        code: promo.value.code.trim().toUpperCase(),
        type: promo.value.type,
        val: Number(promo.value.val) || 0,
        uses: Number(promo.value.uses) || 0,
        exp_days: Number(promo.value.exp_days) || 0,
        only_new: promo.value.only_new,
      })
      
      showToast('Промокод успешно создан')
      promo.value.code = ''
      promo.value.val = 15
      promo.value.uses = 100
      promo.value.exp_days = 30
      promo.value.only_new = false
      
      await fetchPromos()
    } catch (err) {
      showToast(err.message, true)
    }
  }

  const deletePromoPrompt = (code) => {
    deletePromoModal.value = {
      open: true,
      code: code,
      revision: promos.value.find((promo) => promo.code === code)?.revision,
      loading: false,
    }
  }

  const confirmDeletePromo = async () => {
    deletePromoModal.value.loading = true
    try {
      await adminMarketingApi.deletePromo(
        deletePromoModal.value.code, deletePromoModal.value.revision,
      )
      showToast('Промокод удален')
      deletePromoModal.value.open = false
      await fetchPromos()
    } catch (err) {
      showToast(err.message, true)
    } finally {
      deletePromoModal.value.loading = false
    }
  }

  return {
    mailingFormRef,
    mailLoading,
    promo,
    promos,
    promosLoading,
    promoStatusFilter,
    deletePromoModal,
    submitMailing,
    submitPromo,
    fetchPromos,
    deletePromoPrompt,
    confirmDeletePromo,
  }
}
