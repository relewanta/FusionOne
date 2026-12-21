<template>
  <section
    v-if="
      !compact ||
      !initialized ||
      view?.enabled ||
      view?.purchased_bytes ||
      error
    "
    class="bypass-card"
    :class="{ 'is-compact': compact }"
    aria-label="Обходной трафик"
  >
    <div v-if="compact" class="bypass-heading">
      <h2>Обходной трафик</h2>
      <button
        class="info-button"
        aria-label="Что такое обход?"
        @click="about = true"
      >
        <AppIcon name="help" :size="16" />
      </button>
    </div>
    <p v-if="error" role="alert" class="bypass-error">
      {{ error }}
      <button
        type="button"
        :disabled="loading"
        @click="load"
        class="refresh-traffic"
      >
        Повторить
      </button>
    </p>
    <AccountLoader
      v-if="!initialized"
      class="bypass-placeholder"
      label="Загружаем bypass-трафик…"
    />
    <p
      v-else-if="view && !view.enabled && !view.purchased_bytes"
      class="bypass-note"
      role="status"
    >
      Пакеты обхода сейчас недоступны. Обычные серверы продолжают работать по
      подписке.
    </p>
    <template v-else-if="view">
      <div class="balance-row">
        <p class="bypass-balance">
          <AnimatedNumber :value="gb(view.remaining_bytes) + ' ГБ'" /><span
            >осталось</span
          >
        </p>
      </div>
      <p class="bypass-usage">
        Использовано {{ gb(view.used_bytes) }} из
        {{ gb(view.purchased_bytes) }} ГБ
      </p>
      <template v-if="compact">
        <div
          class="bypass-progress"
          role="progressbar"
          aria-label="Остаток обходного трафика"
          :aria-valuenow="percent"
          aria-valuemin="0"
          aria-valuemax="100"
          :aria-valuetext="
            gb(view.remaining_bytes) +
            ' из ' +
            gb(view.purchased_bytes) +
            ' ГБ осталось'
          "
        >
          <span :style="{ width: displayPercent + '%' }"></span>
        </div>
        <button
          v-if="view.enabled && active"
          class="topup-button topup-button-secondary"
          @click="emit('choose')"
        >
          Добавить трафик
        </button>
        <p
          v-else-if="view.enabled && !active"
          class="bypass-note"
          role="status"
        >
          Пакеты доступны при активной платной подписке.
        </p>
      </template>
      <template v-else>
        <fieldset v-if="active && view.enabled && view.packages?.length">
          <legend class="sr-only">Сколько трафика добавить?</legend>
          <div class="bypass-packs">
            <button
              v-for="p in view.packages"
              :key="p.id"
              :aria-label="p.name"
              :aria-pressed="selected?.id === p.id"
              :disabled="busy || !active"
              @click="selected = p"
            >
              <span
                v-if="selected?.id === p.id"
                class="pack-check"
                aria-hidden="true"
              ></span
              ><strong>{{ p.name }}</strong
              ><span>{{ money(p.price) }} ₽</span>
            </button>
          </div>
        </fieldset>
        <p v-else-if="active" class="bypass-note">
          Продажа пакетов пока недоступна.
        </p>
        <p v-if="selected && active" class="bypass-after-caption">
          Трафика после активации:
          <strong
            >{{
              gb(
                Number(view.remaining_bytes || 0) +
                  Number(selected.traffic_bytes || 0),
              )
            }}
            ГБ</strong
          >
        </p>
        <AnimatedDisclosure class="bypass-info" title="Как работает обход?"
          ><p>
            Остаток складывается. Трафик расходуется только на серверах DPI.
          </p></AnimatedDisclosure
        >
        <footer v-if="selected && active" class="bypass-summary">
          <div class="total">
            <span>К оплате</span
            ><strong
              ><AnimatedNumber :value="money(selected.price) + ' ₽'"
            /></strong>
          </div>
          <button class="bypass-primary" :disabled="busy" @click="buy">
            <AppIcon v-if="busy" name="spinner" class="m-spin" :size="18" />{{
              busy ? 'Создаём счёт…' : 'Перейти к оплате'
            }}
          </button>
          <p class="footer-note">Обход работает при активной подписке</p>
        </footer>
        <p v-if="!active" class="bypass-note" role="status">
          Для покупки дополнительных пакетов нужна активная платная подписка.
        </p>
        <button v-if="!active" class="bypass-primary" @click="emit('renew')">
          Выбрать подписку
        </button>
      </template>
      <p v-if="view.provisioning" role="status" class="bypass-note">
        Обновляем доступ и баланс. Если пакет уже оплачен, повторно покупать его
        не нужно.
      </p>
    </template>
  </section>
  <BottomSheet v-model="about" title="Обходной трафик"
    ><div class="bypass-about-copy">
      <RouterLink to="/guides" class="bypass-doc-link"
        >Не знаешь, для чего нужен обходной трафик?</RouterLink
      >
      <p class="bypass-note">
        Вы можете докупить отдельный трафик для обхода. Он работает только при
        активной подписке.
      </p>
    </div>
    <button class="bypass-primary bypass-about-action" @click="about = false">
      Понятно
    </button></BottomSheet
  >
