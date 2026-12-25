import { userApi } from '../../../api/endpoints/account.js'
import { ownedOrder } from '../model/r1Checkout.js'

export function useSubscriptionOrderReads() {
  return {
    async current(owner) {
      const { data } = await userApi.getCurrentSubscriptionOrder()
      return data ? ownedOrder(data, owner) : null
    },
    async read(id, owner) {
      const { data } = await userApi.getOrder(id)
      return ownedOrder(data, owner)
    },
    async check(id, owner) {
      const { data } = await userApi.checkOrderPayment(id)
      return ownedOrder(data, owner)
    },
  }
}
