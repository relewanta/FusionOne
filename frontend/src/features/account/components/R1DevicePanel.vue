<template>
  <section
    class="device-panel"
    :class="`is-${channel}`"
    aria-labelledby="devices-title"
  >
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
          <strong>{{
            data.limit
              ? `${data.used} из ${data.limit} устройств подключено`
              : 'Подписка не активна'
          }}</strong>
          <span>{{
            data.limit
              ? freeSlots
                ? `Можно подключить ещё ${freeSlots}`
                : 'Все места заняты'
              : 'Оформите подписку, чтобы подключить устройства.'
          }}</span>
        </div>
        <div
          class="capacity-meter"
          role="progressbar"
          aria-label="Занятые места"
          :aria-valuemin="0"
          :aria-valuemax="Math.max(1, data.limit)"
          :aria-valuenow="Math.min(data.used, data.limit)"
        >
          <span
            v-for="i in Math.max(1, data.limit)"
            :key="i"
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
            Войдите в VPN-приложение по вашей ссылке — устройство появится здесь
            автоматически.
          </p>
          <a v-if="setupUrl" :href="setupUrl" class="device-primary"
            >Как подключить VPN</a
          >
        </template>
        <template v-else>
          <h3>Подписка не активна</h3>
          <p>
            После оформления подписки здесь появятся подключённые устройства и
            лимит мест.
          </p>
          <a :href="billingUrl" class="device-primary">Выбрать подписку</a>
        </template>
      </div>

      <ul v-else class="device-list" aria-label="Подключённые устройства">
        <li
          v-for="device in data.registered"
          :key="device.id"
          class="device-card"
        >
          <div class="device-mark"><AppIcon name="devices" :size="19" /></div>
          <div class="device-info">
            <template v-if="editingId === device.id">
              <form class="rename-form" @submit.prevent="saveName(device)">
                <label class="sr-only" :for="`device-name-${device.id}`"
                  >Название устройства</label
                >
                <input
                  :id="`device-name-${device.id}`"
                  v-model="draftName"
                  maxlength="40"
                  autocomplete="off"
                  :disabled="busy"
                />
                <button
                  type="submit"
                  :disabled="busy || !draftName.trim()"
                  aria-label="Сохранить название"
                >
                  Сохранить
                </button>
                <button
                  type="button"
                  :disabled="busy"
                  aria-label="Отменить переименование"
                  @click="cancelRename"
                >
                  <AppIcon name="x" :size="17" />
                </button>
              </form>
            </template>
            <template v-else>
              <strong>{{ deviceName(device) }}</strong>
              <span>Подключено {{ dateTime(device.registered_at) }}</span>
            </template>
          </div>
          <div class="device-actions">
            <button
              type="button"
              class="icon-action"
              :disabled="busy"
              :aria-label="`Переименовать ${deviceName(device)}`"
              @click="beginRename(device)"
            >
              <AppIcon name="edit" :size="17" />
            </button>
            <button
              type="button"
              class="icon-action remove-action"
              :disabled="busy"
              :aria-label="`Удалить ${deviceName(device)}`"
              @click="unbind(device)"
            >
              <AppIcon name="trash" :size="17" />
            </button>
          </div>
          <span
            class="device-status"
            :class="
              device.state === 'registered' ? 'status-active' : 'status-pending'
            "
            >{{
              device.state === 'registered' ? 'Подключено' : 'Отключается'
            }}</span
          >
          <details class="device-help">
            <summary>Как это работает</summary>
            <p>
              Место занимает устройство, с которого вы вошли в VPN-приложение.
              Обычное подключение и обход используют одно и то же место.
              Название сохраняется в этом браузере.
            </p>
          </details>
        </li>
      </ul>

      <div v-if="data.limit > 0" class="device-actions-footer">
        <button
          v-if="data.addon_available"
          type="button"
          class="device-primary"
          :disabled="busy"
          @click="purchaseOpen = !purchaseOpen"
        >
          Добавить место
        </button>
        <button
          v-if="data.addon_available && data.limit > 3"
          type="button"
          class="device-secondary"
          :disabled="busy"
          @click="decreaseOpen = true"
        >
          Изменить лимит к продлению
        </button>
      </div>
      <R1PurchaseFlow
        v-if="purchaseOpen"
        :owner="owner"
        :channel="channel"
        initial-kind="device_extension"
      />
      <details v-if="data.limit > 0" class="device-help general-help">
        <summary>Подробнее о местах и лимите</summary>
        <p v-if="data.next_at">
          С {{ dateTime(data.next_at) }} лимит составит
          {{ data.next_limit }} устройств.
        </p>
        <p v-if="data.expiry">
          Текущая подписка действует до {{ dateTime(data.expiry) }}.
        </p>
        <p>
          При уменьшении лимита выберите устройства, которые хотите оставить.
          Оплаченные периоды и ранее созданные счета не меняются.
        </p>
      </details>
    </template>
    <DeviceDecreaseDialog v-model="decreaseOpen" @saved="load" />
  </section>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { useR1DeviceCommands } from '../composables/useR1DeviceCommands'
