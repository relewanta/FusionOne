<template>
  <form class="promo-code" @submit.prevent="apply">
    <label :for="id" class="promo-label"
      ><AppIcon name="tag" :size="15" />Промокод</label
    >
    <div class="promo-control" :class="{ 'has-error': error }">
      <input
        :id="id"
        v-model="model"
        placeholder="Введите код"
        autocomplete="off"
        autocapitalize="characters"
        spellcheck="false"
        :disabled="disabled"
        :aria-invalid="Boolean(error)"
        :aria-describedby="error ? id + '-error' : undefined"
      />
      <button type="submit" :disabled="disabled || !model.trim()">
        Применить
      </button>
    </div>
    <p v-if="error" :id="id + '-error'" class="promo-error" role="alert">
      {{ error }}
    </p>
  </form>
</template>
<script setup>
import AppIcon from '@/miniapp/components/AppIcon.vue'
const props = defineProps({
  disabled: Boolean,
  error: { type: String, default: '' },
})
const model = defineModel({ type: String, default: '' })
const emit = defineEmits(['apply'])
const id = 'promo-code-' + Math.random().toString(36).slice(2)
function apply() {
  if (!props.disabled && model.value.trim()) emit('apply')
}
</script>
<style scoped>
.promo-code {
  min-width: 0;
}
.promo-label {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 12px;
  font-weight: 550;
  line-height: 1.5;
  color: var(--m-text);
  margin-bottom: 9px;
}
.promo-label svg {
  color: var(--m-link);
}
.promo-control {
  display: flex;
  align-items: center;
  min-height: 48px;
  border: 1px solid var(--m-line-strong);
  border-radius: 12px;
  background: #a3c8f508;
  transition: border-color 0.18s ease;
}
.promo-control:focus-within {
  border-color: #a7cbf0a6;
}
.promo-control.has-error {
  border-color: #d49aaa80;
}
.promo-control input {
  flex: 1;
  min-width: 0;
  width: 100%;
  height: 46px;
  padding: 12px 13px;
  color: var(--m-text);
  font: inherit;
  font-size: 14px;
  border: 0;
  background: none;
  border-radius: 12px 0 0 12px;
  outline: none;
}
.promo-control input::placeholder {
  color: var(--m-muted);
  opacity: 1;
}
.promo-control button {
  align-self: stretch;
  min-width: 96px;
  padding: 10px 13px;
  margin: 6px 0;
  border-left: 1px solid var(--m-line-strong);
  font: inherit;
  font-size: 12px;
  font-weight: 600;
  color: var(--m-link);
}
.promo-control button:disabled {
  color: var(--m-muted);
  opacity: 0.65;
  cursor: default;
}
.promo-control button:focus-visible {
  outline: 2px solid var(--m-link);
  outline-offset: -4px;
  border-radius: 6px;
}
.promo-error {
  margin-top: 9px;
  font-size: 12px;
  line-height: 1.6;
  color: #e3acb6;
  overflow-wrap: anywhere;
}
@media (max-width: 350px) {
  .promo-control input {
    padding-inline: 11px;
  }
  .promo-control button {
    min-width: 88px;
    padding-inline: 10px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .promo-control {
    transition: none;
  }
}
</style>
