<template>
  <section
    class="device-panel"
    :class="`is-${channel}`"
    :aria-label="
      purchaseOpen ? 'Покупка дополнительных мест' : 'Мои устройства'
    "
  >
    <R1PurchaseFlow
      v-if="purchaseOpen"
      :owner="owner"
      :channel="channel"
      initial-kind="device_extension"
    />
    <template v-else>
      <header v-if="channel === 'miniapp'" class="devices-heading">
        <div>
          <h2 id="devices-title">Мои устройства</h2>
        </div>
        <button
          class="icon-action"
          type="button"
          :disabled="busy"
          aria-label="Обновить список устройств"
          @click="load"
        >
          <AppIcon name="refresh" :size="18" />
        </button>
      </header>

      <div v-if="error" class="device-error" role="alert">
        <AppIcon name="alert" :size="19" />
        <p>{{ error }}</p>
        <button type="button" @click="load">Повторить</button>
      </div>

      <div
        v-if="!data && busy"
        class="device-loading"
        role="status"
        aria-busy="true"
        aria-label="Загружаем устройства"
      >
        <span v-for="i in 2" :key="i"></span>
      </div>

      <template v-if="data">
        <section
          v-if="data.limit > 0"
          class="device-capacity"
          :aria-label="`${data.used} из ${data.limit} устройств подключено`"
        >
          <div class="capacity-copy">
            <strong>{{ data.used }} из {{ data.limit }}</strong>
            <span>{{
              freeSlots
                ? `Свободно ${freeSlots} ${deviceWord(freeSlots)}`
                : 'Свободных мест нет'
            }}</span>
          </div>
          <div
            class="capacity-meter"
            role="progressbar"
            aria-label="Занятые места"
            :aria-valuemin="0"
            :aria-valuemax="Math.max(1, data.limit)"
            :aria-valuenow="Math.min(data.used, data.limit)"
            :aria-valuetext="`${data.used} из ${data.limit} устройств`"
          >
            <span
              v-for="i in Math.max(1, data.limit)"
              :key="i"
              aria-hidden="true"
              :class="{ filled: i <= data.used, unavailable: data.limit === 0 }"
            ></span>
          </div>
        </section>

        <div v-if="applying" class="device-pending" role="status">
          <AppIcon name="refresh" :size="17" />
          <span
            >Обновляем доступ для устройств. Это может занять немного
            времени.</span
          >
        </div>

        <div v-if="!data.registered.length" class="device-empty">
          <div class="empty-mark"><AppIcon name="devices" :size="23" /></div>
          <template v-if="data.limit > 0">
            <h3>Пока нет подключённых устройств</h3>
            <p>
              Войдите в VPN-приложение по вашей ссылке — устройство появится
              здесь автоматически.
            </p>
            <a v-if="setupUrl" :href="setupUrl" class="device-secondary"
              >Как подключить VPN</a
            >
          </template>
          <template v-else>
            <h3>Подписка не активна</h3>
            <p>
              После оформления подписки здесь появятся подключённые устройства и
              лимит мест.
            </p>
            <a :href="billingUrl" class="device-secondary">Выбрать подписку</a>
          </template>
        </div>

        <ul v-else class="device-list" aria-label="Подключённые устройства">
          <li
            v-for="(device, index) in data.registered"
            :key="device.id"
            class="device-card"
          >
            <div class="device-info">
              <strong>{{ deviceName(device, index) }}</strong>
              <span>Подключён {{ registeredDate(device.registered_at) }}</span>
            </div>
            <button
              type="button"
              class="icon-action remove-action"
              :disabled="busy"
              :aria-label="`Удалить ${deviceName(device, index)}`"
              @click="unbind(device, index)"
            >
              <AppIcon name="x" :size="19" />
            </button>
          </li>
        </ul>

        <div v-if="data.limit > 0" class="device-actions-footer">
          <button
            v-if="data.addon_available"
            type="button"
            class="device-primary"
            :disabled="busy"
            @click="openPurchase"
          >
            Добавить устройства
          </button>
        </div>
      </template>
    </template>
  </section>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useR1DeviceCommands } from '../composables/useR1DeviceCommands'
import R1PurchaseFlow from '@/features/billing/components/R1PurchaseFlow.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { deviceWord } from '@/shared/lib/format'

const props = defineProps({
  owner: { type: String, required: true },
  channel: { type: String, required: true },
})
const commands = useR1DeviceCommands()
const route = useRoute(),
  router = useRouter()