import R1PurchaseFlow from '@/features/billing/components/R1PurchaseFlow.vue'
import DeviceDecreaseDialog from './DeviceDecreaseDialog.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { formatDateTime } from '@/shared/lib/format'

const props = defineProps({
  owner: { type: String, required: true },
  channel: { type: String, required: true },
})
const commands = useR1DeviceCommands()
const data = ref(null),
  error = ref(''),
  busy = ref(false),
  purchaseOpen = ref(false),
  decreaseOpen = ref(false),
  editingId = ref(''),
  draftName = ref('')
const freeSlots = computed(() =>
  Math.max(0, Number(data.value?.limit || 0) - Number(data.value?.used || 0)),
)
const applying = computed(
  () => data.value?.projections?.some((p) => p.state !== 'applied') ?? false,
)
const dateTime = formatDateTime
const setupUrl = computed(() =>
  props.channel === 'miniapp' ? '/app/setup' : '/dashboard?section=connect',
)
const billingUrl = computed(() =>
  props.channel === 'miniapp' ? '/billing' : '/dashboard?section=billing',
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
function deviceName(device) {
  return savedNames()[device.id] || `Устройство ${device.slot}`
}
function beginRename(device) {
  editingId.value = device.id
  draftName.value = deviceName(device)
  requestAnimationFrame(() =>
    document.getElementById(`device-name-${device.id}`)?.focus(),
  )
}
function cancelRename() {
  editingId.value = ''
  draftName.value = ''
}
function saveName(device) {
  const name = draftName.value.trim().replace(/\s+/g, ' ').slice(0, 40)
  if (!name) return
  const names = savedNames()
  names[device.id] = name
  localStorage.setItem(namesKey.value, JSON.stringify(names))
  cancelRename()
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
    purchaseOpen.value = false
    decreaseOpen.value = false
    cancelRename()
    load()
  },
  { immediate: true },
)
async function unbind(device) {
  if (
    busy.value ||
    !window.confirm(
      `Удалить «${deviceName(device)}» из подключённых устройств?`,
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
  display: grid;
  gap: 16px;
  min-width: 0;
  color: var(--m-text, #f1f3f6);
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
  gap: 13px;
  padding: 20px 22px;
  border: 1px solid rgba(166, 204, 244, 0.2);
  border-radius: 25px;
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
    0 10px 36px #0003;
}
.capacity-copy {
  display: grid;
  gap: 5px;
}
.capacity-copy strong {
  font-size: 16px;
  letter-spacing: -0.02em;
}
.capacity-copy span {
  color: var(--m-muted, #aab2be);
  font-size: 12px;
}
.capacity-meter {
  display: flex;
  gap: 5px;
}
.capacity-meter span {
  height: 5px;
  flex: 1;
  border-radius: 8px;
  background: var(--m-line-strong, #ffffff1c);
}
.capacity-meter .filled {
  background: var(--m-link, #9dc8ff);
}
.capacity-meter .unavailable {
  opacity: 0.35;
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
.empty-mark,
.device-mark {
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
  gap: 9px;
  padding: 0;
  margin: 0;
  list-style: none;
}
.device-card {
  display: grid;
  grid-template-columns: 46px minmax(0, 1fr) auto;
  align-items: center;
  gap: 11px;
  padding: 13px;
  border: 1px solid var(--m-line, #ffffff16);
  border-radius: 20px;
  background: var(--m-card-fill, #ffffff04);
}
.device-info {
  display: grid;
  gap: 5px;
  min-width: 0;
}
.device-info strong {
  font-size: 13px;
  overflow-wrap: anywhere;
}
.device-info > span {
  color: var(--m-muted, #aab2be);
  font-size: 11px;
}
.device-actions {
  display: flex;
  gap: 5px;
}
.icon-action {
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  border: 1px solid var(--m-line, #ffffff1c);
  border-radius: 12px;
  background: transparent;
  color: var(--m-muted, #c0c7d0);
}
.icon-action:disabled {
  opacity: 0.45;
}
.remove-action:hover {
  color: #e7a1ab;
}
.device-status {
  grid-column: 2/-1;
  justify-self: start;
  padding: 4px 8px;
  border-radius: 999px;
  font-size: 10px;
}
.status-active {
  background: #68c89b16;
  color: #91d7b2;
}
.status-pending {
  background: #e2b15d17;
  color: #e2c083;
}
.device-help {
  grid-column: 1/-1;
  color: var(--m-muted, #aab2be);
  font-size: 11px;
  line-height: 1.55;
}
.device-help summary {
  width: max-content;
  max-width: 100%;
  min-height: 36px;
  display: flex;
  align-items: center;
  cursor: pointer;
  color: var(--m-link, #a7cfff);
}
.device-help p {
  margin: 2px 0 5px;
}
.rename-form {
  display: flex;
  gap: 5px;
  min-width: 0;
}
.rename-form input {
  width: 100%;
  min-width: 0;
  height: 39px;
  padding: 0 10px;
  border: 1px solid var(--m-line-strong, #ffffff28);
  border-radius: 10px;
  background: var(--m-surface, #1a1d23);
  color: inherit;
  font: inherit;
  font-size: 13px;
}
.rename-form button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 76px;
  height: 39px;
  padding: 0 9px;
  flex: none;
  border: 1px solid var(--m-line, #ffffff1c);
  border-radius: 10px;
  background: transparent;
  color: inherit;
  font-size: 11px;
  font-weight: 650;
}
.device-actions-footer {
  display: grid;
  gap: 8px;
}
.device-primary,
.device-secondary {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 48px;
  padding: 12px 17px;
  border: 1px solid transparent;
  border-radius: 100px;
  background: var(--m-action-surface, linear-gradient(120deg, #fff, #edf6ff));
  color: var(--m-action-ink, #172c42);
  font: inherit;
  font-size: 13px;
  font-weight: 650;
  text-decoration: none;
}
.device-secondary {
  border-color: var(--m-line-strong, #ffffff20);
  border-radius: 100px;
  background: var(--m-highlight, #ffffff05);
  color: var(--m-text, #eef1f4);
}
.device-primary:disabled,
.device-secondary:disabled {
  opacity: 0.5;
}
.general-help {
  padding-top: 1px;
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
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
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
    grid-template-columns: 40px minmax(0, 1fr) auto;
    gap: 8px;
    padding: 10px;
  }
  .device-mark {
    width: 40px;
    height: 40px;
  }
  .device-actions {
    gap: 2px;
  }
  .icon-action {
    width: 36px;
    height: 36px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .device-loading span {
    animation: none;
  }
}
</style>
