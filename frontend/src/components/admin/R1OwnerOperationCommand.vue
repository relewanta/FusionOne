<template>
  <section
    class="ad-stack owner-command"
    :aria-label="
      panelReview ? 'Сверка VPN с Panel' : 'Форма административного действия'
    "
  >
    <button
      type="button"
      class="owner-command-back ad-button ad-secondary"
      @click="$emit('back')"
    >
      <AdminIcon name="caret-left" :size="18" aria-hidden="true" />
      {{ backLabel }}
    </button>
    <header v-if="panelReview" class="owner-command-heading">
      <h3>Сверка VPN с Panel</h3>
    </header>
    <section
      v-if="panelReview && contextRow"
      class="panel-review"
      aria-label="Состояние операции VPN"
    >
      <strong>{{ contextLabel }}</strong>
      <dl>
        <div>
          <dt>Было</dt>
          <dd>{{ nativeSummary(contextRow.before) }}</dd>
        </div>
        <div>
          <dt>Запрошено</dt>
          <dd>{{ nativeSummary(contextRow.requested) }}</dd>
        </div>
        <div>
          <dt>Сейчас в Panel</dt>
          <dd>{{ nativeSummary(contextRow.current) }}</dd>
        </div>
      </dl>
      <p>
        Эта проверка только прочитает Panel. Если значения совпадут с текущим
        запросом, Fusion сохранит результат сверки. Если они различаются или
        Panel не отвечает, операция останется открытой. Настройки Panel не
        изменяются; подключение VPN и применение на Node этой проверкой не
        подтверждаются.
      </p>
    </section>
    <p v-if="refundDraft" role="note">
      Проверяется только TEST-заказ {{ refundDraft.order_id }} на 1,00 ₽,
      транзакция Platega {{ refundDraft.provider_transaction_id }}. После записи
      локального запроса форма подготовит сверку callback; запрос к Platega на
      возврат не отправляется.
    </p>
    <div v-if="!availableActions.length" class="owner-no-actions" role="status">
      <span class="owner-no-actions-icon" aria-hidden="true">
        <AdminIcon name="info" :size="19" />
      </span>
      <div>
        <strong>Команды сейчас недоступны</strong>
        <p>
          Сервер не передал разрешённых действий для этой учётной записи.
          Поэтому запуск отключён. Когда появятся доступные команды, здесь можно
          будет выбрать действие, заполнить запрошенные поля и отправить его на
          проверку.
        </p>
      </div>
    </div>
    <template v-else>
      <div v-if="data.preview" class="owner-preview-note" role="note">
        <AdminIcon name="info" :size="19" aria-hidden="true" />
        <span
          ><strong>Превью:</strong> отправка будет имитирована, данные не
          изменятся.</span
        >
      </div>
      <form
        ref="commandForm"
        class="owner-command-form"
        @submit.prevent="submit"
      >
        <fieldset
          class="owner-command-fields"
          :disabled="busy || Boolean(held)"
        >
          <div v-if="!contextLocked" class="owner-action-field">
            <div class="owner-field-heading">
              <label for="owner-action-select">Действие</label>
              <AdminTooltip
                v-if="actionHelp"
                label="Что выполнит выбранная команда?"
                >{{ actionHelp }}</AdminTooltip
              >
            </div>
            <select id="owner-action-select" v-model="form.action">
              <option v-if="!form.action" disabled value="">
                Выберите действие
              </option>
              <option
                v-for="action in availableActions"
                :key="action"
                :value="action"
              >
                {{ operationLabels[action] }}
              </option>
            </select>
          </div>
          <div v-else-if="form.action" class="owner-locked-action">
            <strong>{{ operationLabels[form.action] }}</strong>
            <AdminTooltip
              v-if="actionHelp"
              label="Что выполнит выбранная команда?"
              >{{ actionHelp }}</AdminTooltip
            >
          </div>
          <p v-if="form.action === 'retry_paid'" class="owner-action-safety">
            Повторного списания не будет.
          </p>
          <template v-if="form.action === 'sales_change'">
            <p>Изменение применяется ко всем платным покупкам.</p>
            <label
              >Продажи<select v-model="form.mode">
                <option value="paused">Остановить</option>
                <option value="open">
                  Возобновить после проверки готовности
                </option>
              </select></label
            >
          </template>
          <template v-else
            ><label
              v-if="
                !(
                  contextLocked &&
                  ['retry_projection', 'resolve_native_unknown'].includes(
                    form.action,
                  )
                )
              "
              >Пользователь<input
                v-model.trim="form.user_id"
                placeholder="ID или UUID пользователя"
                required
                :readonly="
                  form.action === 'resolve_native_unknown' || contextLocked
                " /></label
            ><input v-else v-model="form.user_id" type="hidden"
          /></template>
          <label v-if="needs('order_id')"
            >Заказ<input
              v-model.trim="form.order_id"
              required
              :readonly="contextLocked"
          /></label>
          <label
            v-if="
              (needs('attempt_id') ||
                form.action === 'resolve_native_unknown') &&
              !(contextLocked && form.action === 'resolve_native_unknown')
            "
            >Попытка<input
              v-model.trim="form.attempt_id"
              required
              :readonly="
                form.action === 'resolve_native_unknown' || contextLocked
              " /></label
          ><input
            v-else-if="form.action === 'resolve_native_unknown'"
            v-model="form.attempt_id"
            type="hidden"
          />
          <label v-if="needs('reference')"
            >Ссылка на доказательство для независимой сверки<input
              v-model.trim="form.reference"
              required
          /></label>
          <label v-if="form.action === 'refund_request'"
            >Запрошенная сумма, копейки<input
              v-model="form.amount_minor"
              inputmode="numeric"
              pattern="[1-9][0-9]*"
              required
          /></label>
          <template v-if="form.action === 'refund_compensate'">
            <p>
              Это отдельное решение о правах по подтверждённому возврату; деньги
              не выплачиваются. Остальные покупки сохраняются. При ожидании
              счётчика повторите ту же команду после сверки.
            </p>
            <label
              >Подтверждённое событие возврата<select
                v-model="form.refund_event_id"
                required
              >
                <option value="">Выберите событие</option>
                <option
                  v-for="event in data.refund_events || []"
                  :key="event.id"
                  :value="event.id"
                >
                  {{ event.id }} · заказ {{ event.order_id }}
                </option>
              </select></label
            >
            <label
              >Неиспользованный объём GB-покупки, байты<input
                v-model="form.unused_bytes"
                inputmode="numeric"
                pattern="(0|[1-9][0-9]*)"
                required
            /></label>
            <p>
              Укажите точный оставшийся объём для частично использованного
              GB-пакета. 0 допустим только для полной компенсации
              неиспользованного источника; использованные периоды требуют
              отдельного разбора.
            </p>
          </template>
          <label v-if="form.action === 'refund_confirm'"
            >Запрос возврата<input v-model.trim="form.request_id" required
          /></label>
          <label v-if="needs('revoke_id')"
            >Исходная команда отзыва<input
              v-model.trim="form.revoke_id"
              required
          /></label>
          <label
            v-if="
              ['retry_projection', 'resolve_native_unknown'].includes(
                form.action,
              ) && !contextLocked
            "
            >Идентификатор доставки VPN<input
              v-model.trim="form.identity_id"
              required
              :readonly="
                form.action === 'resolve_native_unknown' || contextLocked
              " /></label
          ><input
            v-else-if="
              ['retry_projection', 'resolve_native_unknown'].includes(
                form.action,
              )
            "
            v-model="form.identity_id"
            type="hidden"
          />
          <label
            v-if="
              [
                'sales_change',
                'revoke_request',
                'refund_compensate',
                'resolve_native_unknown',
              ].includes(form.action) &&
              !(contextLocked && form.action === 'resolve_native_unknown')
            "
            >Текущая ревизия / поколение<input
              v-model="form.revision"
              inputmode="numeric"
              pattern="[1-9][0-9]*"
              required
              :readonly="form.action === 'resolve_native_unknown'" /></label
          ><input
            v-else-if="form.action === 'resolve_native_unknown'"
            v-model="form.revision"
            type="hidden"
          />
          <template v-if="form.action === 'resolve_native_unknown'"
            ><p class="risk" role="note">
              Будут выполнены два последовательных чтения. Предыдущий запрос на
              изменение повторно не отправляется.
            </p>
            <label
              >Для подтверждения введите: ПОДТВЕРЖДАЮ СВЕРКУ PANEL<input
                v-model.trim="form.confirmation"
                autocomplete="off"
                placeholder="ПОДТВЕРЖДАЮ СВЕРКУ PANEL"
                required /></label
          ></template>
          <div v-if="!panelReview" class="owner-reason-field">
            <div class="owner-field-heading">
              <label for="owner-reason-select">Причина</label>
              <AdminTooltip label="Зачем указывать причину?"
                >Причина сохраняется в журнале действий, чтобы можно было
                понять, почему команда была запущена.</AdminTooltip
              >
            </div>
            <select id="owner-reason-select" v-model="form.reason" required>
              <option
                v-for="option in reasonOptions"
                :key="option.code"
                :value="option.code"
              >
                {{ option.label }}
              </option>
            </select>
          </div>
        </fieldset>
        <p v-if="held && panelReview" role="status">
          Проверка сохранена и может быть безопасно повторена без отправки
          старого изменения.
        </p>
        <details v-if="held && panelReview">
          <summary>Технические сведения</summary>
          <code
            >{{ held.command_id }} · {{ held.action }} ·
            {{ held.user_id }}</code
          >
        </details>
        <div v-else-if="held" class="owner-command-receipt" role="status">
          <AdminIcon name="check-circle" :size="20" aria-hidden="true" />
          <div class="owner-command-receipt-copy">
            <strong>{{
              data.preview
                ? 'Команда подготовлена в превью'
                : 'Команда сохранена'
            }}</strong>
            <p>Её можно безопасно повторить кнопкой ниже.</p>
            <details class="owner-command-receipt-details">
              <summary>
                Номер и данные команды
                <AdminIcon name="caret-down" :size="16" aria-hidden="true" />
              </summary>
              <dl>
                <div>
                  <dt>Действие</dt>
                  <dd>{{ operationLabels[held.action] }}</dd>
                </div>
                <div>
                  <dt>Пользователь</dt>
                  <dd>{{ held.user_id || 'Область продаж' }}</dd>
                </div>
                <div>
                  <dt>Номер команды</dt>
                  <dd>
                    <code>{{ held.command_id }}</code>
                  </dd>
                </div>
              </dl>
            </details>
          </div>
        </div>
        <div class="owner-command-actions">
          <button
            class="ad-button"
            :disabled="busy || !data.actions?.includes(form.action)"
          >
            {{
              data.preview
                ? held
                  ? 'Повторить превью'
                  : 'Проверить в превью'
                : panelReview
                  ? held
                    ? 'Повторить сверку Panel'
                    : 'Проверить ещё раз'
                  : held
                    ? 'Повторить ту же команду'
                    : 'Выполнить действие'
            }}
          </button>
        </div>
      </form>
    </template>
    <div v-if="error" class="owner-result-alert is-error" role="alert">
      <AdminIcon name="alert" :size="19" aria-hidden="true" />
      <div>
        <strong>Не удалось выполнить действие</strong>
        <p>{{ error }}</p>
      </div>
    </div>
    <div
      v-if="outcome"
      class="owner-result-alert"
      :class="data.preview ? 'is-preview' : 'is-success'"
      role="status"
    >
      <AdminIcon
        :name="data.preview ? 'info' : 'check-circle'"
        :size="19"
        aria-hidden="true"
      />
      <div>
        <strong>{{
          data.preview ? 'Предпросмотр завершён' : 'Результат действия'
        }}</strong>
        <p>{{ outcome }}</p>
      </div>
    </div>
    <template v-if="data.conditions">
      <h3>Коррекция дней по источнику</h3>
      <form @submit.prevent="preview">
        <fieldset :disabled="busy || Boolean(correction)">
          <label
            >Интервал<select v-model="source">
              <option v-for="p in sourcePeriods" :key="p.id" :value="p.id">
                {{ p.id }} · {{ p.source_kind }} · {{ p.start }} — {{ p.end }}
              </option>
            </select></label
          >
          <label
            >Изменение дней<input
              v-model="days"
              type="number"
              min="-3650"
              max="-1"
              required
          /></label>
          <label
            >Причина коррекции<select v-model="sourceReason" required>
              <option value="verified_source_boundary_correction">
                Проверенная коррекция границы периода
              </option>
              <option value="owner_approved_day_adjustment">
                Утверждённая владельцем корректировка дней
              </option>
            </select></label
          >
        </fieldset>
        <button class="ad-button" :disabled="busy || Boolean(correction)">
          Предпросмотр
        </button>
        <button
          type="button"
          class="ad-button"
          :disabled="busy"
          @click="correction = null"
        >
          Новый предпросмотр
        </button>
      </form>
      <template v-if="correction"
        ><p role="status">
          Окончание выбранного источника после коррекции:
          {{ correction.new_end }}. Изменение ещё не применено.
        </p>
        <button class="ad-button" :disabled="busy" @click="apply">
          Применить этот предпросмотр
        </button></template
      >
    </template>
  </section>
