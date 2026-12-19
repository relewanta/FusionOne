<template>
  <section class="ad-page">
    <header class="ad-page-heading">
      <div>
        <span v-if="eyebrow" class="ad-eyebrow">{{ eyebrow }}</span>
        <h1>{{ title }}</h1>
        <p v-if="description">{{ description }}</p>
      </div>
      <div v-if="$slots.actions" class="ad-actions">
        <slot name="actions" />
      </div>
    </header>
    <slot />
  </section>
</template>
<script setup>
defineProps({ title: String, description: String, eyebrow: String });
</script>
