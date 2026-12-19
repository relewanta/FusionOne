<template>
  <template v-for="(part, index) in parts" :key="index"
    ><a
      v-if="part.type === 'a'"
      :href="part.href"
      :target="part.href.startsWith('#') ? undefined : '_blank'"
      rel="noopener noreferrer"
      >{{ part.text }}</a
    ><strong v-else-if="part.type === 'strong'">{{ part.text }}</strong
    ><code v-else-if="part.type === 'code'">{{ part.text }}</code
    ><template v-else>{{ part.text }}</template></template
  >
</template>
<script setup>
import { computed } from 'vue'
import { guideInline } from '../content'
const props = defineProps({ text: { type: String, default: '' } })
const parts = computed(() => guideInline(props.text))
</script>
