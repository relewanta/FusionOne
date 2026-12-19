<template>
  <div class="ac-home-grid">
    <TrialActivation
      v-if="profile.trial_pending && !profile.has_active_vpn"
      :status="profile.trial_status"
      @refresh="$emit('refresh')"
      @support="$emit('support')"
    />
    <template v-else>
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
              <template v-else>{{
                profile.user.expire_at
                  ? 'Подписка закончилась'
                  : 'Выберите подписку'
              }}</template>
            </h2>
            <p v-if="!profile.has_active_vpn" class="ac-capacity">
              Выберите срок подписки, чтобы подключиться.
            </p>
            <button
              class="ac-button ac-primary ac-hero-renew"
              @click="$emit('renew')"
            >
              {{
                profile.has_active_vpn ? 'Продлить подписку' : 'Выбрать тариф'
              }}
            </button>
          </div>
          <button
            class="ac-subscription-device-summary"
            type="button"
            @click="
              devices.length ? $emit('devices') : $emit('navigate', 'connect')
            "
          >
            <AppIcon
              name="devices"
              :size="18"
              class="ac-subscription-device-mark"
            />
            <span class="ac-subscription-device-copy">
              <strong>{{
                devices.length ? 'Устройства' : 'Устройства не подключены'
              }}</strong>
              <small>{{
                devices.length ? deviceNames : 'Нажмите, чтобы начать настройку'
              }}</small>
            </span>
            <span v-if="devices.length" class="ac-subscription-device-count">
              {{ devices.length }} /
              {{ Number(profile.user.devices_count || 0) }}
            </span>
          </button>
        </div>
      </section>
      <section class="ac-home-details" aria-label="Обходной трафик">
        <BypassTraffic
          compact
          :active="profile.has_active_vpn"
          @choose="$emit('traffic')"
        />
      </section>
    </template>
  </div>
</template>
<script setup>
import { computed } from 'vue'
import TrialActivation from '@/components/account/TrialActivation.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
const props = defineProps({
  profile: { type: Object, required: true },
  devices: { type: Array, default: () => [] },
})
defineEmits(['renew', 'traffic', 'devices', 'navigate', 'refresh', 'support'])
import AnimatedNumber from '@/miniapp/components/AnimatedNumber.vue'
import BypassTraffic from '@/components/account/BypassTraffic.vue'
import { formatShortDate as formatDate } from '@/shared/lib/format'

const deviceNames = computed(() =>
  [
    ...props.devices
      .slice(0, 2)
      .map((device) => device.Name || device.name || 'Устройство'),
    ...(props.devices.length > 2 ? [`+${props.devices.length - 2}`] : []),
  ].join(' · '),
)
</script>
