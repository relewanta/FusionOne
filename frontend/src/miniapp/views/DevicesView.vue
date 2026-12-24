<template>
  <R1DevicePanel v-if="r1" :owner="profile?.user?.id || ''" channel="miniapp" />
  <template v-else>
    <div
      class="mx-auto w-full max-w-[600px] px-4 pt-4 pb-6 flex flex-col gap-4"
    >
      <header class="flex items-end justify-between gap-4">
        <h1 class="m-title">Устройства</h1>
        <div class="text-right">
          <span
            class="block text-[28px] leading-none font-semibold text-white tabular-nums"
            aria-live="polite"
            :aria-label="`${devices.length} из ${deviceLimit} устройств`"
            ><AnimatedNumber :value="devices.length + ' / ' + deviceLimit"
          /></span>
        </div>
      </header>

      <p v-if="loading" class="m-note" role="status">Загрузка…</p>

      <div v-else-if="loadError" role="alert" class="m-error m-stack">
        <p>{{ loadError }}</p>
        <button @click="loadData" class="m-btn-ghost rounded-xl">
          Повторить
        </button>
      </div>

      <div v-else class="flex flex-col gap-5 mt-2">
        <!-- Прогресс слотов -->
        <section class="rounded-[24px] m-card p-5">
          <div class="flex items-center justify-between mb-4">
            <div class="flex flex-col">
              <span class="text-[15px] font-bold text-white">{{
                freeSlots > 0
                  ? `Свободно ${freeSlots} ${freeSlotWord}`
                  : 'Лимит исчерпан'
              }}</span>
              <span class="text-[13px] text-slate-400 mt-0.5"
                >Устройства привязываются автоматически при входе.</span
              >
            </div>
            <div class="m-tile t-blue w-11 h-11 rounded-[14px]">
              <AppIcon name="devices" :size="20" />
            </div>
          </div>
          <div
            class="flex gap-1.5 w-full"
            role="progressbar"
            aria-label="Использование лимита устройств"
            :aria-valuemin="0"
            :aria-valuemax="Math.max(deviceLimit, 1)"
            :aria-valuenow="Math.min(devices.length, Math.max(deviceLimit, 1))"
            :aria-valuetext="`${devices.length} из ${deviceLimit} устройств`"
          >
            <span
              v-for="i in deviceLimit"
              :key="i"
              aria-hidden="true"
              class="h-1.5 flex-1 rounded-full transition-all duration-500"
              :class="i <= devices.length ? 'bg-[#5B8CFF]' : 'bg-white/[0.08]'"
            ></span>
          </div>
        </section>

        <!-- Список устройств -->
        <TransitionGroup
          tag="section"
          name="device-list"
          class="flex flex-col gap-3"
        >
          <div
            v-if="devices.length === 0"
            key="empty"
            class="rounded-[24px] border border-dashed border-white/[0.09] bg-white/[0.01] p-8 text-center flex flex-col items-center"
          >
            <div class="m-tile t-slate w-14 h-14 rounded-2xl mb-4">
              <AppIcon name="laptop" :size="30" />
            </div>
            <h2 class="text-[16px] font-bold text-white">Пока нет устройств</h2>
            <p class="mt-1 text-[13px] leading-relaxed text-slate-400">
              Настройте VPN на своём телефоне или ПК — устройство появится здесь
              само.
            </p>
            <button
              @click="router.push('/setup')"
              class="m-btn-primary mt-6 h-12 px-6 rounded-2xl text-[14px]"
            >
              Настроить VPN
            </button>
          </div>

          <div
            v-for="(device, index) in devices"
            :key="device.HWID"
            class="rounded-[24px] m-card p-4 flex items-center gap-4 transition-all hover:bg-white/[0.03]"
          >
            <div class="m-tile t-slate w-11 h-11 rounded-[14px]">
              <AppIcon :name="deviceIcon(device.Name)" :size="22" />
            </div>
            <div class="flex-1 min-w-0 flex flex-col justify-center">
              <div class="flex items-center gap-2">
                <span class="text-[14px] font-bold text-white truncate">{{
                  device.Name || `Устройство ${index + 1}`
                }}</span>
              </div>
              <span class="mt-1 text-[13px] text-slate-400 font-mono truncate"
                >ID: {{ shortHwid(device.HWID) }}</span
              >
            </div>
            <button
              @click="confirmDeleteDevice(device.HWID)"
              :disabled="actionLoading"
              class="w-11 h-11 rounded-[14px] bg-white/[0.04] border border-white/[0.06] text-slate-400 hover:text-rose-400 hover:bg-rose-500/10 flex items-center justify-center transition-all disabled:opacity-50 shrink-0"
              :aria-label="
                'Отвязать ' + (device.Name || 'устройство ' + (index + 1))
              "
            >
              <AppIcon name="trash" :size="18" />
            </button>
          </div>
        </TransitionGroup>

        <!-- Докупка слотов -->
        <section
          v-if="hasActiveVPN"
          class="mt-2 rounded-[24px] m-card p-5 relative overflow-hidden"
        >
          <!-- Декор -->

          <div class="flex items-start gap-4 relative z-10">
            <div class="m-tile t-blue w-11 h-11 rounded-[14px]">
              <AppIcon name="plus-square" :size="20" />
            </div>
            <div class="flex-1 min-w-0">
              <h2 class="text-[15px] font-bold text-white">
                Подключить ещё устройство
              </h2>
              <p class="mt-1 text-[13px] leading-relaxed text-slate-400">
                Доплата рассчитывается за оставшиеся дни подписки.
              </p>
            </div>
          </div>

          <!-- Раньше цена не показывалась вообще, пока не откроется страница
             оплаты — человек мог передумать уже после перехода. Теперь
             видна ориентировочная (полная, до пересчёта на остаток дней)
             цена слота сразу, до клика — тот же принцип прозрачности,
             что и на экране тарифов. -->
          <div
            v-if="extraDevicePrice > 0"
            class="mt-4 flex items-center justify-between gap-3 rounded-2xl bg-white/[0.03] border border-white/[0.06] px-4 py-3 relative z-10"
          >
            <span class="text-[13px] text-slate-400"
              >Стоимость за полный срок</span
            >
            <span class="text-[14px] font-bold font-mono text-white"
              >до {{ money(extraDevicePrice) }} ₽</span
            >
          </div>

          <button
            @click="confirmBuyDeviceSlot"
            :disabled="actionLoading"
            class="m-btn-ghost mt-5 h-12 w-full rounded-2xl text-[13px]"
          >
            <AppIcon
              v-if="actionLoading"
              name="spinner"
              :size="16"
              class="m-spin"
            />
            <template v-else
              ><AppIcon name="plus" :size="16" /> Добавить устройство</template
            >
          </button>
        </section>

        <!-- Отмена слота -->
        <button
          v-if="canDecreaseDeviceLimit"
          @click="confirmDecreaseDeviceLimit"
          :disabled="actionLoading"
          class="mt-2 text-center text-[13px] font-semibold text-slate-400 hover:text-rose-400 transition-colors disabled:opacity-50 py-2"
        >
          Уменьшить лимит при следующем продлении
        </button>
      </div>
      <DeviceDecreaseDialog v-model="deviceDecreaseOpen" @saved="loadData" />
    </div>
  </template>
