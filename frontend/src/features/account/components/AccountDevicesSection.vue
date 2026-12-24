<template>
  <div v-if="configError" class="ac-card ac-empty" role="alert">
    <h2>Настройки кабинета недоступны</h2>
    <p>Не удалось проверить доступные действия. Повторите загрузку.</p>
    <button class="ac-button ac-secondary" @click="$emit('refresh')">
      Повторить загрузку
    </button>
  </div>
  <R1DevicePanel v-else-if="r1" :owner="profile.user.id" :channel="channel" />
  <template v-else>
    <section class="ac-card">
      <div class="ac-between ac-wrap">
        <div>
          <h2>{{ deviceHeading }}</h2>
          <p v-if="devicesError" role="alert">
            Не удалось загрузить список.
            <button type="button" @click="$emit('refresh')">Повторить</button>
          </p>
          <p v-else-if="devicesLoaded">
            Устройства, подключённые к вашей подписке.
          </p>
          <p v-else role="status">Загружаем список устройств…</p>
        </div>
        <button
          class="ac-button ac-secondary"
          :disabled="
            !devicesLoaded ||
            actionLoading ||
            !profile.has_active_vpn ||
            !currentTariff
          "
          @click="$emit('buy')"
        >
          <AppIcon name="plus" :size="17" />Добавить место
        </button>
      </div>
      <div v-if="devicesLoaded && !devices.length" class="ac-empty">
        <AppIcon name="devices" :size="38" />
        <h2>Пока нет устройств</h2>
        <p>Подключите VPN на телефоне или компьютере.</p>
        <button
          class="ac-button ac-primary"
          @click="$emit('navigate', 'connect')"
        >
          Как подключиться
        </button>
      </div>
      <div v-else-if="devicesLoaded" class="ac-device-list">
        <div v-for="dev in devices" :key="dev.HWID" class="ac-device-row">
          <span class="ac-tile"><AppIcon name="devices" /></span>
          <div>
            <strong>{{ dev.Name || 'Устройство' }}</strong><small
              >ID: {{ dev.HWID?.slice(0, 8) }}</small
            >
          </div>
          <button
            class="ac-icon-button ac-danger-text"
            :aria-label="`Отвязать ${dev.Name || 'устройство'}`"
            :disabled="actionLoading"
            @click="$emit('unbind', dev.HWID)"
          >
            <AppIcon name="trash" :size="19" />
          </button>
        </div>
      </div>
    </section>
    <section v-if="devicesLoaded" class="ac-card">
      <h2>Лимит устройств</h2>
      <p>
        Отвязка устройства не уменьшает стоимость подписки. Отказаться от
        дополнительного места можно со следующего оплаченного периода.
      </p>
      <p v-if="profile.user.scheduled_device_limit > 0" class="ac-notice">
        Со следующего периода:
        {{ profile.user.scheduled_device_limit }}
        {{ deviceWord(profile.user.scheduled_device_limit) }}.
      </p>
      <button
        v-if="canDecreaseDeviceLimit && !profile.user.scheduled_device_limit"
        class="ac-text-button"
        :disabled="actionLoading"
        @click="$emit('decrease')"
      >
        Уменьшить лимит на одно место
      </button>
    </section>
  </template>
</template>
<script setup>
import { computed } from 'vue'
import R1DevicePanel from './R1DevicePanel.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
const props = defineProps({
  channel: { type: String, default: 'web' },
  profile: { type: Object, required: true },
  r1: Boolean,
  devices: { type: Array, default: () => [] },
  devicesLoaded: Boolean,
  devicesError: { type: [Object, String], default: null },
  configError: { type: [Object, String], default: null },
  currentTariff: Object,
  canDecreaseDeviceLimit: Boolean,
  actionLoading: Boolean,
})
defineEmits(['navigate', 'buy', 'decrease', 'unbind', 'refresh'])
import { deviceWord } from '@/shared/lib/format'
const deviceHeading = computed(() => {
  if (!props.devicesLoaded) return 'Устройства'
  return `${props.devices.length} из ${Number(props.profile.user.devices_count || 0)} устройств`
})
</script>
