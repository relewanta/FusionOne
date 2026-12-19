<template>
  <div v-if="!profile.has_active_vpn" class="ac-card ac-empty">
    <AppIcon name="lock" :size="36" />
    <h2>Нужна активная подписка</h2>
    <p>
      Сначала выберите тариф. После оплаты здесь появится ссылка для
      подключения.
    </p>
    <button class="ac-button ac-primary" @click="$emit('navigate', 'billing')">
      Выбрать тариф
    </button>
  </div>
  <ConnectionSetup
    v-else
    :key="String(route.query.platform || '')"
    :user="profile.user"
    :apps="vpnApps"
    :initial-platform="String(route.query.platform || '')"
    @complete="$emit('navigate', 'overview')"
  />
</template>
<script setup>
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { useRoute } from 'vue-router'
const route = useRoute()
defineProps({
  profile: { type: Object, required: true },
  vpnApps: { type: Array, default: () => [] },
})
defineEmits(['navigate'])
import ConnectionSetup from '@/components/account/ConnectionSetup.vue'
</script>