</template>

<script setup>
import R1DevicePanel from '@/features/account/components/R1DevicePanel.vue'
import DeviceDecreaseDialog from '@/features/account/components/DeviceDecreaseDialog.vue'

import AnimatedNumber from '../components/AnimatedNumber.vue'
import { useCheckout } from '@/composables/useCheckout'
import AppIcon from '../components/AppIcon.vue'
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { userApi, webApi } from '@/api'

const router = useRouter()
const loading = ref(true)
const loadError = ref('')
const actionLoading = ref(false)
const r1 = ref(false)
const profile = ref(null)
const devices = ref([])
const tariffs = ref([])

const hasActiveVPN = computed(() => Boolean(profile.value?.has_active_vpn))
const deviceLimit = computed(() =>
  Math.max(0, Number(profile.value?.user?.devices_count || 0)),
)
const freeSlots = computed(() =>
  Math.max(0, deviceLimit.value - devices.value.length),
)

const currentTariff = computed(
  () =>
    tariffs.value.find((t) => t.id === profile.value?.user?.tariff_id) || null,
)
// Полная (непроративанная) цена доп. слота для текущего тарифа. Реальная
// сумма к оплате зависит от оставшихся дней подписки и считается на
// бэкенде в момент покупки — здесь мы намеренно показываем "до X ₽",
// чтобы не соврать точной цифрой, но при этом не оставлять человека
// с полной неизвестностью перед переходом на оплату.
const extraDevicePrice = computed(() =>
  Number(currentTariff.value?.extra_device_price || 0),
)

