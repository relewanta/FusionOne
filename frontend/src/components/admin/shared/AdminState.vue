<template>
  <ContentSkeleton v-if="loading" :label="title || 'Загружаем данные…'" :rows="3" />
  <div v-else
    :role="error ? 'alert' : 'status'"
    class="ad-state"
    :class="{ 'ad-state-error': error }"
  >
    <AdminIcon
      :name="error ? 'alert' : loading ? 'spinner' : icon"
      :size="28"
      :class="{ 'ad-spin': loading }"
    />
    <div>
      <h2>{{ title }}</h2>
      <p v-if="description">{{ description }}</p>
    </div>
    <button
      v-if="retry"
      type="button"
      class="ad-button ad-secondary"
      @click="$emit('retry')"
    >
      {{ retryLabel }}</button
    ><slot />
  </div>
</template>
<script setup>
import ContentSkeleton from "@/components/feedback/ContentSkeleton.vue";
import AdminIcon from "./AdminIcon.vue";
defineProps({
  title: String,
  description: String,
  error: Boolean,
  loading: Boolean,
  retry: Boolean,
  retryLabel: { type: String, default: "Повторить загрузку" },
  icon: { type: String, default: "search" },
});
defineEmits(["retry"]);
</script>
