<template>
  <div
    class="content-skeleton"
    role="status"
    :aria-label="label"
    aria-busy="true"
  >
    <span class="sr-only">{{ label }}</span>
    <div aria-hidden="true" class="skeleton-heading"></div>
    <div aria-hidden="true" class="skeleton-line"></div>
    <div v-for="n in rows" :key="n" aria-hidden="true" class="skeleton-panel">
      <span></span><span></span>
    </div>
  </div>
</template>
<script setup>
defineProps({
  label: { type: String, default: 'Загружаем данные…' },
  rows: { type: Number, default: 3 },
})
</script>
<style scoped>
.content-skeleton {
  width: 100%;
  display: grid;
  gap: 18px;
  padding: 6px 0;
  min-width: 0;
}
.skeleton-heading,
.skeleton-line,
.skeleton-panel {
  position: relative;
  overflow: hidden;
  background: #8999ab0d;
  border-radius: 12px;
}
.skeleton-heading {
  width: 60%;
  height: 28px;
}
.skeleton-line {
  width: 85%;
  height: 15px;
  margin-bottom: 10px;
}
.skeleton-panel {
  height: 100px;
  border: 1px solid #8999ab12;
  padding: 22px;
  display: grid;
  align-content: center;
  gap: 12px;
}
.skeleton-panel span {
  height: 12px;
  border-radius: 6px;
  background: #8999ab10;
  width: 72%;
}
.skeleton-panel span + span {
  width: 48%;
}
.skeleton-panel::after {
  content: '';
  position: absolute;
  inset: 0;
  background: linear-gradient(90deg, transparent, #a8bbcf0b, transparent);
  transform: translateX(-100%);
  animation: skeleton-sweep 1.8s ease-in-out infinite;
}
@keyframes skeleton-sweep {
  to {
    transform: translateX(100%);
  }
}
@media (prefers-reduced-motion: reduce) {
  .skeleton-panel::after {
    animation: none;
  }
}
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
}
</style>
