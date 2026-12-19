<template>
  <AdminPage
    title="Платежи"
    description="Сообщения платёжного сервиса и заказы, которым нужно действие."
  >
    <label class="payments-search">
      <span>Поиск по обращениям и операциям</span>
      <input
        v-model.trim="searchQuery"
        type="search"
        placeholder="Статус, тип, дата, сумма или номер"
        autocomplete="off"
      />
      <small>Ищет в загруженных записях обоих разделов.</small>
    </label>
    <R1PaymentCaseNotice :query="searchQuery" />
    <AdminOperations
      embedded
      section-only="payments"
      :payment-search-query="searchQuery"
    />
  </AdminPage>
</template>

<script setup>
import { ref } from 'vue'
import AdminPage from './shared/AdminPage.vue'
import AdminOperations from './AdminOperations.vue'
import R1PaymentCaseNotice from './R1PaymentCaseNotice.vue'

const searchQuery = ref('')
</script>

<style scoped>
.payments-search {
  display: grid;
  gap: 7px;
  margin-bottom: 18px;
  color: var(--admin-kit-text);
  font-size: 14px;
  font-weight: 600;
}
.payments-search input {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
  min-height: 48px;
  padding: 0 14px;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-md);
  outline: none;
  background: var(--admin-kit-raised);
  color: var(--admin-kit-text);
  font: inherit;
  font-weight: 400;
}
.payments-search input:focus-visible {
  border-color: var(--admin-kit-accent);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--admin-kit-accent) 22%, transparent);
}
.payments-search input::placeholder { color: var(--admin-kit-muted); }
.payments-search small {
  color: var(--admin-kit-muted);
  font-size: 12px;
  font-weight: 400;
}
</style>