const freeSlotWord = computed(() => {
  const n = freeSlots.value
  if (n === 1) return 'слот'
  if (n >= 2 && n <= 4) return 'слота'
  return 'слотов'
})

const canDecreaseDeviceLimit = computed(
  () => Number(profile.value?.user?.devices_count || 0) > 3,
)

const tgAlert = (msg) => {
  if (window.Telegram?.WebApp?.showAlert) window.Telegram.WebApp.showAlert(msg)
  else alert(msg)
}
const shortHwid = (hwid) => String(hwid || '').slice(0, 10) || '—'
const money = (value) =>
  Number(value || 0).toLocaleString('ru-RU', { maximumFractionDigits: 0 })

const deviceIcon = (name) => {
  const value = String(name || '').toLowerCase()
  if (
    value.includes('iphone') ||
    value.includes('ipad') ||
    value.includes('ios')
  )
    return 'smartphone'
  if (value.includes('android')) return 'smartphone'
  if (value.includes('mac')) return 'laptop'
  if (value.includes('windows') || value.includes('pc')) return 'monitor'
  if (value.includes('tv')) return 'tv'
  return 'smartphone'
}

const loadData = async () => {
  loading.value = true
  loadError.value = ''
  try {
    const [meRes, devRes, cfgRes] = await Promise.all([
      userApi.getMe(),
      userApi.getDevices(),
      webApi.getConfig(),
    ])
    r1.value = cfgRes.data?.r1_checkout === true
    profile.value = meRes.data
    devices.value = devRes.data?.devices || []
    tariffs.value = cfgRes.data?.tariffs || []
  } catch (e) {
    loadError.value = 'Не удалось загрузить устройства. Попробуйте ещё раз.'
  } finally {
    loading.value = false
  }
}

const confirmDeleteDevice = (hwid) => {
  const msg =
    'Отвязать это устройство? Вы сможете привязать его или другое в любой момент, просто подключившись к VPN.'
  if (window.Telegram?.WebApp?.showConfirm) {
    window.Telegram.WebApp.showConfirm(msg, (ok) => {
      if (ok) deleteDevice(hwid)
    })
  } else if (confirm(msg)) {
    deleteDevice(hwid)
  }
}

const deleteDevice = async (hwid) => {
  actionLoading.value = true
  try {
    await userApi.deleteDevice(hwid)
    window.Telegram?.WebApp?.HapticFeedback?.notificationOccurred('success')
    await loadData()
  } catch (e) {
    tgAlert(e.message || 'Ошибка отвязки устройства')
  } finally {
    actionLoading.value = false
  }
}

const confirmBuyDeviceSlot = () => {
  const priceHint =
    extraDevicePrice.value > 0
      ? ` Ориентировочно до ${money(extraDevicePrice.value)} ₽, точная сумма зависит от остатка дней.`
      : ''
  const msg = `Добавить платный слот?${priceHint} Продолжить?`
  if (window.Telegram?.WebApp?.showConfirm) {
    window.Telegram.WebApp.showConfirm(msg, (ok) => {
      if (ok) buyDeviceSlot()
    })
  } else if (confirm(msg)) {
    buyDeviceSlot()
  }
}

const checkout = useCheckout()
const buyDeviceSlot = async () => {
  actionLoading.value = true
  try {
    await checkout.start(
      () => userApi.buyDevice(),
      'Дополнительное устройство',
      { kind: 'device' },
    )
  } catch (e) {
    tgAlert(e.message || 'Ошибка оплаты')
  } finally {
    actionLoading.value = false
  }
}

const deviceDecreaseOpen = ref(false)
const confirmDecreaseDeviceLimit = () => {
  deviceDecreaseOpen.value = true
}

onMounted(loadData)
</script>

<style scoped>
.animate-fade-in {
  animation: fadeIn 0.25s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}
@keyframes fadeIn {
  from {
    opacity: 0;
    transform: translateY(8px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}
</style>

<style scoped>
.device-list-move,
.device-list-enter-active,
.device-list-leave-active {
  transition:
    opacity 220ms var(--m-ease),
    transform 300ms var(--m-ease);
}
.device-list-enter-from,
.device-list-leave-to {
  opacity: 0;
  transform: translateY(6px) scale(0.98);
}
.device-list-leave-active {
  position: absolute;
}
</style>