</template>
<script setup>
import { ref, computed, onMounted, onUnmounted, nextTick, watch } from 'vue'
import { userApi } from '@/api'
import AnimatedNumber from '@/miniapp/components/AnimatedNumber.vue'
import AccountLoader from '@/components/account/AccountLoader.vue'
import AnimatedDisclosure from '@/miniapp/components/AnimatedDisclosure.vue'
import BottomSheet from '@/miniapp/components/BottomSheet.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { money } from '@/shared/lib/format'
import { useBypassData } from '@/composables/useBypassData'
import { RouterLink } from 'vue-router'
import { useCheckout } from '@/composables/useCheckout'
const props = defineProps({
  compact: Boolean,
  active: { type: Boolean, default: true },
})
const emit = defineEmits(['choose', 'checkout-started', 'renew'])
const about = ref(false)
const resource = useBypassData(),
  { view, error, loading, initialized } = resource,
  selected = ref(null)
const { busy, start, order } = useCheckout()
let timer
const gb = (n) =>
  (Math.max(0, Number(n) || 0) / 1e9).toLocaleString('ru-RU', {
    maximumFractionDigits: 2,
  })
const percent = computed(() =>
  Math.max(
    0,
    Math.min(
      100,
      Math.round(
        (Number(view.value?.remaining_bytes || 0) /
          Number(view.value?.purchased_bytes || 1)) *
          100,
      ),
    ),
  ),
)
const displayPercent = ref(0)
let progressEntered = false,
  progressFrame1 = 0,
  progressFrame2 = 0
