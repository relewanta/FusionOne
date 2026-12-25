import { userApi } from '../../../api/endpoints/account.js'
import { createR1Checkout } from '../model/r1Checkout.js'

export function useR1Checkout(channel, state, api = userApi) {
  return createR1Checkout(
    {
      options: async () => (await api.getOrderOptions()).data,
      history: async () => (await api.getOrders()).data,
      read: async (id) => (await api.getOrder(id)).data,
      check: async (id) => (await api.checkOrderPayment(id)).data,
      quote: async (selection, grant, intent) =>
        (await api.quoteOrder(selection, channel(), grant, intent)).data,
      preview: async (selection, grant) =>
        (await api.previewOrder(selection, grant)).data,
      open: async (id, hash) => (await api.openOrder(id, hash)).data,
      promo: async (code) => (await api.applyPromo(code)).data,
    },
    state,
  )
}
