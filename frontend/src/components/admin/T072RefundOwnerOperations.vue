<template>
  <section class="ad-stack" aria-labelledby="t072-refund-title">
    <h1 id="t072-refund-title">Подтверждение TEST-возврата</h1>
    <p>Только локальная сверка уже выполненного возврата 1 ₽. Новых запросов в Platega этот экран не отправляет.</p>
    <AdminOperations owner-refund-only />
  </section>
</template>

<script setup>
import AdminOperations from './AdminOperations.vue'
</script>
