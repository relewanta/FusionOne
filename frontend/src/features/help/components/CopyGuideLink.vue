<template>
  <div class="copy-guide">
    <button type="button" :disabled="disabled" @click="copy">
      {{ copied ? 'Ссылка скопирована' : 'Скопировать ссылку' }}
    </button>
    <p v-if="fallback" class="copy-guide-note">Скопируйте адрес:</p>
    <input
      v-if="fallback"
      ref="input"
      :value="url"
      readonly
      aria-label="Ссылка на инструкцию"
      @focus="$event.target.select()"
    /><span class="copy-guide-status" role="status">{{
      copied ? 'Ссылка скопирована' : ''
    }}</span>
  </div>
</template>
<script setup>
import { ref, nextTick, onBeforeUnmount } from 'vue'
const props = defineProps({
  url: { type: String, required: true },
  disabled: Boolean,
})
const copied = ref(false),
  fallback = ref(false),
  input = ref(null)
let timer
async function copy() {
  try {
    if (!navigator.clipboard?.writeText) throw Error('clipboard')
    await navigator.clipboard.writeText(props.url)
    copied.value = true
    fallback.value = false
    clearTimeout(timer)
    timer = setTimeout(() => (copied.value = false), 2200)
  } catch {
    fallback.value = true
    await nextTick()
    input.value?.focus()
    input.value?.select()
  }
}
onBeforeUnmount(() => clearTimeout(timer))
</script>
<style scoped>
.copy-guide {
  min-width: 0;
}
.copy-guide button {
  min-height: 44px;
  padding: 11px 17px;
  border: 1px solid #b9d8f42d;
  background: #b9d8f409;
  color: #dceeff;
  border-radius: 99px;
  font-size: 13px;
  cursor: pointer;
  transition: background 0.18s;
}
.copy-guide button:hover {
  background: #b9d8f414;
}
.copy-guide button:disabled {
  opacity: 0.4;
  cursor: default;
}
.copy-guide button:focus-visible,
.copy-guide input:focus-visible {
  outline: 2px solid #bbdeff;
  outline-offset: 3px;
}
.copy-guide input {
  width: 100%;
  min-width: 0;
  margin-top: 8px;
  padding: 10px;
  background: #0f141a;
  color: #dceeff;
  border: 1px solid #b9d8f438;
  border-radius: 9px;
  font-size: 12px;
}
.copy-guide-note {
  font-size: 12px;
  color: #aeb9c8;
  margin-top: 10px;
}
.copy-guide-status {
  position: absolute;
  width: 1px;
  height: 1px;
  clip-path: inset(50%);
  overflow: hidden;
}
@media (prefers-reduced-motion: reduce) {
  .copy-guide button {
    transition: none;
  }
}
</style>
