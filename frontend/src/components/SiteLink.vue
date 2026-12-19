<template>
  <a v-if="base" :href="base + to"><slot /></a>
  <router-link v-else :to="to"><slot /></router-link>
</template>

<script setup>
import { computed } from 'vue'
import { useSiteUrls } from '@/composables/useSiteUrls'

// Ссылка между лендингом и кабинетом.
// Если они на разных доменах: обычный <a> на другой домен; иначе обычный router-link.
const props = defineProps({
  to: { type: String, required: true },
  site: { type: String, default: 'user' }, // 'user' (кабинет) или 'landing' (лендинг)
})

const { landingUrl, userUrl } = useSiteUrls()
const base = computed(() => (props.site === 'landing' ? landingUrl.value : userUrl.value))
</script>
