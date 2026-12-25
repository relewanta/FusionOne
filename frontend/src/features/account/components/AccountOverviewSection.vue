<template>
  <div class="ac-home-grid">
    <CurrentSubscriptionOrder
      v-if="r1"
      :key="profile.user.id"
      :owner="profile.user.id"
      :channel="channel"
      @fulfilled="$emit('refresh')"
    />
    <TrialActivation
      v-if="profile.trial_pending && !profile.has_active_vpn"
      :status="profile.trial_status"
      @refresh="$emit('refresh')"
      @support="$emit('support')"
    />
    <template v-if="profile.user">
      <section
        class="ac-subscription access-style-3"
        aria-labelledby="web-subscription-title"
      >
        <div v-if="profile.has_active_vpn" class="ac-hero-top">
          Подписка активна до
        </div>
        <div class="ac-subscription-body">
          <div class="ac-subscription-copy">
            <h2 id="web-subscription-title" class="ac-subscription-expiry">
              <AnimatedNumber
                v-if="profile.has_active_vpn"
                :value="formatDate(profile.user.expire_at) || '—'"
              />
              <template v-else>{{ inactiveSubscriptionLabel }}</template>
            </h2>
            <p v-if="!profile.has_active_vpn" class="ac-capacity">
              Выберите срок подписки, чтобы подключиться.
            </p>
            <button
              class="ac-button ac-primary ac-hero-renew"
              @click="$emit('renew')"
            >
              {{
                profile.has_active_vpn ? 'Продлить подписку' : 'Купить подписку'
              }}
            </button>
          </div>
          <button
            class="ac-subscription-device-summary"
            type="button"
            @click="
              registeredDeviceCount
                ? $emit('devices')
                : $emit('navigate', 'connect')
            "
          >
            <AppIcon
              name="devices"
              :size="18"
              class="ac-subscription-device-mark"
            />
            <span class="ac-subscription-device-copy">
              <strong>{{ deviceSummaryTitle }}</strong>
              <small>{{ deviceSummaryDescription }}</small>
            </span>
            <span v-if="devicesLoaded" class="ac-subscription-device-count">
              {{ registeredDeviceCount }} /
              {{ Number(profile.user.devices_count || 0) }}
            </span>
          </button>
          <p v-if="devicesError" class="ac-device-error" role="alert">
            Не удалось загрузить устройства.
            <button type="button" @click="$emit('refresh')">Повторить</button>
          </p>
        </div>
      </section>
      <section class="ac-home-details" aria-label="Обходной трафик">
        <BypassTraffic
          compact
          :active="canPurchaseBypass"
          @choose="$emit('traffic')"
        />
      </section>
    </template>
  </div>
</template>
<script setup>
import { computed } from 'vue'
import CurrentSubscriptionOrder from '@/features/billing/components/CurrentSubscriptionOrder.vue'
import TrialActivation from '@/components/account/TrialActivation.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
const props = defineProps({
  profile: { type: Object, required: true },
  channel: { type: String, default: 'web' },
  r1: Boolean,
  devices: { type: Array, default: () => [] },
  devicesCount: { type: Number, default: null },
  devicesLoaded: Boolean,
  devicesError: { type: [Object, String], default: null },
})
defineEmits(['renew', 'traffic', 'devices', 'navigate', 'refresh', 'support'])
import AnimatedNumber from '@/miniapp/components/AnimatedNumber.vue'
import BypassTraffic from '@/components/account/BypassTraffic.vue'
import { formatShortDate as formatDate } from '@/shared/lib/format'
import { hasPaidSubscription } from '../model/access'
import { subscriptionState } from '../model/access'

const canPurchaseBypass = computed(() => hasPaidSubscription(props.profile))
const inactiveSubscriptionLabel = computed(
  () =>
    ({
      expired: 'Подписка закончилась',
      paused: 'Доступ приостановлен',
      unavailable: 'Доступ не активен',
      none: 'Выберите подписку',
    })[subscriptionState(props.profile)] || 'Доступ не активен',
)
const deviceSummaryTitle = computed(() => {
  if (!props.devicesLoaded) return 'Устройства'
  return registeredDeviceCount.value ? 'Устройства' : 'Устройства не подключены'
})
const deviceSummaryDescription = computed(() => {
  if (props.devicesError) return 'Список временно недоступен'
  if (!props.devicesLoaded) return 'Загружаем список устройств…'
  return registeredDevices.value.length
    ? deviceNames.value
    : 'Нажмите, чтобы начать настройку'
})

const registeredDevices = computed(() =>
  props.devices.filter(
    (device) => !device.state || device.state === 'registered',
  ),
)
const registeredDeviceCount = computed(
  () => props.devicesCount ?? registeredDevices.value.length,
)
const deviceNames = computed(() =>
  [
    ...registeredDevices.value
      .slice(0, 2)
      .map(
        (device) =>
          device.Name ||
          device.name ||
          (device.slot ? `Устройство ${device.slot}` : 'Устройство'),
      ),
    ...(registeredDeviceCount.value > 2
      ? [`+${registeredDeviceCount.value - 2}`]
      : []),
  ].join(' · '),
)
</script>