const purchaseOpen = computed(() => route.query.target === 'device-extension')
function openPurchase() {
  router.push({
    path: '/dashboard',
    query: { section: 'devices', target: 'device-extension' },
  })
}
const data = ref(null),
  error = ref(''),
  busy = ref(false)
const freeSlots = computed(() =>
  Math.max(0, Number(data.value?.limit || 0) - Number(data.value?.used || 0)),
)
const applying = computed(
  () => data.value?.projections?.some((p) => p.state !== 'applied') ?? false,
)
function registeredDate(value) {
  const timestamp = Date.parse(value)
  if (!Number.isFinite(timestamp)) return '—'
  return new Intl.DateTimeFormat('ru-RU', {
    day: '2-digit',
    month: '2-digit',
    year: 'numeric',
  }).format(timestamp)
}
const setupUrl = computed(() =>
  props.channel === 'miniapp' ? '/app/setup' : '/dashboard?section=connect',
)
const billingUrl = computed(() =>
  props.channel === 'miniapp' ? '/app/billing' : '/dashboard?section=billing',
)
const namesKey = computed(() => `fusion.device-names.v1.${props.owner}`)
let generation = 0,
  requests = new Map()
function savedNames() {
  try {
    const raw = JSON.parse(localStorage.getItem(namesKey.value) || '{}')
    return raw && typeof raw === 'object' && !Array.isArray(raw) ? raw : {}
  } catch {
    return {}
  }
}
function deviceName(device, index = 0) {
  const slot = Number(device.slot)
  return savedNames()[device.id] || `Устройство ${slot > 0 ? slot : index + 1}`
}
async function load() {
  const version = generation
  if (!props.owner) return
  busy.value = true
  error.value = ''
  try {
    const summary = await commands.list(props.owner)
    if (version === generation) data.value = summary
  } catch {
    if (version === generation)
      error.value =
        'Не удалось загрузить устройства. Проверьте соединение и повторите попытку.'
  } finally {
    if (version === generation) busy.value = false
  }
}
watch(
  () => props.owner,
  () => {
    generation++
    requests = new Map()
    data.value = null
    busy.value = false
    load()
  },
  { immediate: true },
)
async function unbind(device, index) {
  if (
    busy.value ||
    !window.confirm(
      `Удалить «${deviceName(device, index)}» из подключённых устройств?`,
    )
  )
    return
  const version = generation,
    key = `${device.id}:${device.revision}`
  if (!requests.has(key)) requests.set(key, globalThis.crypto.randomUUID())
  busy.value = true
  error.value = ''
  try {
    await commands.unbind(device, requests.get(key))
    if (version === generation) {
      const names = savedNames()
      delete names[device.id]
      localStorage.setItem(namesKey.value, JSON.stringify(names))
      await load()
    }
  } catch {
    if (version === generation)
      error.value =
        'Не удалось удалить устройство. Обновите список; запрос безопасно можно повторить.'
  } finally {
    if (version === generation) busy.value = false
  }
}
</script>

