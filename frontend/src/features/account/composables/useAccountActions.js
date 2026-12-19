import { ref } from 'vue'
import { userApi } from '@/api'
import { useCheckout } from '@/composables/useCheckout'
import { periodLabel, deviceWord } from '@/shared/lib/format'
import {
  subscriptionQuote,
  renewalDevices,
  promoDiscountForTariff,
} from '@/features/billing/model/pricing'

/** Commands coordinate requests; confirmation dialogs only render their state. */
export function useAccountActions({
  profile,
  currentTariff,
  selectedTariffId,
  selectedTariff,
  loading,
  loadError,
  loadData,
  showToast,
  logout,
  router,
  landingUrl,
}) {
  const actionLoading = ref(false)
  const deviceDecreaseOpen = ref(false)
  const promo = ref('')
  const confirmModal = ref({
    open: false,
    title: '',
    text: '',
    confirmText: '',
    isDanger: false,
    action: null,
  })
  const checkout = useCheckout()

  async function run(task, closeConfirmation = false) {
    if (actionLoading.value) return
    actionLoading.value = true
    try {
      await task()
    } catch (error) {
      showToast(error.message, true)
    } finally {
      actionLoading.value = false
      if (closeConfirmation) confirmModal.value.open = false
    }
  }
  const executeConfirm = () => {
    if (!actionLoading.value) return confirmModal.value.action?.()
  }
  const confirm = (details, action) => {
    confirmModal.value = {
      ...details,
      open: true,
      action: () => run(action, true),
    }
  }
  const linkTelegram = () =>
    run(async () => {
      const { data } = await userApi.getTelegramLink()
      if (data.link) window.location.href = data.link
    })
  const sendEmailLinkCode = (email) => userApi.sendEmailLinkCode(email)
  const verifyEmailLink = (email, code) => userApi.verifyEmailLink(email, code)
  const applyPromo = () => {
    if (!promo.value.trim()) return
    return run(async () => {
      await userApi.applyPromo(promo.value)
      showToast('Промокод успешно применен!')
      promo.value = ''
      await loadData()
    })
  }
  const pay = () => {
    if (!selectedTariffId.value || loadError.value || loading.value) return
    const tariff = selectedTariff.value
    if (!tariff) return
    const tariffId = tariff.id,
      days = tariff.duration_days
    const quote = subscriptionQuote(
      tariff,
      renewalDevices(profile.value.user),
      promoDiscountForTariff(profile.value.user, tariff),
    )
    const label = periodLabel(days)
    return run(() =>
      checkout.start(
        () => userApi.pay(tariffId, quote.devices),
        label + ' · ' + quote.devices + ' ' + deviceWord(quote.devices),
        {
          kind: 'subscription',
          renewal: Boolean(profile.value?.has_bought),
          amount: quote.amount,
          paymentLabel: label,
          name: tariff.name,
          purchaseKey: JSON.stringify([
            'subscription',
            tariffId,
            days,
            quote.devices,
            quote.amount,
          ]),
        },
      ),
    )
  }
  function confirmBuyDeviceSlot() {
    const tariff = currentTariff.value
    if (!tariff) return
    confirm(
      {
        title: 'Дополнительное место',
        confirmText: 'Перейти к оплате',
        isDanger: false,
        text: `Дополнительное устройство стоит ${tariff.extra_device_price} ₽ / ${tariff.duration_days} дней.\nСтоимость до окончания текущей подписки будет рассчитана пропорционально.\n\nПродолжить и перейти к оплате?`,
      },
      () =>
        checkout.start(() => userApi.buyDevice(), 'Дополнительное устройство', {
          kind: 'device',
        }),
    )
  }
  function confirmDecreaseDeviceLimit() {
    deviceDecreaseOpen.value = true
  }
  function confirmDeleteDevice(hwid) {
    confirm(
      {
        title: 'Отвязать устройство',
        confirmText: 'Отвязать устройство',
        isDanger: true,
        text: 'Устройство будет удалено из списка, но лимит доступных слотов не уменьшится.\n\nУстройство появится здесь снова, если с него зайти в VPN.',
      },
      async () => {
        await userApi.deleteDevice(hwid)
        showToast('Устройство отвязано')
        await loadData()
      },
    )
  }
  const logoutAndGoHome = () =>
    run(async () => {
      await logout()
      if (landingUrl.value) window.location.href = landingUrl.value
      else router.push('/')
    })
  return {
    actionLoading,
    promo,
    confirmModal,
    deviceDecreaseOpen,
    executeConfirm,
    linkTelegram,
    sendEmailLinkCode,
    verifyEmailLink,
    applyPromo,
    pay,
    confirmBuyDeviceSlot,
    confirmDecreaseDeviceLimit,
    confirmDeleteDevice,
    logoutAndGoHome,
  }
}
