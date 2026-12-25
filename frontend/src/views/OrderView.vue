<template>
  <main class="account-ui order-return">
    <h1>Ваш заказ</h1>
    <p v-if="loading">Проверяем состояние заказа…</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <SubscriptionPaymentStatus
      v-if="order?.kind === 'ordinary_period'"
      v-model:order="order"
      :channel="order.purchase_channel === 'miniapp' ? 'miniapp' : 'web'"
    />
    <article v-else-if="order" aria-live="polite">
      <p>{{ orderMessage(order) }}</p>
      <p>Сумма: {{ minorMoney(order.amount_minor) }}</p>
      <p v-if="order.allocation?.start">
        {{ utc(order.allocation.start) }} — {{ utc(order.allocation.end) }}
      </p>
      <button v-if="resumeURL(order)" @click="resume">
        Открыть существующий счёт
      </button>
      <p v-if="['miniapp', 'telegram'].includes(order.purchase_channel)">
        Покупка сохранена в вашем аккаунте. Можно продолжить в Mini App этого же
        сервиса, в разделе «Покупки».
      </p>
      <a
        v-if="['miniapp', 'telegram'].includes(order.purchase_channel)"
        :href="miniOrderURL(order.id)"
        >Продолжить в Mini App</a
      >
    </article>
    <button :disabled="loading" @click="load">Обновить состояние</button>
    <router-link :to="{ path: '/dashboard', query: { section: 'billing' } }"
      >В личный кабинет</router-link
    >
  </main>
</template>
<script setup>
import { ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { userApi } from '@/api'
import SubscriptionPaymentStatus from '@/features/billing/components/SubscriptionPaymentStatus.vue'
import {
  ownedOrder,
  orderMessage,
  minorMoney,
  resumeURL,
} from '@/features/billing/model/r1Checkout'
import { resumeOrder, miniOrderURL } from '@/features/billing/model/orderReturn'
import { finishAccountEntry } from '@/app/accountEntry'
const route = useRoute(),
  order = ref(null),
  loading = ref(false),
  error = ref('')
let generation = 0
const utc = (value) =>
  new Date(value).toISOString().replace('T', ' ').replace('.000Z', ' UTC')
async function load() {
  const version = ++generation,
    id = resumeOrder(route.params.id)
  order.value = null
  error.value = ''
  if (!id) {
    loading.value = false
    error.value = 'Заказ не найден.'
    return
  }
  loading.value = true
  try {
    const { data } = await userApi.getOrder(id)
    // Owner authorization is performed by this authenticated API, never by URL.
    if (version === generation) order.value = ownedOrder(data, data.owner_ref)
  } catch (failure) {
    if (version === generation)
      error.value =
        failure.status === 404
          ? 'Заказ не найден или недоступен этому аккаунту.'
          : 'Не удалось проверить заказ. Если уже оплатили, повторно не оплачивайте.'
  } finally {
    if (version === generation) {
      loading.value = false
      finishAccountEntry()
    }
  }
}
watch(() => route.params.id, load, { immediate: true })
function resume() {
  const url = resumeURL(order.value)
  if (url) window.location.assign(url)
}
</script>
<style scoped>
.order-return {
  display: grid;
  gap: 1rem;
  max-width: 44rem;
  margin: auto;
  padding: 2rem 1rem;
}
article {
  display: grid;
  gap: 1rem;
}
button,
a {
  padding: 0.7rem;
}
</style>