</template>
<script setup>
import { reactive, ref, computed, watch, nextTick } from 'vue'
import api from '@/api'
import AdminIcon from './shared/AdminIcon.vue'
import AdminTooltip from './shared/AdminTooltip.vue'
import {
  operationPayload,
  operationLabels,
  correctionPayload,
  t072RefundPrefill,
  t072RefundConfirmPrefill,
  minorMoney,
} from './ownerOperationsModel.mjs'
const props = defineProps({
    data: { type: Object, required: true },
    backLabel: { type: String, default: 'К списку задач' },
  }),
  emit = defineEmits(['reload', 'back', 'accepted'])
const commandForm = ref(null)
const form = reactive({
  action: props.data.actions?.[0] || '',
  user_id: props.data.user_id || '',
  order_id: props.data.order_id || '',
  attempt_id: props.data.attempt_id || '',
  reference: props.data.reference || '',
  amount_minor: props.data.amount_minor || '',
  refund_event_id: '',
  unused_bytes: '0',
  request_id: props.data.request_id || '',
  revoke_id: '',
  identity_id: props.data.identity_id || '',
  revision: props.data.conditions?.revision || '',
  confirmation: '',
  scope: props.data.scope || 'all',
  mode: 'paused',
  reason: '',
})
const held = ref(null),
  busy = ref(false),
  error = ref(''),
  outcome = ref(''),
  correction = ref(null),
  source = ref(''),
  days = ref('-1'),
  sourceReason = ref('verified_source_boundary_correction'),
  refundDraft = ref(null)
