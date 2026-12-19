<template>
  <svg viewBox="0 0 24 24" fill="none" aria-hidden="true">
    <template v-if="name === 'ios'">
      <rect x="7" y="2.5" width="10" height="19" rx="2" />
      <path d="M10.5 18.5h3" />
    </template>
    <template v-else-if="name === 'android'">
      <path
        d="M7.5 9V5.5a4.5 4.5 0 0 1 9 0V9M5 10h14v7.5a2 2 0 0 1-2 2h-1v2h-2v-2h-4v2H8v-2H7a2 2 0 0 1-2-2V10Z"
      />
      <path d="m8 2-1.5-1M16 2l1.5-1M9 13v2m6-2v2" />
    </template>
    <template v-else-if="name === 'windows'">
      <path
        d="m3 5 8-1.2v7H3V5Zm10-1.5L21 2v8.8h-8V3.5ZM3 12.5h8v7L3 18.3v-5.8Zm10 0h8V22l-8-1.2v-8.3Z"
      />
    </template>
    <template v-else-if="name === 'macos'">
      <rect x="3" y="3" width="18" height="14" rx="1.5" />
      <path d="M1.5 20h21l-2-3H3.5l-2 3Z" />
    </template>
    <template v-else-if="name === 'linux'">
      <rect x="2.5" y="3.5" width="19" height="17" rx="2" />
      <path d="m7 9 3 3-3 3m5 0h5" />
    </template>
    <template v-else>
      <path
        d="M2 9.5a14.5 14.5 0 0 1 20 0M5.5 13a9.5 9.5 0 0 1 13 0M9 16.5a4.5 4.5 0 0 1 6 0M12 20h.01"
      />
      <path d="M3 20h18" />
    </template>
  </svg>
</template>

<script setup>
defineProps({ name: { type: String, required: true } })
</script>
