<template>
  <div
    v-if="visible"
    class="route-progress"
    role="status"
    aria-label="Открываем страницу…"
  >
    <span></span>
  </div>
</template>
<script setup>
import { ref, onBeforeUnmount } from 'vue'
import { useRouter } from 'vue-router'
const router = useRouter(),
  visible = ref(false)
let timer
const stop = () => {
  clearTimeout(timer)
  visible.value = false
}
const before = router.beforeEach((to, from) => {
  if (to.path !== from.path) {
    stop()
    timer = setTimeout(() => {
      visible.value = true
    }, 150)
  }
})
const after = router.afterEach(stop),
  error = router.onError(stop)
onBeforeUnmount(() => {
  stop()
  before()
  after()
  error()
})
</script>
<style scoped>
.route-progress {
  position: fixed;
  inset: 0 0 auto;
  height: 2px;
  z-index: 999;
  overflow: hidden;
  pointer-events: none;
  background: #a9d6fb12;
}
.route-progress span {
  display: block;
  width: 32%;
  height: 100%;
  background: #bedfff;
  animation: route-slide 1.1s ease-in-out infinite;
}
@keyframes route-slide {
  from {
    transform: translateX(-100%);
  }
  to {
    transform: translateX(420%);
  }
}
@media (prefers-reduced-motion: reduce) {
  .route-progress span {
    animation: none;
    width: 100%;
  }
}
</style>
