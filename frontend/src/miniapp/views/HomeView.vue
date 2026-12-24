<template>
  <div class="m-page m-stack home-page">
    <h1 class="m-title">Мой доступ</h1>
    <p
      v-if="loaded && showLegacyBypass && !bypassInitialized"
      class="m-note"
      role="status"
    >
      Загрузка…
    </p>
    <div v-else-if="!loaded" role="alert" class="m-error m-stack">
      <h2>Не удалось загрузить подписку</h2>
      <p class="m-note">Проверьте интернет и попробуйте ещё раз.</p>
      <button @click="load" class="m-btn-ghost rounded-xl">
        Повторить загрузку
      </button>
    </div>
    <template v-else>
      <p v-if="error" role="status" class="m-error m-note">
        Показаны последние загруженные данные.
        <button @click="load" class="underline">Обновить</button>
      </p>
      <TrialActivation
        v-if="profile?.trial_pending && !hasActiveVPN"
        :status="profile.trial_status"
        @refresh="load"
        @support="router.push('/support')"
      />
      <section
        v-else
        class="subscription m-card"
        aria-labelledby="subscription-title"
      >
        <div class="subscription-top">
          <span>{{ hasActiveVPN ? 'Доступ до' : 'Подписка' }}</span><span
            class="subscription-tag"
            :class="state"
            >{{ status }}</span
          >
        </div>
        <h2 id="subscription-title">
          <AnimatedNumber v-if="hasActiveVPN" :value="expiry" /><template
            v-else-if="accessPending"
            >Доступ подготавливается</template
          ><template v-else>{{
            user.expire_at ? 'Доступ закончился' : 'Выберите подписку'
          }}</template>
        </h2>
        <p v-if="hasActiveVPN" class="capacity">
          <AppIcon name="devices" :size="17" /><AnimatedNumber
            :value="
              'На ' +
              Number(user.devices_count || 0) +
              ' ' +
              deviceWord(user.devices_count || 0)
            "
          />
        </p>
        <p v-else-if="accessPending" class="m-note">
          Подписка оформлена. Подключение ещё не готово. Повторно оплачивать не
          нужно.
        </p>
        <p v-else class="m-note">Выберите срок подписки, чтобы подключиться.</p>
        <button
          @click="router.push('/billing?target=subscription')"
          class="subscription-renew"
        >
          {{
            accessPending
              ? 'Проверить покупку'
              : hasActiveVPN
                ? 'Продлить подписку'
                : 'Выбрать тариф'
          }}
        </button>
      </section>
      <BypassTraffic
        v-if="showLegacyBypass"
        compact
        :active="hasActiveVPN"
        @choose="router.push('/billing?target=bypass')"
      />
      <button @click="router.push('/devices')" class="m-card devices-link">
        <span class="device-tile"><AppIcon name="devices" :size="22" /></span
        ><span
          ><strong>Мои устройства</strong
          ><small
            ><AnimatedNumber
              v-if="deviceCount !== null"
              :value="
                deviceCount +
                ' из ' +
                Number(user.devices_count || 0) +
                ' мест занято'
              "
            /><template v-else
              >Посмотреть подключённые устройства</template
            ></small
          ></span
        >
      </button>
    </template>
  </div>
</template>
<script setup>
import { closedTestPreview } from '../composables/closedTestPreview'
import { useBypassData } from '@/composables/useBypassData'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { userApi } from '@/api'
import { useMiniappData } from '../composables/useMiniappData'
import TrialActivation from '@/components/account/TrialActivation.vue'
import BypassTraffic from '@/components/account/BypassTraffic.vue'
import AnimatedNumber from '../components/AnimatedNumber.vue'
import { deviceWord } from '@/shared/lib/format'
const router = useRouter(),
  {
    profile,
    config,
    loaded,
    error,
    user,
    hasActiveVPN,
    accessPending,
    hasBought,
    daysLeft,
    load,
  } = useMiniappData(),
  deviceCount = ref(null)
const { initialized: bypassInitialized } = useBypassData()
const showLegacyBypass = computed(
  () =>
    config.value?.r1_checkout !== true &&
    !closedTestPreview(config.value, profile.value),
)
const state = computed(() =>
  accessPending.value
    ? 'pending'
    : hasActiveVPN.value
      ? daysLeft.value <= 3 && hasBought.value
        ? 'soon'
        : hasBought.value
          ? 'active'
          : 'trial'
      : user.value.expire_at
        ? 'expired'
        : 'new',
)
const status = computed(
  () =>
    ({
      pending: 'Готовится',
      active: 'Активна',
      trial: 'Пробный период',
      soon: 'Осталось ' + daysLeft.value + ' дн.',
      expired: 'Истекла',
      new: 'Не подключена',
    })[state.value],
)
const expiry = computed(() =>
  user.value.expire_at
    ? new Date(user.value.expire_at).toLocaleDateString('ru-RU', {
        day: 'numeric',
        month: 'long',
      })
    : '—',
)

