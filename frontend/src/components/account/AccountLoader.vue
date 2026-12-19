<template>
  <div class="fusion-loader" role="status" aria-live="polite">
    <span class="fusion-loader-mark" aria-hidden="true">
      <span v-for="tile in 4" :key="tile" class="fold-tile" :class="`fold-tile-${tile}`"></span>
    </span>
    <span class="fusion-loader-label">{{ label }}</span>
  </div>
</template>

<script setup>
defineProps({ label: { type: String, default: 'Загружаем…' } })
</script>

<style scoped>
.fusion-loader {
  display: flex;
  min-height: 190px;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 17px;
  color: var(--m-text, #17191d);
}

.fusion-loader-mark {
  display: grid;
  width: 42px;
  height: 42px;
  grid-template-columns: repeat(2, 1fr);
  gap: 3px;
  transform: rotate(45deg);
  transform-style: preserve-3d;
  perspective: 150px;
}

.fold-tile {
  display: block;
  border: 1.5px solid var(--m-text, #17191d);
  border-radius: 2px;
  background: var(--m-surface, #fff);
  box-shadow: 0 1.5px 0 var(--m-text, #17191d);
  transform-style: preserve-3d;
  animation: fusion-fold 1.55s cubic-bezier(.4, 0, .2, 1) infinite;
}

.fold-tile-1 {
  transform-origin: bottom right;
}

.fold-tile-2 {
  transform-origin: bottom left;
  animation-delay: 0.14s;
}

.fold-tile-3 {
  transform-origin: top right;
  animation-delay: 0.28s;
}

.fold-tile-4 {
  transform-origin: top left;
  animation-delay: 0.42s;
}

.fusion-loader-label {
  max-width: min(100%, 320px);
  color: var(--m-muted, #626871);
  font-size: 14px;
  font-weight: 700;
  text-align: center;
}

@keyframes fusion-fold {
  0%, 100% {
    background: var(--m-surface, #fff);
    transform: rotateX(0deg) rotateY(0deg);
  }
  14% {
    background: #c6f222;
    transform: rotateX(76deg) rotateY(0deg);
  }
  29% {
    background: #c6f222;
    transform: rotateX(0deg) rotateY(0deg);
  }
  43% {
    background: var(--m-surface, #fff);
    transform: rotateX(0deg) rotateY(0deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .fold-tile {
    animation: none;
    background: var(--m-surface, #fff);
  }

  .fold-tile-1 {
    background: #c6f222;
  }
}
</style>