<style scoped>
.device-panel {
  --device-capacity-bg: var(--m-surface);
  --device-capacity-text: var(--m-text);
  --device-free-text: var(--m-success, #526813);
  --device-meter-empty: var(--m-line-strong);
  --device-meter-filled: var(--m-lime, #93ad30);
  display: grid;
  gap: 16px;
  min-width: 0;
  color: var(--m-text, #f1f3f6);
}
:global(html[data-fusion-theme='dark']) .device-panel {
  --device-capacity-bg: var(--m-surface-2);
  --device-capacity-text: var(--m-text);
  --device-free-text: var(--m-lime, #c5dc63);
  --device-meter-empty: var(--m-line-strong);
  --device-meter-filled: var(--m-lime, #c5dc63);
}
.device-panel.is-miniapp {
  width: 100%;
  max-width: 600px;
  margin: 0 auto;
  padding: 0 24px 26px;
}
.device-panel.is-web {
  width: 100%;
  max-width: 680px;
  margin: 0 auto;
}
.devices-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.eyebrow {
  margin: 0 0 4px;
  color: var(--m-link, #a7cfff);
  font-size: 10px;
  font-weight: 700;
  letter-spacing: 0.11em;
}
.devices-heading h2 {
  margin: 0;
  font-size: clamp(30px, 5.5vw, 36px);
  line-height: 1.2;
  font-weight: 660;
  letter-spacing: -0.04em;
}
.device-capacity {
  display: grid;
  gap: 12px;
  padding: 20px;
  border: 1px solid var(--m-line-strong);
  border-radius: 20px;
  background: var(--device-capacity-bg);
  color: var(--device-capacity-text);
  box-shadow: none;
}
.capacity-copy {
  display: grid;
  gap: 2px;
}
.capacity-copy strong {
  font-family: 'Russo One', 'Manrope', sans-serif;
  font-size: clamp(29px, 7vw, 38px);
  line-height: 1.15;
  letter-spacing: 0;
}
.capacity-copy span {
  color: var(--device-free-text);
  font-size: 12px;
  font-weight: 650;
}
.capacity-meter {
  display: flex;
  gap: 5px;
}
.capacity-meter span {
  flex: 1;
  border-radius: 8px;
  height: 7px;
  background: var(--device-meter-empty);
}
.capacity-meter .filled {
  background: var(--device-meter-filled);
}
.device-pending,
.device-error {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 13px;
  border: 1px solid #92bce533;
  border-radius: 14px;
  background: #92bce30a;
  color: var(--m-muted, #c0cad4);
  font-size: 12px;
  line-height: 1.5;
}
.device-pending p,
.device-error p {
  margin: 0;
  flex: 1;
}
.device-error {
  border-color: #e28f9a44;
  color: #e8bac2;
}
.device-error button {
  border: 0;
  background: none;
  color: inherit;
  text-decoration: underline;
  font: inherit;
  font-size: 12px;
}
.device-empty {
  display: grid;
  justify-items: center;
  gap: 9px;
  padding: 28px 22px;
  border: 1px solid var(--m-card-edge, #ffffff17);
  border-radius: 24px;
  background: var(--m-card-fill, #ffffff05);
  text-align: center;
}
.empty-mark {
  display: grid;
  place-items: center;
  flex: none;
  width: 46px;
  height: 46px;
  border-radius: 15px;
  background: color-mix(in srgb, var(--m-link, #9dc8ff) 12%, transparent);
  color: var(--m-link, #a7cfff);
}
.device-empty h3 {
  margin: 2px 0 0;
  font-size: 16px;
}
.device-empty p {
  max-width: 36ch;
  margin: 0;
  color: var(--m-muted, #acb5c0);
  font-size: 12px;
  line-height: 1.55;
}
.device-list {
  display: grid;
  gap: 6px;
  padding: 0;
  margin: 0;
  list-style: none;
}
.device-card {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
  padding: 8px 12px;
  border: 1px solid var(--m-line);
  border-radius: 16px;
  background: var(--m-surface);
  color: var(--m-text);
  box-shadow: var(--m-shadow-card);
}
.device-info {
  display: grid;
  gap: 2px;
  min-width: 0;
}
.device-info strong {
  font-size: 14px;
  font-weight: 750;
  overflow-wrap: anywhere;
}
.device-info > span {
  color: var(--m-muted);
  font-size: 12px;
}
.icon-action {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border: 0;
  border-radius: 11px;
  background: transparent;
  color: var(--m-text);
  cursor: pointer;
}
.icon-action:disabled {
  opacity: 0.45;
}
.remove-action:hover {
  color: #e7a1ab;
}
.device-actions-footer {
  display: grid;
}
.device-primary {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  min-height: 52px;
  padding: 12px 17px;
  border: 2px solid #17191c;
  border-radius: 15px;
  background: #c5dc63;
  color: #17191c;
  box-shadow: 0 4px 0 #000;
  font: inherit;
  font-size: 13px;
  font-weight: 800;
  text-decoration: none;
}
.device-primary:disabled {
  opacity: 0.5;
}
.device-secondary {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 44px;
  padding: 10px 16px;
  border: 1px solid var(--m-line-strong);
  border-radius: 12px;
  color: var(--m-text);
  background: var(--m-surface);
  font-weight: 700;
  text-decoration: none;
}
.device-loading {
  display: grid;
  gap: 9px;
}
.device-loading span {
  height: 82px;
  border-radius: 17px;
  background: linear-gradient(90deg, #ffffff08, #ffffff18, #ffffff08);
  background-size: 200% 100%;
  animation: loading 1.4s infinite;
}
@keyframes loading {
  to {
    background-position: -200% 0;
  }
}
@media (max-width: 370px) {
  .device-panel.is-miniapp {
    padding-inline: 18px;
  }
  .device-card {
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 8px;
    padding: 10px;
  }
}
.icon-action:focus-visible,
.device-primary:focus-visible,
.device-secondary:focus-visible {
  outline: 3px solid #17191c;
  outline-offset: 3px;
}
.icon-action:focus-visible {
  outline-color: #c5dc63;
}
@media (prefers-reduced-motion: reduce) {
  .device-loading span {
    animation: none;
  }
}
</style>
