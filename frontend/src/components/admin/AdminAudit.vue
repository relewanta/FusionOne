<template>
  <AdminPage title="Журнал действий" eyebrow="УПРАВЛЕНИЕ" description="История изменений и решений владельца.">
    <template #actions>
      <button class="ad-button ad-secondary" :disabled="loading" @click="refresh">Обновить</button>
    </template>

    <AdminState v-if="error && !rows.length" error title="Журнал недоступен" :description="error" retry @retry="refresh" />
    <AdminState v-else-if="loading && !rows.length" loading title="Загружаем журнал…" />
    <template v-else>
      <details class="filter-disclosure">
        <summary>Поиск и фильтры</summary>
        <form class="filters" @submit.prevent>
          <label class="search">Поиск<input v-model.trim="search" type="search" placeholder="Событие, описание, объект или код" /></label>
          <label>Событие<select v-model="action"><option value="">Все события</option><option v-for="item in actionOptions" :key="item.value" :value="item.value">{{ item.label }}</option></select></label>
          <label>С даты<input v-model="fromDate" type="date" /></label>
          <label>По дату<input v-model="toDate" type="date" /></label>
          <label>Инициатор<input v-model.trim="actorFilter" placeholder="Владелец или администратор" /></label>
          <label>Затронутый пользователь / объект<input v-model.trim="subjectFilter" placeholder="Email, UUID, заказ…" /></label>
          <button class="ad-button ad-secondary clear" type="button" @click="clearFilters">Сбросить фильтры</button>
        </form>
      </details>
      <p v-if="error" role="alert">Не удалось загрузить следующую страницу: {{ error }}</p>
      <AdminState v-if="!filteredRows.length" title="События не найдены" :description="rows.length ? 'Измените фильтры или загрузите следующую страницу.' : 'После административного действия здесь появится запись.'" icon="clock" />
      <div v-else class="timeline" aria-label="Хронология действий">
        <section v-for="group in groupedRows" :key="group.key" class="day-group">
          <h2>{{ group.label }}</h2>
          <ol>
            <li v-for="row in group.rows" :key="row.id" class="event">
              <span class="event-mark" aria-hidden="true"></span>
              <div class="event-main">
                <div class="event-heading"><strong>{{ actionLabel(row.action) }}</strong><time :datetime="row.occurred_at">{{ timeLabel(row.occurred_at) }}</time></div>
                <p>{{ actorLabel(row.actor) }}<span v-if="targetLabel(row)"> · {{ targetLabel(row) }}</span><span v-if="resultLabel(row)"> · {{ resultLabel(row) }}</span></p>
                <details class="event-details">
                  <summary>
                    <span>Подробности события</span>
                    <span class="event-details-hint">Основание, инициатор и изменения</span>
                  </summary>
                  <div class="event-details-content">
                    <dl class="event-meta-grid">
                      <div class="event-meta-item"><dt>Основание</dt><dd>{{ reasonLabel(row.reason) }}</dd></div>
                      <div class="event-meta-item"><dt>Тип события</dt><dd><span>{{ actionLabel(row.action) }}</span><code>{{ row.action }}</code></dd></div>
                      <div class="event-meta-item"><dt>Инициатор</dt><dd><span>{{ actorLabel(row.actor) }}</span><code>{{ row.actor }}</code></dd></div>
                      <div v-if="row.id" class="event-meta-item"><dt>Номер записи</dt><dd><code>{{ row.id }}</code></dd></div>
                      <div v-if="subjectIDs(row).length" class="event-meta-item event-meta-item-wide"><dt>Идентификаторы объекта</dt><dd><code v-for="id in subjectIDs(row)" :key="id">{{ id }}</code></dd></div>
                    </dl>
                    <section class="event-diff" aria-label="Безопасные изменения">
                      <header><h3>Безопасные изменения</h3><span>JSON</span></header>
                      <pre><code>{{ prettyDiff(row.safe_diff) }}</code></pre>
                    </section>
                  </div>
                </details>
              </div>
            </li>
          </ol>
        </section>
      </div>
      <footer v-if="next || loading" class="ad-pagination">
        <button class="ad-button ad-secondary" :disabled="loading || !next" @click="loadMore">{{ loading ? 'Загружаем…' : 'Загрузить ещё 50' }}</button>
      </footer>
    </template>
  </AdminPage>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { adminSettingsApi } from '@/api'