const contextLocked = ref(false),
  contextLabel = ref(''),
  contextRow = ref(null)
const panelReview = computed(
  () => contextLocked.value && form.action === 'resolve_native_unknown',
)
const reasonMap = {
  retry_paid: [['owner_paid_retry', 'Повтор выдачи оплаченного заказа']],
  retry_projection: [['retry_delivery', 'Повтор доставки VPN']],
  resolve_native_unknown: [
    ['t092_panel_observation', 'Сверка текущего состояния Panel (T-092)'],
  ],
  resolve_invoice: [['verified_provider_invoice', 'У провайдера найден счёт']],
  resolve_no_charge: [
    ['verified_no_charge', 'Провайдер подтвердил отсутствие списания'],
  ],
  refund_request: [
    ['owner_refund_request', 'Запрос возврата владельца'],
    ['t072_paid_test_refund', 'Проверка тестового возврата'],
  ],
  refund_confirm: [
    ['owner_refund_confirmation', 'Сверка подтверждения возврата'],
  ],
  refund_compensate: [
    [
      'confirmed_refund_rights_review',
      'Проверка прав после подтверждённого возврата',
    ],
  ],
  sales_change: [
    ['owner_pause', 'Приостановка владельцем'],
    ['owner_resume', 'Возобновление продаж владельцем'],
  ],
  revoke_request: [
    ['leaked_credentials', 'Утечка конфигурации'],
    ['owner_security_review', 'Проверка безопасности владельцем'],
  ],
  revoke_retire: [['retire_terminal', 'Подтверждение отзыва']],
  revoke_reissue: [['reissue_after_retirement', 'Перевыпуск после отзыва']],
  revoke_case: [['check_pending', 'Проверка незавершённого отзыва']],
  revoke_counter: [['verify_counter', 'Сверка счётчика перевыпуска']],
}
const reasonOptions = computed(() =>
  (reasonMap[form.action] || [['owner_review', 'Проверка владельца']]).map(
    ([code, label]) => ({ code, label }),
  ),
)
const availableActions = computed(() =>
  Array.isArray(props.data.actions) ? props.data.actions : [],
)
const actionHelp = computed(() => {
  const descriptions = {
    retry_paid:
      'Повторно запустит выдачу уже оплаченного заказа. Новое списание не создаётся.',
    retry_projection:
      'Повторит доставку VPN-настроек. Сумма и состояние оплаты не меняются.',
    refund_request:
      'Зарегистрирует запрос для последующей сверки. Деньги провайдеру не отправляются.',
    refund_confirm:
      'Сверит подтверждение возврата с данными провайдера; сама команда деньги не переводит.',
    resolve_native_unknown:
      'Только прочитает текущее состояние Panel. Команда изменения не отправляется.',
  }
  return (
    descriptions[form.action] ||
    (form.action
      ? 'Подготовит защищённую команду. Проверьте указанные идентификаторы перед отправкой.'
      : '')
  )
})
const sourcePeriods = computed(() =>
  [
    props.data.conditions?.current,
    props.data.conditions?.next,
    props.data.conditions?.next_paid,
  ].filter((p, i, a) => p && a.findIndex((q) => q?.id === p.id) === i),
)
watch(
  reasonOptions,
  (options) => {
    if (!options.some((option) => option.code === form.reason))
      form.reason = options[0]?.code || ''
  },
  { immediate: true },
)
watch(
  () => props.data.user_id,
  () => {
    if (!held.value) {
      form.user_id = props.data.user_id || ''
      form.revision = props.data.conditions?.revision || ''
    }
    correction.value = null
    source.value = ''
  },
)
function needs(k) {
  const a = form.action
  return {
    order_id: [
      'retry_paid',
      'resolve_invoice',
      'resolve_no_charge',
      'refund_request',
      'refund_confirm',
      'refund_compensate',
    ],
    attempt_id: [
      'resolve_invoice',
      'resolve_no_charge',
      'refund_request',
      'refund_confirm',
    ],
    reference: [
      'resolve_invoice',
      'resolve_no_charge',
      'refund_request',
      'refund_confirm',
      'revoke_counter',
    ],
    revoke_id: [
      'revoke_retire',
      'revoke_reissue',
      'revoke_case',
      'revoke_counter',
    ],
  }[k]?.includes(a)
}
function nativeSummary(value) {
  if (!value) return 'данные не получены'
  const parts = []
  if (value.enabled === true || value.status === 'ACTIVE')
    parts.push('доступ включён')
  else if (value.enabled === false || value.status === 'DISABLED')
    parts.push('доступ выключен')
  if (value.devices != null)
    parts.push(
      `${value.devices} ${plural(value.devices, 'устройство', 'устройства', 'устройств')}`,
    )
  if (value.expiry)
    parts.push(`до ${new Date(value.expiry).toLocaleDateString('ru-RU')}`)
  if (value.traffic_limit_bytes != null)
    parts.push(
      `${(Number(value.traffic_limit_bytes) / 1024 ** 3).toLocaleString('ru-RU', { maximumFractionDigits: 1 })} ГБ`,
    )
  if (value.squad_count != null && value.squad_count > 0)
    parts.push(
      `${value.squad_count} ${plural(value.squad_count, 'группа', 'группы', 'групп')}`,
    )
  return parts.length ? parts.join(' · ') : 'параметры не заданы'
}
function plural(n, one, few, many) {
  const x = Math.abs(Number(n)) % 100,
    y = x % 10
  return x > 10 && x < 20 ? many : y > 1 && y < 5 ? few : y === 1 ? one : many
}
function salesRevision() {
  form.revision = String(
    props.data.sales.find((p) => p.Scope === form.scope)?.Revision || '',
  )
}
function focusForm() {
  nextTick(() => {
    commandForm.value?.scrollIntoView({ behavior: 'smooth', block: 'center' })
    commandForm.value
      ?.querySelector('select, input:not([type="hidden"])')
      ?.focus({ preventScroll: true })
  })
}
function clearContext() {
  contextLocked.value = false
  contextLabel.value = ''
  contextRow.value = null
}
function prepareNativeResolution(p) {
  form.action = 'resolve_native_unknown'
  Object.assign(form, {
    user_id: p.user_id,
    identity_id: p.identity_id,
    attempt_id: p.attempt_id,
    revision: String(p.desired_generation),
    confirmation: '',
    reason: 't092_panel_observation',
  })
  contextLocked.value = true
  contextLabel.value = p.operation_title || 'Обновление VPN-доступа'
  contextRow.value = p
  held.value = null
  error.value = ''
  outcome.value =
    'Проверка подготовлена. Она только прочитает Panel и не изменит настройки.'
  focusForm()
  return true
}
function prepareContextAction(action, p) {
  if (!props.data.actions?.includes(action)) return false
  form.action = action
  Object.assign(form, {
    user_id: p.user_id || '',
    order_id: p.id || '',
    attempt_id: p.attempt_id || '',
    identity_id: p.identity_id || '',
    revision: String(p.desired_generation || ''),
    reason: (reasonMap[action] || [['owner_review']])[0][0],
  })
  contextLocked.value = true
  contextLabel.value =
    action === 'retry_projection'
      ? `VPN-доставка ${p.mode}, ${p.phase}`
      : `${p.kind || 'операция'} · ${p.state || ''}`
  held.value = null
  error.value = ''
  outcome.value = ''
  focusForm()
  return true
}
function prepareRevokeAction(row) {
  if (!props.data.actions?.includes('revoke_case')) return false
  form.action = 'revoke_case'
  Object.assign(form, {
    user_id: row.user_id || '',
    revoke_id: row.command_id || '',
    revision: String(row.revision || props.data.conditions?.revision || ''),
    reason: 'check_pending',
  })
  contextLocked.value = true
  contextLabel.value = `отзыв VPN-доступа пользователя ${row.user_id || '—'}`
  held.value = null
  error.value = ''
  outcome.value =
    'Проверка подготовлена; команда не будет повторно отправлена до вашего подтверждения.'
  focusForm()
  return true
}
function preparePaymentReview(p) {
  const action = props.data.actions?.includes('resolve_invoice')
    ? 'resolve_invoice'
    : props.data.actions?.includes('resolve_no_charge')
      ? 'resolve_no_charge'
      : ''
  if (!action) return false
  form.action = action
  Object.assign(form, {
    user_id: p.user_id,
    order_id: p.id,
    attempt_id: p.attempt_id || '',
    reference: '',
    reason: (reasonMap[action] || [])[0]?.[0] || 'owner_review',
  })
  contextLocked.value = true
  contextLabel.value = `${p.kind || 'покупка'} · ${p.state || 'состояние требует сверки'}`
  held.value = null
  error.value = ''
  outcome.value =
    'Сверка подготовлена. Выберите основание только после проверки у провайдера и укажите ссылку на фактическое подтверждение.'
  focusForm()
  return true
}
function prepareRefundConfirmation(row) {
  if (!props.data.actions?.includes('refund_confirm') || !row?.attempt_id)
    return false
  form.action = 'refund_confirm'
  Object.assign(form, {
    user_id: row.user_id,
    order_id: row.order_id,
    attempt_id: row.attempt_id,
    request_id: row.id,
    reference: '',
    reason: 'owner_refund_confirmation',
  })
  contextLocked.value = true
  contextLabel.value = `Возврат ${minorMoney(row.amount_minor)} ₽ · ${row.state === 'unknown' ? 'требует сверки' : 'ожидает подтверждения'}`
  held.value = null
  error.value = ''
  outcome.value =
    'Форма подготовлена; запрос возврата к провайдеру не отправлялся.'
  focusForm()
  return true
}
function prepareSalesChange(policy) {
  if (!props.data.actions?.includes('sales_change')) return false
  form.action = 'sales_change'
  form.scope = policy.Scope
  form.mode = policy.Mode === 'open' ? 'paused' : 'open'
  salesRevision()
  form.reason = form.mode === 'open' ? 'owner_resume' : 'owner_pause'
  contextLocked.value = true
  contextLabel.value = `${scopeLabel(policy.Scope)} · сейчас ${policy.Mode === 'open' ? 'открыты' : 'приостановлены'}`
  held.value = null
  error.value = ''
  outcome.value =
    'Изменение подготовлено; применится только после отдельного нажатия «Выполнить действие».'
  focusForm()
  return true
}
function scopeLabel(value) {
  return (
    {
      all: 'Все продукты',
      ordinary_period: 'Подписки',
      device_extension: 'Дополнительные устройства',
      bypass_pack: 'Bypass',
    }[value] || 'Другой продукт'
  )
}
watch(
  () => form.action,
  (a) => {
    if (a === 'sales_change') salesRevision()
    const options = reasonMap[a] || [['owner_review']]
    if (!options.some(([code]) => code === form.reason))
      form.reason = options[0][0]
  },
)
function applyRefundPrefill() {
  if (refundDraft.value || typeof window === 'undefined') return
  if (new URLSearchParams(window.location.search).get('t072_refund') !== '1')
    return
  const draft = t072RefundPrefill(window.location.search, props.data)
  if (!draft) {
    error.value =
      'Предзаполненный TEST-возврат не совпадает с текущей записью; действие не подготовлено'
    return
  }
  refundDraft.value = draft
  form.action = 'refund_request'
  Object.assign(form, {
    user_id: draft.user_id,
    order_id: draft.order_id,
    attempt_id: draft.attempt_id,
    reference: draft.request_reference,
    amount_minor: draft.amount_minor,
    reason: draft.reason,
  })
  outcome.value =
    'Проверьте сумму 1,00 ₽ и зарегистрируйте локальный запрос владельца.'
}
watch(() => props.data, applyRefundPrefill, { immediate: true })
function clearRefundLink() {
  if (typeof window === 'undefined') return
  const url = new URL(window.location.href)
  for (const key of [
    't072_refund',
    't072_user',
    't072_order',
    't072_attempt',
    't072_callback',
    't072_transaction',
  ])
    url.searchParams.delete(key)
  window.history.replaceState(window.history.state, '', url)
}
async function submit() {
  if (busy.value || !availableActions.value.includes(form.action)) return
  busy.value = true
  error.value = ''
  let submitted
  try {
    if (!held.value)
      held.value = operationPayload(
        form,
        props.data.actions,
        crypto.randomUUID(),
      )
    submitted = held.value
    const { data } = await api.post('/admin/operations', submitted)
    if (data.preview) {
      outcome.value = `Команда «${operationLabels[submitted.action]}» прошла бы обработку. Данные не изменены.`
    } else if (data.stock_resolution) {
      const r = data.stock_resolution
      outcome.value =
        Number(r.applied_generation) === Number(r.desired_generation)
          ? 'Panel совпадает с актуальным запросом. Результат сверки сохранён; применение на Node не подтверждалось.'
          : 'Panel подтвердила более раннее состояние. Актуальные настройки ещё ожидают применения; повторный запрос не отправлялся.'
    } else {
      outcome.value = panelReview.value
        ? 'Проверка отправлена.'
        : `Действие принято: ${data.state || 'выполнено'}.`
    }
    if (submitted.action === 'refund_request' && refundDraft.value) {
      const next = t072RefundConfirmPrefill(
        refundDraft.value,
        submitted.command_id,
      )
      if (!next)
        throw Error('Не удалось подготовить безопасную сверку возврата')
      held.value = null
      form.action = next.action
      Object.assign(form, next)
      form.amount_minor = ''
      clearRefundLink()
      outcome.value =
        'Локальный запрос зарегистрирован. Проверьте callback и подтвердите сверку возврата; повторного запроса в Platega не будет'
      emit('reload', submitted.user_id)
      return
    }
    if (submitted.action === 'refund_confirm' && refundDraft.value)
      refundDraft.value = null
    if (data.state === 'rights_committed')
      outcome.value +=
        ' · Корректировка прав сохранена; доставка VPN может ожидать. Деньги не выплачивались'
    if (data.case)
      outcome.value += ` · VPN ожидает: ${data.case.native_pending ? 'да' : 'нет'} · счётчик ожидает: ${data.case.counter_pending ? 'да' : 'нет'}`
    if (!data.preview) emit('reload', submitted.user_id || '')
    emit('accepted', {
      action: submitted.action,
      state: data.state || 'requested',
      order_id: submitted.order_id || '',
      preview: data.preview === true,
    })
    emit('back')
  } catch (e) {
    error.value = e.message || 'Действие не завершено'
    if (
      submitted?.action === 'resolve_native_unknown' &&
      ['panel_observation_unavailable', 'panel_state_conflict'].includes(e.code)
    ) {
      // The read-only observation command was audited but did not change
      // Panel. Release its client command id and refresh the durable queue.
      held.value = null
      emit('reload', submitted.user_id || '')
    }
  } finally {
    busy.value = false
  }
}
async function preview() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const payload = correctionPayload(
      props.data.user_id,
      props.data.conditions.revision,
      source.value,
      days.value,
      crypto.randomUUID(),
      sourceReason.value,
    )
    const { data } = await api.post('/admin/add_days', {
      ...payload,
      preview_only: true,
    })
    if (props.data.user_id === payload.user_id)
      correction.value = { ...data, payload }
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = false
  }
}
async function apply() {
  if (busy.value || !correction.value) return
  busy.value = true
  error.value = ''
  try {
    await api.post('/admin/add_days', {
      ...correction.value.payload,
      preview_id: correction.value.preview_id,
    })
    outcome.value =
      'Коррекция источника применена; доставка VPN может ожидать подтверждения'
    correction.value = null
    emit('reload', props.data.user_id)
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = false
  }
}
defineExpose({
  prepareNativeResolution,
  prepareContextAction,
  preparePaymentReview,
  prepareRefundConfirmation,
  prepareSalesChange,
  prepareRevokeAction,
})
</script>
<style scoped>
.owner-command {
  gap: 15px;
  padding-top: 18px;
  border-top: 1px solid var(--admin-kit-line-soft);
}
.owner-command-back {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  justify-self: start;
  min-height: 40px;
}
.owner-command-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.owner-command-heading h3 {
  margin: 0;
}
.owner-preview-note {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0;
  padding: 12px 14px;
  border: 1px solid
    color-mix(in srgb, var(--admin-kit-accent) 30%, var(--admin-kit-line));
  border-radius: var(--admin-kit-radius-md);
  color: var(--admin-kit-text);
  background: color-mix(
    in srgb,
    var(--admin-kit-accent) 8%,
    var(--admin-kit-card)
  );
  font-size: 13px;
}
.owner-preview-note > :deep(svg) {
  flex: none;
  margin-top: 1px;
  color: var(--admin-kit-accent);
}
.owner-preview-note strong {
  color: var(--admin-kit-text);
}
.owner-command-receipt strong,
.owner-result-alert strong {
  display: block;
  margin-bottom: 3px;
  color: var(--admin-kit-text);
  font-size: 13px;
}
.owner-command-receipt p,
.owner-result-alert p {
  margin: 0;
  color: var(--admin-kit-muted);
  line-height: 1.5;
}
.owner-no-actions {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 15px;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-lg);
  background: rgba(255, 255, 255, 0.025);
}
.owner-no-actions-icon {
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  flex: none;
  border: 1px solid var(--admin-kit-line);
  border-radius: 11px;
  color: var(--admin-kit-accent);
  background: var(--admin-kit-raised);
}
.owner-no-actions strong {
  display: block;
  margin: 1px 0 4px;
}
.owner-no-actions p {
  margin: 0;
  color: var(--admin-kit-muted);
}
.owner-command-receipt,
.owner-result-alert {
  display: flex;
  align-items: flex-start;
  gap: 11px;
  padding: 13px 14px;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-md);
  background: var(--admin-kit-raised);
}
.owner-command-receipt > :deep(svg),
.owner-result-alert > :deep(svg) {
  flex: none;
  margin-top: 1px;
  color: var(--admin-kit-accent);
}
.owner-command-receipt-copy {
  min-width: 0;
  flex: 1;
}
.owner-command-receipt dl {
  display: grid;
  gap: 6px;
  margin: 9px 0;
}
.owner-command-receipt dl > div {
  display: grid;
  grid-template-columns: 110px minmax(0, 1fr);
  gap: 10px;
}
.owner-command-receipt dt {
  color: var(--admin-kit-muted);
  font-size: 12px;
}
.owner-command-receipt dd {
  min-width: 0;
  margin: 0;
  color: var(--admin-kit-text);
  font-size: 12px;
  overflow-wrap: anywhere;
}
.owner-command-receipt code {
  color: inherit;
  font-size: 11px;
  overflow-wrap: anywhere;
}
.owner-command-receipt-details {
  margin-top: 7px;
}
.owner-command-receipt-details summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  min-height: 38px;
  color: var(--admin-kit-muted);
  cursor: pointer;
  list-style: none;
}
.owner-command-receipt-details summary::-webkit-details-marker {
  display: none;
}
.owner-command-receipt-details summary::marker {
  content: '';
}
.owner-command-receipt-details summary :deep(svg) {
  flex: none;
  transition: transform 160ms ease;
}
.owner-command-receipt-details[open] summary :deep(svg) {
  transform: rotate(180deg);
}
.owner-action-field > span,
.owner-reason-label {
  display: flex;
  align-items: center;
  gap: 5px;
}
.owner-action-field {
  grid-column: 1 / -1;
}
.owner-action-safety {
  grid-column: 1 / -1;
  margin: -8px 0 0;
  color: var(--admin-kit-muted);
  font-size: 12px;
}
.owner-locked-action {
  display: flex;
  align-items: flex-start;
  flex-wrap: nowrap;
  gap: 7px;
  grid-column: 1 / -1;
  color: var(--admin-kit-text);
}
.owner-locked-action > strong {
  min-width: 0;
  overflow-wrap: anywhere;
}
.owner-locked-action > :deep(.ad-tooltip-anchor) {
  flex: none;
}
.owner-locked-action > small {
  flex-basis: 100%;
  color: var(--admin-kit-muted);
  font-size: 12px;
}
.owner-result-alert.is-preview {
  border-color: color-mix(
    in srgb,
    var(--admin-kit-accent) 35%,
    var(--admin-kit-line)
  );
  background: color-mix(
    in srgb,
    var(--admin-kit-accent) 8%,
    var(--admin-kit-card)
  );
}
.owner-result-alert.is-success > :deep(svg) {
  color: #72c89a;
}
.owner-result-alert.is-error {
  border-color: color-mix(in srgb, #d76b72 42%, var(--admin-kit-line));
  background: color-mix(in srgb, #d76b72 9%, var(--admin-kit-card));
}
.owner-result-alert.is-error > :deep(svg) {
  color: #e58b91;
}
.owner-command-form {
  gap: 16px;
  padding: 0;
  border: 0;
  border-radius: 0;
  background: transparent;
}
.owner-command-fields {
  gap: 14px 12px;
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.owner-command-fields label {
  gap: 7px;
  color: var(--admin-kit-muted);
  font-size: 13px;
  font-weight: 550;
}
.owner-action-field,
.owner-reason-field {
  display: grid;
  gap: 7px;
  min-width: 0;
  color: var(--admin-kit-muted);
  font-size: 13px;
  font-weight: 550;
}
.owner-action-field {
  grid-column: 1 / -1;
}
.owner-field-heading {
  display: flex;
  align-items: center;
  gap: 5px;
  min-height: 24px;
}
.owner-field-heading label {
  display: block;
}
.owner-reason-field {
  grid-column: auto;
}
.owner-command-fields input,
.owner-command-fields select {
  min-height: var(--admin-kit-control-height);
  padding: 10px 12px;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-md);
  color: var(--admin-kit-text);
  background: var(--admin-kit-field);
  font: inherit;
  font-size: 14px;
}
.owner-command-fields input:focus-visible,
.owner-command-fields select:focus-visible {
  outline: 2px solid var(--admin-kit-accent);
  outline-offset: 2px;
}
.owner-command-fields
  > :is(.risk, p, .owner-action-field, .owner-locked-action) {
  grid-column: 1 / -1;
}
.owner-command-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}
.owner-command-actions button {
  min-width: min(100%, 190px);
}
form,
fieldset {
  display: grid;
  gap: 10px;
}
fieldset {
  border: 0;
  padding: 0;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
}
label {
  display: grid;
  gap: 6px;
}
input,
select {
  width: 100%;
  min-width: 0;
  padding: 10px;
  background: var(--ad-bg, #182231);
  color: inherit;
  border: 1px solid #ffffff30;
  border-radius: 8px;
}
button {
  justify-self: start;
}
p {
  overflow-wrap: anywhere;
}
.panel-review {
  display: grid;
  gap: 12px;
  padding: 14px 16px;
  border: 1px solid var(--ad-border, #ffffff24);
  border-radius: 12px;
  background: var(--ad-surface, #ffffff06);
}
.panel-review dl {
  display: grid;
  gap: 8px;
  margin: 0;
}
.panel-review dl > div {
  display: grid;
  grid-template-columns: minmax(86px, 0.35fr) minmax(0, 1fr);
  gap: 10px;
}
.panel-review dt {
  color: var(--ad-muted);
}
.panel-review dd {
  margin: 0;
  overflow-wrap: anywhere;
}
.panel-review p {
  margin: 0;
  color: var(--ad-muted);
}
@media (max-width: 520px) {
  .owner-command-fields {
    grid-template-columns: minmax(0, 1fr);
  }
  .owner-command-actions {
    display: grid;
    grid-template-columns: 1fr;
  }
  .owner-command-actions button {
    width: 100%;
  }
  .panel-review dl > div {
    grid-template-columns: 1fr;
    gap: 2px;
  }
}
</style>
