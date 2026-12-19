<template>
  <BaseModal
    :model-value="modelValue"
    :busy="busy"
    :title="title"
    panel-class="admin-panel admin-confirm-panel"
    :reduce-effects="true"
    @update:model-value="$emit('update:modelValue', $event)"
    ><p class="ad-body">{{ description }}</p>
    <p v-if="error" class="ad-inline-error" role="alert">{{ error }}</p>
    <div class="ad-actions ad-end">
      <button
        type="button"
        class="ad-button ad-secondary"
        :disabled="busy"
        @click="$emit('update:modelValue', false)"
      >
        Отмена</button
      ><button
        type="button"
        class="ad-button"
        :class="danger ? 'ad-danger' : 'ad-primary'"
        :disabled="busy"
        @click="$emit('confirm')"
      >
        {{ busy ? "Выполняем…" : confirmLabel }}
      </button>
    </div></BaseModal
  >
</template>
<script setup>
import BaseModal from "@/components/ui/BaseModal.vue";
defineProps({
  modelValue: Boolean,
  title: String,
  description: String,
  error: String,
  busy: Boolean,
  danger: { type: Boolean, default: true },
  confirmLabel: { type: String, default: "Удалить" },
});
defineEmits(["update:modelValue", "confirm"]);
</script>