let alive = true
async function devices() {
  try {
    const { data } = await userApi.getDevices()
    if (alive) deviceCount.value = (data.devices || []).length
  } catch {
    if (alive) deviceCount.value = null
  }
}
onMounted(() => {
  load()
  devices()
  window.addEventListener('fusion:purchase-fulfilled', devices)
})
onUnmounted(() => {
  alive = false
  window.removeEventListener('fusion:purchase-fulfilled', devices)
})
</script>
<style scoped>
.home-page {
  gap: 18px;
}
.home-page > .m-title {
  margin: 5px 0 10px;
  font-size: clamp(30px, 7vw, 36px);
  letter-spacing: -0.045em;
}
.subscription {
  position: relative;
  isolation: isolate;
  overflow: hidden;
  padding: 23px;
  border-radius: 25px;
  border: 1px solid rgba(166, 204, 244, 0.2);
  background:
    radial-gradient(
      ellipse at 95% 110%,
      #268acb 0%,
      #245ecc 27%,
      transparent 66%
    ),
    radial-gradient(ellipse at -10% 105%, #347ddd 0%, transparent 64%),
    linear-gradient(160deg, #1c2533, #15202d 50%, #173e6b);
  box-shadow:
    inset 0 1px 0 #ffffff0d,
    0 10px 36px #0003,
    0 16px 40px #245ecc12;
}
.subscription::before {
  content: '';
  position: absolute;
  inset: 0;
  z-index: -1;
  background: linear-gradient(
    125deg,
    transparent 42%,
    #ffffff05 43%,
    transparent 70%
  );
  pointer-events: none;
}
.subscription-top {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
  color: #c6d6e8;
  font-size: 14px;
}
.subscription-tag {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 5px 10px;
  border-radius: 100px;
  border: 1px solid #ffffff12;
  background: #ffffff08;
  font-size: 12px;
  color: #d9eedf;
  white-space: nowrap;
}
.subscription-tag.active::before,
.subscription-tag.trial::before {
  content: '';
  width: 5px;
  height: 5px;
  background: #a8e6bd;
  border-radius: 50%;
  box-shadow: 0 0 9px #a8e6bd40;
}
.subscription-tag.soon {
  color: #f0d69d;
}
.subscription-tag.expired {
  color: #f0b7c7;
}
.subscription h2 {
  font-size: clamp(36px, 10.5vw, 46px);
  line-height: 1.15;
  font-weight: 650;
  letter-spacing: -0.055em;
  margin: 34px 0 11px;
  color: #fff;
  text-shadow: 0 2px 20px #b2d6ff14;
  overflow-wrap: anywhere;
}
.capacity {
  display: flex;
  gap: 8px;
  align-items: center;
  color: #d0e4f6;
  font-size: 14px;
}
.subscription-renew {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  width: 100%;
  min-height: 46px;
  margin-top: 24px;
  padding: 11px 15px;
  border-radius: 11px;
  border: 2px solid #11131a;
  background: var(--m-action-surface);
  color: var(--m-action-ink);
  font-size: 14px;
  font-weight: 750;
  box-shadow: 0 3px 0 #08090b;
}
.subscription-renew svg {
  transition: transform 260ms var(--m-ease);
}
.subscription-renew:hover svg {
  transform: translateX(3px);
}
.devices-link {
  display: flex;
  gap: 14px;
  align-items: center;
  padding: 18px 4px;
  min-height: 88px;
  text-align: left;
  border: 0;
  border-radius: 0;
  background: none;
  box-shadow: none;
  backdrop-filter: none;
  -webkit-backdrop-filter: none;
}
.device-tile {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border: 1px solid #ffffff12;
  border-radius: 15px;
  color: #c5d4df;
  background: linear-gradient(145deg, #ffffff0c, #ffffff03);
  box-shadow: inset 0 1px 0 #ffffff08;
  flex: none;
}
.devices-link strong {
  display: block;
  font-size: 15px;
  font-weight: 550;
}
.devices-link small {
  display: block;
  font-size: 13px;
  margin-top: 4px;
  color: var(--m-muted);
}
.devices-link > svg:last-child {
  margin-left: auto;
  color: var(--m-faint);
  flex: none;
}
.legal {
  font-size: 12px;
  line-height: 1.6;
  text-align: center;
}
.legal button {
  text-decoration: underline;
  text-underline-offset: 3px;
}
@media (min-width: 920px) {
  .home-page {
    max-width: none;
    display: grid;
    grid-template-columns: minmax(0, 1.12fr) minmax(0, 1fr);
    gap: 20px;
  }
  .home-page > .m-title,
  .home-page > .m-error {
    grid-column: 1/-1;
  }
  .subscription {
    grid-row: span 2;
  }
  .legal {
    grid-column: 1/-1;
  }
}
@media (max-width: 350px) {
  .subscription {
    padding: 20px 18px;
  }
  .subscription h2 {
    font-size: 36px;
  }
  .subscription-top {
    font-size: 13px;
  }
}
</style>