watch(percent, (value) => {
  if (progressEntered) displayPercent.value = value
})
function load() {
  return resource.load(undefined, { force: true })
}
watch(
  view,
  (data) => {
    if (!data) return
    if (selected.value)
      selected.value =
        data.packages?.find((p) => p.id === selected.value.id) || null
    if (!selected.value) selected.value = data.packages?.[0] || null
  },
  { immediate: true },
)
async function buy() {
  if (!selected.value || busy.value || !props.active || !view.value?.enabled)
    return
  error.value = ''
  try {
    const pack = selected.value,
      id = pack.id,
      amount = Number(pack.price)
    const opened = await start(
      () => userApi.buyBypass(id),
      pack.name + ' обходного трафика',
      {
        kind: 'bypass',
        amount,
        paymentLabel: pack.name,
        purchaseKey: JSON.stringify(['bypass', id, amount]),
      },
    )
    if (opened) emit('checkout-started')
  } catch (e) {
    error.value = e.message || 'Не удалось создать счёт'
  }
}
function visible() {
  if (document.visibilityState === 'visible') load()
}
onMounted(() => {
  progressEntered = false
  displayPercent.value = 0
  nextTick(() => {
    progressFrame1 = requestAnimationFrame(() => {
      progressFrame2 = requestAnimationFrame(() => {
        progressEntered = true
        displayPercent.value = percent.value
      })
    })
  })
  resource.load()
  timer = setInterval(visible, 10000)
  window.addEventListener('fusion:purchase-fulfilled', load)
  document.addEventListener('visibilitychange', visible)
})
onUnmounted(() => {
  clearInterval(timer)
  cancelAnimationFrame(progressFrame1)
  cancelAnimationFrame(progressFrame2)
  window.removeEventListener('fusion:purchase-fulfilled', load)
  document.removeEventListener('visibilitychange', visible)
})
</script>
<style scoped>
.bypass-placeholder {
  min-height: 120px;
  border-radius: 12px;
  background: #ffffff05;
}
.bypass-card {
  padding: 22px;
  border: 1px solid var(--m-line, #ffffff14);
  border-radius: 22px;
  background: var(--m-surface, #1b1d22);
  color: var(--m-text, #f0f1f3);
  min-width: 0;
  box-shadow: var(--m-shadow-card);
}
.bypass-heading {
  display: flex;
  align-items: center;
  gap: 7px;
  color: var(--m-muted, #babfc8);
}
.bypass-heading h2 {
  font-size: 14px;
  font-weight: 500;
}
.info-button {
  display: grid;
  place-items: center;
  min-width: 30px;
  min-height: 30px;
  color: var(--m-faint, #9ba1aa);
}
.balance-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px 8px;
}
.bypass-balance {
  display: flex;
  align-items: baseline;
  gap: 7px;
  font-size: clamp(31px, 8vw, 36px);
  letter-spacing: -0.045em;
  font-weight: 640;
  line-height: 1.15;
  margin: 8px 0 0;
}
.bypass-balance > span:last-child:not(.animated-value) {
  font-size: 13px;
  font-weight: 400;
  letter-spacing: 0;
  color: var(--m-muted, #babfc8);
}
.topup-button {
  min-height: 44px;
  padding: 11px 13px;
  border: 1px solid var(--m-line-strong, #ffffff20);
  border-radius: 100px;
  font-size: 12px;
  color: var(--m-link, #b5cee7);
}
.bypass-progress {
  height: 4px;
  margin: 19px 0 12px;
  overflow: hidden;
  border-radius: 8px;
  background: var(--m-surface-2, #25272d);
}
.bypass-progress span {
  display: block;
  height: 100%;
  width: 100%;
  transform-origin: 0 50%;
  background: var(--m-link, #b5cee7);
  border-radius: 8px;
  transition: transform 450ms cubic-bezier(0.18, 0.78, 0.24, 1);
}
.bypass-note {
  font-size: 14px;
  color: var(--m-muted, #babfc8);
  line-height: 1.65;
  margin: 8px 0;
}
.is-compact .bypass-note {
  font-size: 13px;
  margin: 0;
}
.bypass-error {
  font-size: 14px;
  padding: 12px;
  border: 1px solid rgba(212, 142, 154, 0.3);
  border-radius: 12px;
  margin-bottom: 14px;
}
.bypass-packs {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 9px;
  margin: 23px 0;
}
.bypass-packs button {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  min-height: 112px;
  padding: 20px 7px;
  border-radius: 18px;
  border: 1px solid var(--m-line, #ffffff14);
  background: var(--m-highlight, #ffffff07);
  gap: 10px;
}
.bypass-packs button[aria-pressed='true'] {
  border-color: rgba(181, 206, 231, 0.3);
  background: rgba(181, 206, 231, 0.06);
}
.bypass-packs strong {
  font-size: clamp(20px, 6vw, 24px);
  font-weight: 630;
  letter-spacing: -0.035em;
}
.bypass-packs button > span:not(.pack-check) {
  font-size: 13px;
  color: var(--m-muted, #babfc8);
}
.pack-check {
  position: absolute;
  top: 8px;
  right: 8px;
  display: grid;
  place-items: center;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: var(--m-accent-a, #2383ed);
  color: white;
}
.after-balance {
  display: flex;
  align-items: center;
  gap: 15px;
  padding: 18px 16px;
  border: 1px solid var(--m-line, #ffffff14);
  border-radius: 17px;
  background: var(--m-highlight, #ffffff07);
  margin: 22px 0 18px;
}
.after-balance > svg {
  color: var(--m-faint, #9ba1aa);
  flex: none;
}
.after-balance p {
  font-size: 13px;
  color: var(--m-muted, #babfc8);
}
.after-balance strong {
  display: block;
  font-size: 21px;
  font-weight: 630;
  margin-top: 4px;
}
.bypass-callout {
  padding: 16px;
  border-left: 2px solid rgba(181, 206, 231, 0.25);
  border-radius: 0 12px 12px 0;
  background: var(--m-highlight, #ffffff07);
  color: var(--m-muted, #babfc8);
  font-size: 13px;
  line-height: 1.65;
  margin-bottom: 10px;
}
.bypass-summary {
  position: sticky;
  bottom: -23px;
  z-index: 5;
  background: var(--m-surface, #1c222a);
  margin-top: 22px;
  padding-top: 20px;
  border-top: 1px solid var(--m-line, #ffffff14);
}
.total {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  gap: 14px;
  color: var(--m-muted, #babfc8);
  font-size: 14px;
  margin-bottom: 15px;
}
.total strong {
  font-size: 28px;
  color: var(--m-text, #f0f1f3);
  font-weight: 640;
  letter-spacing: -0.035em;
}
.bypass-primary {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  width: 100%;
  min-height: 52px;
  padding: 13px 18px;
  border-radius: 100px;
  background: var(--m-accent-a, #2383ed);
  color: white;
  font-weight: 600;
  font-size: 15px;
  border: 1px solid #ffffff20;
  box-shadow: var(--m-shadow-button);
}
.footer-note {
  font-size: 12px;
  color: var(--m-muted, #babfc8);
  text-align: center;
  margin-top: 11px;
}
.bypass-time {
  font-size: 12px;
  margin-top: 12px;
  color: var(--m-muted, #babfc8);
}
.refresh-traffic {
  color: var(--m-link, #b5cee7);
  min-height: 44px;
  font-size: 13px;
}
button:disabled {
  opacity: 0.45;
  cursor: default;
}
.bypass-doc-link {
  color: inherit;
  text-decoration: underline;
  text-decoration-color: var(--m-lime, #c5dc63);
  text-decoration-thickness: 2px;
  text-underline-offset: 6px;
}
.bypass-about-copy {
  display: grid;
  gap: 13px;
  margin-bottom: 19px;
}
.bypass-about-copy .bypass-doc-link {
  width: fit-content;
  color: var(--m-text, #f0f1f3);
  font-size: 14px;
  font-weight: 700;
  line-height: 1.5;
}
.bypass-about-copy .bypass-note {
  margin: 0;
}
.bypass-about-action {
  margin-bottom: 16px;
}
.bypass-after-caption {
  margin: 0 0 16px;
  color: var(--m-muted, #babfc8);
  font-size: 13px;
  line-height: 1.5;
}
.bypass-after-caption strong {
  margin-left: 4px;
  color: var(--m-text, #f0f1f3);
  font-weight: 650;
}
.bypass-info {
  border-bottom: 0;
}
.bypass-info :deep(.disclosure-body) {
  padding-bottom: 0;
}
.bypass-summary {
  border-top: 0;
  padding-top: 0;
}
@media (max-width: 360px) {
  .bypass-card {
    padding: 18px 15px;
  }
  .bypass-balance {
    font-size: 31px;
    gap: 5px;
  }
  .topup-button {
    padding: 10px 11px;
  }
  .bypass-packs {
    gap: 7px;
  }
}
/* Compact account surface and purchase controls share the same glass material. */
.is-compact {
  background:
    radial-gradient(
        ellipse at 100% 0%,
        var(--m-glow-blue, transparent),
        transparent 65%
      )
      padding-box,
    var(--m-card-fill, linear-gradient(#1b1d22, #1b1d22)) padding-box,
    var(--m-card-edge, linear-gradient(#ffffff14, #ffffff14)) border-box;
  border-color: transparent;
}
.topup-button {
  font-size: 13px;
  background: linear-gradient(
    135deg,
    rgba(148, 196, 244, 0.1),
    rgba(148, 164, 224, 0.04)
  );
  box-shadow: inset 0 1px 0 #ffffff0a;
}
.bypass-progress {
  height: 5px;
  background: rgba(144, 168, 209, 0.09);
  box-shadow: inset 0 1px 2px #0002;
  overflow: visible;
}
.bypass-progress span {
  background: linear-gradient(90deg, #86d6ed, #71abdf);
  box-shadow: 0 0 12px #94bdff35;
}
.bypass-packs button[aria-pressed='true'] {
  border-color: var(--m-lime, #c5dc63);
  background: rgba(197, 220, 99, 0.08);
  box-shadow: inset 0 0 0 1px rgba(197, 220, 99, 0.3);
}
.pack-check {
  border: 1px solid var(--m-line-strong, #60666b);
  background: transparent;
}
.bypass-packs button[aria-pressed='true'] .pack-check {
  border: 5px solid var(--m-lime, #c5dc63);
  background: var(--m-surface, #17191c);
}
.bypass-primary {
  background: var(--m-action-surface, linear-gradient(120deg, #fff, #e4f1ff));
  color: var(--m-action-ink, #172c42);
}
@media (prefers-reduced-transparency: reduce) {
  .is-compact {
    background: var(--m-surface, #1b1d22);
    border-color: var(--m-line-strong, #ffffff20);
    backdrop-filter: none;
    -webkit-backdrop-filter: none;
  }
}
.bypass-usage {
  margin: 4px 0 12px;
  color: var(--m-muted, #babfc8);
  font-size: 13px;
  line-height: 1.5;
}
</style>