import AdminPage from './shared/AdminPage.vue'
import AdminState from './shared/AdminState.vue'

const rows = ref([]), loading = ref(false), error = ref(''), next = ref('')
const search = ref(''), action = ref(''), fromDate = ref(''), toDate = ref(''), actorFilter = ref(''), subjectFilter = ref('')
const knownActions = {
  owner_operation_requested: 'Запрошено действие владельца', owner_operation_completed: 'Действие владельца выполнено',
  benefit_rule: 'Изменено правило бонуса', bypass_config_update: 'Изменена конфигурация Bypass', bypass_package_update: 'Изменён пакет Bypass',
  device_registered_via: 'Устройство добавлено через приложение', legal_published: 'Юридические документы опубликованы',
  maintenance_hold_released: 'Защитная остановка обслуживания снята', owner_source_granted: 'Доступ предоставлен владельцем',
  paid_consent_initialized: 'Подготовлено согласие на платную услугу', promocode_create: 'Промокод создан',
  support_template_created: 'Шаблон поддержки создан', support_template_deleted: 'Шаблон поддержки удалён',
  tariff_product_policy_initialize: 'Подготовлено правило тарифа', test_operator_period_created: 'Создан тестовый период оператора',
  tariff_create: 'Тариф создан', tariff_update: 'Тариф изменён', tariff_delete: 'Тариф удалён', catalog_published: 'Каталог опубликован',
  sales_create_admitted: 'Покупка принята в обработку', sales_recovery_hold: 'Продажи приостановлены для восстановления',
  refund_observed: 'Возврат подтверждён', refund_request: 'Запрошен возврат', refund_benefit_applied: 'Права после возврата обновлены',
  inbound_drift: 'Обнаружено изменение состава групп', credential_revoke_requested: 'Запрошен отзыв доступа',
  credential_retired: 'Доступ отозван', credential_reissue_planned: 'Подготовлен перевыпуск доступа', credential_reissue_staged: 'Перевыпуск доступа подготовлен',
  credential_initial_planned: 'Подготовлена выдача доступа', credential_initial_attempted: 'Выполняется выдача доступа', credential_initial_published: 'Доступ выдан',
  security_emergency_hold: 'Включена защитная блокировка', snapshot_restore_completed: 'Восстановление завершено', owner_mfa_recovery_completed: 'Восстановлена MFA владельца',
  owner_mfa_recovery_issued: 'Подготовлено восстановление MFA', support_closed: 'Обращение закрыто', support_note_created: 'Добавлена внутренняя заметка',
  promo_created: 'Промокод создан', promo_updated: 'Промокод изменён', promo_disabled: 'Промокод отключён',
  device_decrease: 'Изменено число устройств', quota_resolution: 'Сверен лимит трафика', attempt_resolved: 'Сверен результат платежа',
  offline_order_recovered: 'Заказ восстановлен', benefit_configuration: 'Изменены правила доступа', closed_test_fresh_initialized: 'Подготовлена тестовая среда',
  owner_bootstrap: 'Создана учётная запись владельца', owner_create: 'Администратор создан', owner_update: 'Данные администратора изменены', owner_delete: 'Администратор удалён',
  catalog_initialized: 'Каталог подготовлен', sales_policy_changed: 'Изменён режим продаж', snapshot_restore_sales_paused: 'Продажи приостановлены перед восстановлением',
  refund_confirmed: 'Возврат подтверждён', refund_observation: 'Получено подтверждение возврата', refund_benefit_resolution: 'Проверены права после возврата',
  credential_security_pending: 'Доступ ожидает проверки безопасности', security_disable_mfa: 'Отключена MFA', security_enable_mfa: 'Включена MFA',
  security_password: 'Изменён пароль', security_revoke_all: 'Отозваны административные сеансы', security_setup_mfa: 'Настроена MFA', security_replay: 'Повторно применено защитное ограничение',
  mfa_key_rewrapped: 'Обновлено шифрование ключа MFA', owner_mfa_reset: 'Сброшена MFA владельца', owner_source_shortened: 'Сокращён интервал доступа', owner_compensate: 'Выполнена компенсация доступа',
  device_admission: 'Добавлено устройство', device_boundary: 'Изменена граница интервала устройств', device_cap_applied: 'Применён лимит устройств', device_selection_resolution: 'Проверен выбор устройства', device_unbind: 'Устройство отвязано',
  quota_close_requested: 'Запрошено закрытие лимита трафика', quota_open: 'Лимит трафика открыт', quota_reissue: 'Подготовлена повторная выдача лимита',
  promo_redeemed: 'Промокод использован', support_assignment: 'Изменён исполнитель обращения', device_extension: 'Куплено дополнительное устройство',
}
const knownReasons = {
  owner_operation_requested: 'Запрошенное действие владельца', owner_operation_completed: 'Выполненное действие владельца',
  explicit_first_owner: 'Первичная настройка владельца', owner_mfa_recovery_completed: 'Восстановление MFA владельца',
  admin_automation: 'Управление автоматизацией', admin_marketing: 'Управление маркетингом', approved_local_mfa_recovery: 'Одобренное локальное восстановление MFA',
  approved_short_lived_owner_mfa_recovery: 'Одноразовое восстановление MFA владельца', authenticated_device_unbind: 'Подтверждённое отключение устройства',
  authenticated_registry_path: 'Проверка пути регистрации', bounded_initial_attempt: 'Ограниченная выдача доступа', diagnosed_maintenance_hold: 'Проверенная остановка обслуживания',
  disabled_pair_pending_apply: 'Конфигурация ожидает применения', initial_disabled_only: 'Первоначальная настройка с продажами на паузе',
  owner_accepted_snapshot_loss: 'Владелец подтвердил последствия восстановления', owner_approved_commercial_catalog_20261206: 'Утверждён коммерческий каталог',
  owner_approved_test_offer: 'Утверждён тестовый тариф', promo_redemption: 'Использование промокода', staff_support_assignment: 'Назначение обращения сотруднику',
  staff_support_close: 'Закрытие обращения сотрудником', support_internal_note: 'Внутренняя заметка поддержки', owner_source_shortened: 'Изменение срока доступа владельца',
  'owner-approved-kalitka-2026-11-12-2': 'Утверждена редакция документов Kalitka', explicit_t020_test_no_payment: 'Проверка без оплаты',
  r1_test_t080_subscription_2688bf77: 'Тест оплаченной подписки T-080', t080_test_offer_publish_20261206: 'Публикация тестового тарифа T-080',
  t080_test_sale_open_all_20261206: 'Тестовое открытие продаж T-080', t080_test_sale_open_ordinary_period_20261206: 'Тестовое открытие подписок T-080',
  t080_test_sale_pause_all_20261206: 'Тестовая приостановка продаж T-080', t080_test_sale_pause_ordinary_period_20261206: 'Тестовая приостановка подписок T-080',
  t080_test_sales_close_all_20261206: 'Тестовое закрытие продаж T-080', t080_test_sales_close_ordinary_period_20261206: 'Тестовое закрытие подписок T-080',
  t080_test_sales_open_all_20261206: 'Тестовое открытие продаж T-080', t080_test_sales_open_ordinary_20261206: 'Тестовое открытие подписок T-080',
  t080_verified_standard_launch: 'Подтверждение запуска Standard T-080', test_user_disabled_trial_setup_20261205: 'Настройка тестового пользователя',
  t092_panel_observation: 'Сверка текущего состояния Panel по T-092', observed_membership: 'Проверка состава групп', bounded_create: 'Создание заказа в штатных пределах',
  restore_closed: 'Защитная блокировка после восстановления', owner_support_template: 'Управление шаблонами поддержки',
  admin_marketing: 'Изменение настроек рассылки', verified_recovery_binding: 'Проверенное восстановление заказа',
  verified_provider_invoice: 'Провайдер подтвердил счёт', verified_no_charge: 'Провайдер подтвердил отсутствие списания', owner_paid_retry: 'Повтор выдачи оплаченного заказа', retry_delivery: 'Повтор доставки VPN',
  owner_pause: 'Приостановка продаж владельцем', owner_resume: 'Возобновление продаж владельцем', leaked_credentials: 'Утечка конфигурации',
  check_pending: 'Проверка незавершённой операции', retire_terminal: 'Проверка завершённого отзыва',
}
const actionOptions = computed(() => [...new Set(rows.value.map(row => row.action).filter(Boolean))].map(value => ({ value, label: knownActions[value] || 'Административное событие' })).sort((a,b) => a.label.localeCompare(b.label, 'ru')))
const filteredRows = computed(() => rows.value.filter(row => {
  const when = new Date(row.occurred_at)
  if (action.value && row.action !== action.value) return false
  if (fromDate.value && when < new Date(`${fromDate.value}T00:00:00`)) return false
  if (toDate.value && when >= new Date(`${toDate.value}T23:59:59.999`)) return false
  if (actorFilter.value && !`${actorLabel(row.actor)} ${row.actor}`.toLocaleLowerCase().includes(actorFilter.value.toLocaleLowerCase())) return false
  if (subjectFilter.value && !subjectText(row).toLocaleLowerCase().includes(subjectFilter.value.toLocaleLowerCase())) return false
  if (search.value && !`${actionLabel(row.action)} ${actorLabel(row.actor)} ${resultLabel(row)} ${row.reason} ${subjectText(row)} ${safeText(row.safe_diff)}`.toLocaleLowerCase().includes(search.value.toLocaleLowerCase())) return false
  return true
}))
const groupedRows = computed(() => {
  const groups = new Map()
  for (const row of filteredRows.value) {
    const date = new Date(row.occurred_at), key = Number.isNaN(date.getTime()) ? 'unknown' : date.toLocaleDateString('sv-SE')
    if (!groups.has(key)) groups.set(key, { key, label: key === 'unknown' ? 'Дата неизвестна' : date.toLocaleDateString('ru-RU', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' }), rows: [] })
    groups.get(key).rows.push(row)
  }
  return [...groups.values()]
})
function safeText(value) { try { return JSON.stringify(value ?? {}) } catch { return '' } }
function prettyDiff(value) { try { return JSON.stringify(value ?? {}, null, 2) } catch { return 'Подробности недоступны' } }
function subjectText(row) { const diff=row.safe_diff||{};return Object.entries(diff).filter(([key])=>/(user|owner|order|ticket|offer|subject|telegram|email|identity|attempt)/i.test(key)).map(([,value])=>typeof value==='string'?value:safeText(value)).join(' ') }
function actionLabel(value) { return knownActions[value] || 'Административное событие' }
function reasonLabel(value) { return knownReasons[value] || value || 'Основание не указано' }
function actorLabel(value) {
  if (value === 'system' || value?.startsWith('system:') || value === 'checkout' || value === 'inbound_guard' || value === 'counter_authority') return 'Система'
  if (value === 'offline-owner' || value === 'offline-test-owner' || value?.includes('owner')) return 'Владелец'
  if (value?.startsWith('user:')) return 'Пользователь'
  if (value?.startsWith('admin:')) return 'Администратор'
  return 'Служебная операция'
}
function targetLabel(row) {
  const diff = row.safe_diff || {}
  return diff.order_id || diff.OrderID ? 'Заказ' : diff.ticket_id ? 'Обращение' : diff.tariff_id || diff.offer_id || diff.OfferID ? 'Тариф' : diff.package_id ? 'Пакет' : diff.code ? 'Промокод' : diff.command_id || diff.operation_id ? 'Команда' : diff.user_id || diff.owner_id ? 'Пользователь' : ''
}
function resultLabel(row) {
  const diff = row.safe_diff || {}, state = diff.state || diff.result || diff.status
  return state ? `Результат: ${({ fulfilled: 'выполнено', unknown: 'не подтверждён', pending: 'ожидает', paused: 'приостановлено', open: 'открыто', completed: 'завершено', failed: 'не завершено', confirmed: 'подтверждено', rejected: 'отклонено', observed: 'зафиксировано', published: 'опубликовано', enabled: 'включено', disabled: 'выключено' })[state] || 'зафиксировано'}` : ''
}
function subjectIDs(row) { const diff=row.safe_diff||{};return [...new Set(Object.entries(diff).filter(([key,value])=>/(^id$|_id$|ID$)/.test(key)&&typeof value==='string').map(([,value])=>value))] }
function timeLabel(value) { const date = new Date(value); return Number.isNaN(date.getTime()) ? 'Время неизвестно' : date.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit', second: '2-digit' }) }
function clearFilters() { search.value = ''; action.value = ''; fromDate.value = ''; toDate.value = ''; actorFilter.value = ''; subjectFilter.value = '' }
async function fetchPage(before = '', append = false) {
  if (loading.value) return
  loading.value = true; error.value = ''
  try {
    const { data } = await adminSettingsApi.getAudit(before)
    if (!Array.isArray(data?.data) || !(typeof data.next_before === 'string' || typeof data.next_before === 'number')) throw new Error('Сервер вернул неполную страницу журнала.')
    const unique = append ? [...rows.value] : []
    const ids = new Set(unique.map(item => item.id))
    for (const row of data.data) if (!ids.has(row.id)) { unique.push(row); ids.add(row.id) }
    rows.value = unique; next.value = String(data.next_before || '')
  } catch (e) { error.value = e.message || 'Не удалось загрузить журнал' }
  finally { loading.value = false }
}
function refresh() { next.value = ''; fetchPage('', false) }
function loadMore() { if (next.value) fetchPage(next.value, true) }
onMounted(refresh)
</script>

<style scoped>
.filter-disclosure {
  margin: 16px 0;
  border: 1px solid var(--ad-line);
  border-radius: 12px;
  background: var(--ad-surface);
}
.filter-disclosure > summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: 48px;
  padding: 10px 14px;
  cursor: pointer;
  list-style: none;
  font-weight: 600;
}
.filter-disclosure > summary::-webkit-details-marker { display: none; }
.filter-disclosure > summary::after {
  content: "";
  width: 8px;
  height: 8px;
  flex: none;
  border-right: 1.5px solid currentColor;
  border-bottom: 1.5px solid currentColor;
  transform: rotate(45deg) translateY(-2px);
  transition: transform 150ms ease;
}
.filter-disclosure[open] > summary { border-bottom: 1px solid var(--ad-line); }
.filter-disclosure[open] > summary::after { transform: rotate(225deg) translate(-2px, -1px); }
.filter-disclosure > summary:focus-visible { outline: 2px solid var(--ad-accent); outline-offset: 2px; border-radius: 10px; }
.filters { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; margin: 0; padding: 14px; }
.filters label { display: grid; gap: 5px; font-size: 13px; }
.filters input, .filters select { width: 100%; min-width: 0; min-height: 42px; padding: 9px 11px; border: 1px solid var(--ad-line); border-radius: 10px; background: var(--ad-surface); color: inherit; }
.filters .search { grid-column: span 2; }
.clear { align-self: end; min-height: 42px; }
.timeline { max-width: 900px; }
.day-group h2 { margin: 18px 0 8px; padding: 0 0 9px; border-bottom: 1px solid var(--ad-line); color: var(--ad-muted); font-size: 13px; font-weight: 600; text-transform: capitalize; }
.day-group ol { margin: 0; padding: 0; list-style: none; }
.event { display: grid; grid-template-columns: 18px minmax(0, 1fr); gap: 12px; position: relative; padding: 8px 0 18px; }
.event:not(:last-child)::before { content: ""; position: absolute; left: 7px; top: 20px; bottom: -1px; border-left: 1px solid var(--ad-line); }
.event-mark { width: 14px; height: 14px; margin-top: 4px; border: 3px solid var(--ad-accent); border-radius: 50%; background: var(--ad-bg); }
.event-heading { display: flex; justify-content: space-between; gap: 12px; }
.event-heading strong { color: var(--ad-text); line-height: 1.4; }
.event-heading time { flex: none; color: var(--ad-muted); font-size: 12px; white-space: nowrap; }
.event-main > p { margin: 5px 0 0; color: var(--ad-muted); font-size: 13px; }
.event-details { margin-top: 12px; overflow: hidden; border: 1px solid var(--ad-line); border-radius: 12px; background: color-mix(in srgb, var(--ad-surface) 72%, transparent); }
.event-details > summary { display: flex; align-items: center; justify-content: space-between; gap: 12px; min-height: 44px; padding: 9px 12px; cursor: pointer; list-style: none; color: var(--ad-text); font-size: 13px; font-weight: 600; }
.event-details > summary::-webkit-details-marker { display: none; }
.event-details > summary::after { content: ""; width: 7px; height: 7px; flex: none; margin-right: 3px; border-right: 1.5px solid var(--ad-muted); border-bottom: 1.5px solid var(--ad-muted); transform: rotate(45deg) translateY(-2px); transition: transform 150ms ease; }
.event-details[open] > summary { border-bottom: 1px solid var(--ad-line); }
.event-details[open] > summary::after { transform: rotate(225deg) translate(-2px, -1px); }
.event-details > summary:focus-visible { outline: 2px solid var(--ad-accent); outline-offset: -3px; }
.event-details-hint { margin-left: auto; color: var(--ad-muted); font-size: 11px; font-weight: 450; text-align: right; }
.event-details-content { display: grid; gap: 14px; padding: 12px; }
.event-meta-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; margin: 0; }
.event-meta-item { display: grid; align-content: start; gap: 6px; min-width: 0; padding: 10px; border: 1px solid var(--ad-line); border-radius: 10px; background: color-mix(in srgb, var(--ad-bg) 64%, transparent); }
.event-meta-item dt { color: var(--ad-muted); font-size: 11px; font-weight: 600; letter-spacing: .035em; text-transform: uppercase; }
.event-meta-item dd { display: grid; gap: 5px; min-width: 0; margin: 0; color: var(--ad-text); font-size: 13px; line-height: 1.45; overflow-wrap: anywhere; }
.event-meta-item code { width: fit-content; max-width: 100%; margin: 0; padding: 3px 6px; border: 1px solid var(--ad-line); border-radius: 6px; color: var(--ad-muted); font-size: 10px; overflow-wrap: anywhere; }
.event-meta-item-wide { grid-column: 1 / -1; }
.event-diff { min-width: 0; }
.event-diff header { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 7px; }
.event-diff h3 { margin: 0; color: var(--ad-muted); font-size: 12px; font-weight: 600; }
.event-diff header > span { padding: 2px 6px; border: 1px solid var(--ad-line); border-radius: 5px; color: var(--ad-muted); font-size: 9px; letter-spacing: .06em; }
.event-diff pre { max-height: 320px; overflow: auto; margin: 0; padding: 12px; border: 1px solid var(--ad-line); border-radius: 10px; background: color-mix(in srgb, var(--ad-bg) 82%, transparent); white-space: pre-wrap; overflow-wrap: anywhere; }
.event-diff pre code { color: var(--ad-text); font: 11px/1.6 ui-monospace, SFMono-Regular, Menlo, monospace; }
.ad-pagination { display: flex; justify-content: space-between; align-items: center; gap: 12px; padding: 14px 0; }
@media (max-width: 760px) {
  .filters { grid-template-columns: 1fr 1fr; }
  .filters .search, .filters .clear { grid-column: span 2; }
  .event-heading { align-items: flex-start; }
  .ad-pagination { align-items: flex-start; flex-direction: column; }
}
@media (max-width: 400px) {
  .filters { grid-template-columns: 1fr; }
  .filters .search, .filters .clear { grid-column: auto; }
  .event-meta-grid { grid-template-columns: 1fr; }
  .event-meta-item-wide { grid-column: auto; }
  .event-details-hint { display: none; }
}
</style>
