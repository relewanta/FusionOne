<template>
  <AdminPage
    title="Маркетинг"
    eyebrow="ПРОДАЖИ И РОСТ"
    description="Промокоды и сообщения для клиентов. Проверяйте условия акции и аудиторию до запуска."
    ><template #actions
      ><button
        v-if="tab === 'promos'"
        class="ad-button ad-primary"
        @click="openPromo"
      >
        <AdminIcon name="plus" :size="17" />Создать промокод
      </button></template
    >
    <nav class="ad-tabs" aria-label="Инструменты маркетинга">
      <button :aria-pressed="tab === 'promos'" @click="tab = 'promos'">
        Промокоды</button
      ><button :aria-pressed="tab === 'mailing'" @click="openMailings">
        Рассылки
      </button>
    </nav>
    <section v-show="tab === 'promos'" class="ad-stack" aria-label="Промокоды">
      <div class="ad-toolbar">
        <div class="ad-tabs">
          <button
            v-for="f in filters"
            :key="f.id"
            :aria-pressed="filter === f.id"
            @click="selectFilter(f.id)"
          >
            {{ f.label }}
          </button>
        </div>
        <button
          class="ad-icon-button"
          aria-label="Обновить промокоды"
          :disabled="loading"
          @click="loadPromos"
        >
          <AdminIcon name="refresh" :size="18" />
        </button>
      </div>
      <AdminState
        v-if="loadError"
        error
        title="Промокоды недоступны"
        :description="loadError"
        retry
        @retry="loadPromos"
      /><AdminState
        v-else-if="loading && !loaded"
        loading
        title="Загружаем промокоды…"
      />
      <div v-if="loaded && promos.length" class="ad-promo-grid">
        <article
          v-for="promo in promos"
          :key="promo.code"
          class="ad-card ad-stack"
        >
          <div class="ad-between">
            <span class="ad-badge" :class="promo.is_active ? 'positive' : ''">{{
              promo.is_active ? 'Активен' : 'Неактивен'
            }}</span>
            <div class="ad-actions">
              <button
                class="ad-icon-button"
                :aria-label="'Скопировать промокод ' + promo.code"
                @click="copy(promo.code)"
              >
                <AdminIcon
                  :name="copied === promo.code ? 'check' : 'copy'"
                  :size="18"
                /></button
              ><button
                v-if="promo.is_active"
                class="ad-icon-button"
                :aria-label="'Отключить промокод ' + promo.code"
                @click="requestDisable(promo)"
              >
                <AdminIcon name="x" :size="18" />
              </button>
            </div>
          </div>
          <h2 class="ad-promo-code">{{ promo.code }}</h2>
          <strong class="ad-promo-value">{{
            promo.promo_type === 'discount'
              ? '−' + promo.reward_value + '%'
              : '+' + promo.reward_value + ' дн.'
          }}</strong>
          <template v-if="promo.promo_type === 'discount'">
            <p class="ad-caption">
              {{ scopeLabel(promo) }} · Одна оплата на клиента
            </p>
            <button
              type="button"
              class="ad-button ad-secondary"
              @click="editScope(promo)"
            >
              Изменить тарифы
            </button>
          </template>
          <div class="ad-promo-details">
            <span
              >Активации<strong
                >{{ promo.current_uses }} / {{ promo.max_uses }}</strong
              ></span
            ><span
              >Срок действия<strong>{{
                promo.expires_at
                  ? new Date(promo.expires_at).toLocaleDateString('ru-RU')
                  : 'Без срока'
              }}</strong></span
            >
          </div>
          <p class="ad-caption">
            {{
              promo.only_new
                ? 'Только для новых клиентов, без оплат и пробного доступа.'
                : 'Доступен новым и действующим клиентам.'
            }}
          </p>
        </article>
      </div>
      <AdminState
        v-else-if="loaded && !loadError && !loading"
        icon="tag"
        title="Промокодов пока нет"
        description="Создайте код с бонусными днями или скидкой на оплату."
      />
      <p class="ad-caption">
        Отключение запрещает новые активации и сохраняет историю уже выданных
        бонусов.
      </p>
    </section>
    <section v-show="tab === 'mailing'" class="ad-stack" aria-label="Рассылки">
      <MailingForm
        ref="mailingForm"
        :loading="mailBusy"
        :error="mailError"
        @submit="sendMailing"
        @dirty-change="mailDirty = $event"
      />
      <div class="ad-between">
        <div>
          <h2 class="ad-section-title">История рассылок</h2>
          <p class="ad-caption">
            Последние 30 запусков. Счётчики учитывают уникальные подтверждённые
            доставки.
          </p>
        </div>
        <button
          class="ad-icon-button"
          aria-label="Обновить историю рассылок"
          :disabled="historyBusy"
          @click="loadMailings"
        >
          <AdminIcon name="refresh" :size="18" />
        </button>
      </div>
      <AdminState
        v-if="historyError"
        error
        title="История рассылок недоступна"
        :description="historyError"
        retry
        @retry="loadMailings"
      />
      <div v-if="mailings.length" class="ad-table-wrap">
        <table class="ad-table ad-mailing-table">
          <thead>
            <tr>
              <th scope="col">Рассылка</th>
              <th scope="col">Состояние</th>
              <th scope="col">Доставлено / блокировок</th>
              <th scope="col"><span class="ad-sr-only">Действия</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in mailings" :key="row.id">
              <td>
                <strong
                  >#{{ row.id }} · {{ plain(row.text).slice(0, 70) }}</strong
                ><small>{{
                  new Date(row.created_at).toLocaleString('ru-RU')
                }}</small>
              </td>
              <td>
                <span class="ad-badge">{{ mailingStatus(row.status) }}</span>
              </td>
              <td>{{ row.sent }} / {{ row.blocked }}</td>
              <td>
                <button
                  v-if="row.status === 'pending' && row.request_id"
                  class="ad-button ad-secondary"
                  :disabled="mailBusy"
                  @click="retryMailing(row)"
                >
                  Повторить постановку
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <AdminState
        v-else-if="!historyBusy && !historyError"
        title="Рассылок пока нет"
        description="После подтверждения новая рассылка появится здесь."
        icon="send"
      />
      <p class="ad-caption">
        «Передано в доставку» означает, что очередь получателей сформирована.
        Доставка выполняется в фоне; обновите историю, чтобы увидеть новые
        счётчики.
      </p>
    </section>
    <BaseModal
      :model-value="promoOpen"
      :busy="saving"
      :title="editingScope ? 'Тарифы промокода' : 'Новый промокод'"
      max-width="md"
      panel-class="admin-panel"
      :reduce-effects="true"
      @update:model-value="closePromo"
      ><form class="ad-stack" @submit.prevent="savePromo">
        <fieldset class="ad-stack" :disabled="saving">
          <label class="ad-label"
            ><span class="ad-label-heading"
              >Код<AdminTooltip label="Формат промокода"
                >Латинские буквы, цифры, дефис или подчёркивание. Код сохраняется в верхнем регистре.</AdminTooltip
              ></span
            ><input
              v-model="form.code"
              :readonly="editingScope"
              required
              minlength="3"
              maxlength="64"
              pattern="[A-Za-z0-9_-]+"
              placeholder="WELCOME2026"
            /></label
          ><label class="ad-label"
            ><span>Бонус</span
            ><select v-model="form.type" :disabled="editingScope">
              <option value="days">Дополнительные дни</option>
              <option value="discount">Скидка на оплату</option>
            </select></label
          ><label class="ad-label"
            ><span>{{
              form.type === 'discount'
                ? 'Размер скидки, %'
                : 'Количество бонусных дней'
            }}</span
            ><input
              v-model="form.val"
              :readonly="editingScope"
              type="number"
              min="1"
              :max="form.type === 'discount' ? 99 : 3650"
              step="1"
              required
          /></label>
          <div v-if="form.type === 'discount'" class="ad-stack">
            <div>
              <strong>На какие тарифы действует скидка</strong>
              <p class="ad-caption">
                После подтверждения одной оплаты скидка списывается. До оплаты
                она привязана к выставленному счёту.
              </p>
            </div>
            <label class="ad-switch"
              ><input type="checkbox" v-model="form.all_tariffs" /><span
                ><strong>Все тарифы</strong
                ><small
                  >Включая длительные и тарифы, которые появятся позже.</small
                ></span
              ></label
            >
            <p v-if="promoTariffsLoading" class="ad-caption" role="status">
              Загружаем тарифы…
            </p>
            <div v-else-if="promoTariffsError" class="ad-stack">
              <p class="ad-inline-error" role="alert">
                {{ promoTariffsError }}
              </p>
              <button
                type="button"
                class="ad-button ad-secondary"
                @click="loadPromoTariffs"
              >
                Повторить загрузку тарифов
              </button>
            </div>
            <div v-else-if="!form.all_tariffs" class="ad-promo-scope-list">
              <label
                v-for="tariff in promoTariffs"
                :key="tariff.id"
                class="ad-switch"
                ><input
                  type="checkbox"
                  v-model="form.tariff_ids"
                  :value="tariff.id"
                /><span
                  ><strong>{{ tariff.name }}</strong
                  ><small
                    >{{ tariff.duration_days }} дней · {{ tariff.price }} ₽{{
                      tariff.is_active ? '' : ' · скрыт'
                    }}</small
                  ></span
                ></label
              >
              <p v-if="!promoTariffs.length" class="ad-caption">
                Сначала создайте тарифы или явно разрешите все тарифы.
              </p>
            </div>
            <p v-if="editingScope" class="ad-caption">
              Новые условия применятся к ещё не выставленным счетам. Суммы уже
              созданных счетов сохраняются.
            </p>
          </div>
          <div v-if="!editingScope" class="ad-two">
            <label class="ad-label"
              ><span>Лимит активаций</span
              ><input
                v-model="form.uses"
                type="number"
                min="1"
                max="1000000"
                required /></label
            ><label class="ad-label"
              ><span>Срок действия, дней</span
              ><input
                v-model="form.exp_days"
                type="number"
                min="1"
                max="3650"
                required
            /></label>
          </div>
          <label v-if="!editingScope" class="ad-switch"
            ><input type="checkbox" v-model="form.only_new" /><span
              ><strong>Только новые клиенты</strong
              ><small>Без предыдущих оплат и пробного доступа.</small></span
            ></label
          >
        </fieldset>
        <p v-if="saveError" class="ad-inline-error" role="alert">
          {{ saveError }}
        </p>
        <div class="ad-actions ad-end">
          <button
            type="button"
            class="ad-button ad-secondary"
            :disabled="saving"
            @click="closePromo(false)"
          >
            Отмена</button
          ><button
            class="ad-button ad-primary"
            :disabled="
              saving ||
              (form.type === 'discount' &&
                (promoTariffsLoading || !!promoTariffsError))
            "
          >
            {{
              saving
                ? 'Сохраняем…'
                : editingScope
                  ? 'Сохранить тарифы'
                  : 'Выпустить промокод'
            }}
          </button>
        </div>
      </form></BaseModal
    >
    <AdminConfirm
      :model-value="!!target"
      title="Отключить промокод?"
      :description="
        'Код «' +
        target?.code +
        '» перестанет принимать новые активации. Выданные бонусы и история сохранятся.'
      "
      :busy="disabling"
      :error="disableError"
      confirm-label="Отключить промокод"
      @update:model-value="
        (v) => {
          if (!v) target = null
        }
      "
      @confirm="disablePromo"
    />
    <AdminConfirm
      v-model="discard"
      title="Закрыть без сохранения?"
      description="Черновик промокода будет потерян."
      confirm-label="Закрыть без сохранения"
      @confirm="discardPromo"
    />
    <AdminConfirm
      v-model="leaveOpen"
      title="Несохранённые изменения"
      description="В маркетинге остался несохранённый черновик. Если ответ о рассылке потерялся, сначала проверьте историю."
      confirm-label="Уйти без сохранения"
      :busy="saving || mailBusy || disabling"
      @confirm="leave"
    />
  </AdminPage>
</template>
<script setup>
import { ref, computed, onMounted } from 'vue'
import { adminMarketingApi, adminTariffsApi } from '@/api'
import { useToast } from '@/composables/useToast'
import { useAdminDraft } from '@/composables/useAdminDraft'
import BaseModal from '@/components/ui/BaseModal.vue'
import AdminPage from './shared/AdminPage.vue'
import AdminState from './shared/AdminState.vue'
import AdminIcon from './shared/AdminIcon.vue'
import AdminTooltip from './shared/AdminTooltip.vue'
import AdminConfirm from './shared/AdminConfirm.vue'
import MailingForm from './promos/MailingForm.vue'
const { showToast } = useToast(),
  tab = ref('promos'),
  filter = ref('active'),
  promos = ref([]),
  loading = ref(false),
  loaded = ref(false),
  loadError = ref(''),
  copied = ref(''),
  promoOpen = ref(false),
  form = ref({}),
  baseline = ref(''),
  saving = ref(false),
  saveError = ref(''),
  discard = ref(false),
  target = ref(null),
  disabling = ref(false),
  disableError = ref('')
const mailingForm = ref(null),
  mailBusy = ref(false),
  mailError = ref(''),
  mailDirty = ref(false),
  mailings = ref([]),
  historyBusy = ref(false),
  historyError = ref('')
const editingScope = ref(false),
  promoTariffs = ref([]),
  promoTariffsLoaded = ref(false),
  promoTariffsLoading = ref(false),
  promoTariffsError = ref('')
let tariffSequence = 0
async function loadPromoTariffs() {
  if (promoTariffsLoaded.value || promoTariffsLoading.value) return
  const seq = ++tariffSequence
  promoTariffsLoading.value = true
  promoTariffsError.value = ''
  try {
    const { data } = await adminTariffsApi.getTariffs()
    if (seq !== tariffSequence) return
    if (!Array.isArray(data)) throw Error('Неверный список тарифов')
    promoTariffs.value = data
    promoTariffsLoaded.value = true
  } catch (e) {
    if (seq === tariffSequence)
      promoTariffsError.value = e.message || 'Не удалось загрузить тарифы'
  } finally {
    if (seq === tariffSequence) promoTariffsLoading.value = false
  }
}
function scopeLabel(promo) {
  const ids = promo.tariff_ids || []
  return !ids.length
    ? 'Все тарифы'
    : ids
        .map(
          (id) =>
            promoTariffs.value.find((t) => t.id === id)?.name ||
            'Выбранный тариф',
        )
        .join(', ')
}
function editScope(promo) {
  editingScope.value = true
  form.value = {
    code: promo.code,
    type: 'discount',
    val: promo.reward_value,
    tariff_ids: [...(promo.tariff_ids || [])],
    all_tariffs: !(promo.tariff_ids || []).length,
    revision: promo.revision || '',
  }
  baseline.value = JSON.stringify(form.value)
  saveError.value = ''
  promoOpen.value = true
  loadPromoTariffs()
}
function openMailings() {
  tab.value = 'mailing'
  loadMailings()
}
function selectFilter(id) {
  filter.value = id
  loadPromos()
}
function requestDisable(promo) {
  target.value = promo
  disableError.value = ''
}
function discardPromo() {
  promoOpen.value = false
  discard.value = false
}
const filters = [
  { id: 'active', label: 'Активные' },
  { id: 'expired', label: 'Неактивные' },
  { id: 'all', label: 'Все' },
]
const dirty = computed(
  () =>
    mailDirty.value ||
    (promoOpen.value && JSON.stringify(form.value) !== baseline.value),
)
const { leaveOpen, leave } = useAdminDraft(
  dirty,
  () => saving.value || mailBusy.value || disabling.value,
)
let listSequence = 0
async function loadPromos() {
  const seq = ++listSequence
  loading.value = true
  loadError.value = ''
  try {
    const { data } = await adminMarketingApi.getPromos(filter.value)
    if (seq !== listSequence) return
    if (!Array.isArray(data))
      throw Error('Сервер вернул неверный список промокодов.')
    promos.value = data
    loaded.value = true
  } catch (e) {
    if (seq === listSequence) loadError.value = e.message
  } finally {
    if (seq === listSequence) loading.value = false
  }
}
function openPromo() {
  editingScope.value = false
  form.value = {
    code: '',
    type: 'days',
    val: 7,
    uses: 100,
    exp_days: 30,
    only_new: false,
    all_tariffs: false,
    tariff_ids: [],
  }
  baseline.value = JSON.stringify(form.value)
  saveError.value = ''
  promoOpen.value = true
  loadPromoTariffs()
}
function closePromo(v) {
  if (v || saving.value) return
  if (JSON.stringify(form.value) !== baseline.value) discard.value = true
  else promoOpen.value = false
}
async function savePromo() {
  if (saving.value) return
  saveError.value = ''
  const data = {
    ...form.value,
    code: form.value.code.trim().toUpperCase(),
    val: Number(form.value.val),
    uses: Number(form.value.uses),
    exp_days: Number(form.value.exp_days),
    tariff_ids:
      form.value.type === 'discount' && !form.value.all_tariffs
        ? [...(form.value.tariff_ids || [])]
        : [],
    all_tariffs: form.value.type === 'discount' && !!form.value.all_tariffs,
  }
  if (
    data.type === 'discount' &&
    ((!data.all_tariffs && !data.tariff_ids.length) ||
      promoTariffsLoading.value ||
      promoTariffsError.value)
  ) {
    saveError.value = 'Выберите тарифы для скидки и дождитесь загрузки списка.'
    return
  }
  if (
    !editingScope.value &&
    (!/^[A-Z0-9_-]{3,64}$/.test(data.code) ||
      !Number.isInteger(data.val) ||
      data.val < 1 ||
      data.val > (data.type === 'discount' ? 99 : 3650) ||
      !Number.isInteger(data.uses) ||
      data.uses < 1 ||
      data.uses > 1e6 ||
      !Number.isInteger(data.exp_days) ||
      data.exp_days < 1 ||
      data.exp_days > 3650)
  ) {
    saveError.value =
      'Проверьте код и целые положительные значения бонуса, активаций и срока.'
    return
  }
  saving.value = true
  try {
    if (editingScope.value)
      await adminMarketingApi.updatePromoScope({
        code: data.code,
        tariff_ids: data.tariff_ids,
        all_tariffs: data.all_tariffs,
        expected_revision: form.value.revision,
      })
    else await adminMarketingApi.createPromo(data)
    promoOpen.value = false
    showToast(
      editingScope.value ? 'Тарифы промокода сохранены' : 'Промокод выпущен',
    )
    await loadPromos()
  } catch (e) {
    saveError.value = e.message
  } finally {
    saving.value = false
  }
}
async function disablePromo() {
  if (disabling.value || !target.value) return
  disabling.value = true
  disableError.value = ''
  try {
    await adminMarketingApi.deletePromo(target.value.code, target.value.revision)
    target.value = null
    showToast('Промокод отключён')
    await loadPromos()
  } catch (e) {
    disableError.value = e.message
  } finally {
    disabling.value = false
  }
}
async function copy(code) {
  try {
    await navigator.clipboard.writeText(code)
    copied.value = code
    setTimeout(() => {
      copied.value = ''
    }, 2000)
  } catch {
    showToast('Не удалось скопировать код. Выделите его вручную.', true)
  }
}
async function loadMailings() {
  if (historyBusy.value) return
  historyBusy.value = true
  historyError.value = ''
  try {
    const { data } = await adminMarketingApi.getMailings()
    if (!Array.isArray(data))
      throw Error('Сервер вернул неверную историю рассылок.')
    mailings.value = data
  } catch (e) {
    historyError.value = e.message
  } finally {
    historyBusy.value = false
  }
}
async function sendMailing(data, clearDraft = true) {
  if (mailBusy.value) return
  mailBusy.value = true
  mailError.value = ''
  try {
    const { data: result } = await adminMarketingApi.sendMailing(data)
    if (!result?.success || !result.mailing_id)
      throw Error(
        'Ответ не подтверждает приём рассылки. Проверьте историю перед повтором.',
      )
    showToast('Рассылка №' + result.mailing_id + ' принята в очередь')
    if (clearDraft) mailingForm.value?.reset()
    await loadMailings()
  } catch (e) {
    mailError.value = e.message
    loadMailings()
  } finally {
    mailBusy.value = false
  }
}
async function retryMailing(row) {
  await sendMailing(
    { text: row.text, buttons: row.buttons, request_id: row.request_id },
    false,
  )
}
const plain = (text) => String(text || '').replace(/<[^>]*>/g, '')
const mailingStatus = (status) =>
  ({
    pending: 'Ожидает обработки',
    processing: 'Формируем очередь',
    completed: 'Передано в доставку',
    cancelled: 'Отменена',
  })[status] || status
onMounted(() => {
  loadPromos()
  loadPromoTariffs()
})
</script>
<style scoped>
.ad-promo-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 18px;
}
.ad-promo-scope-list {
  display: grid;
  gap: 12px;
  max-height: 260px;
  overflow: auto;
  min-width: 0;
  padding: 2px;
}
.ad-promo-scope-list .ad-switch {
  min-width: 0;
}
.ad-promo-scope-list .ad-switch span {
  min-width: 0;
  overflow-wrap: anywhere;
}
.ad-promo-code {
  font-size: 17px;
  font-weight: 600;
  overflow-wrap: anywhere;
  margin: 0;
  user-select: text;
}
.ad-promo-value {
  font-size: 36px;
  font-weight: 600;
  letter-spacing: -0.045em;
}
.ad-promo-details {
  display: flex;
  justify-content: space-between;
  gap: 15px;
  border-top: 1px solid var(--ad-line);
  padding-top: 16px;
  font-size: 12px;
  color: var(--ad-muted);
}
.ad-promo-details strong {
  display: block;
  font-size: 14px;
  font-weight: 550;
  color: var(--ad-text);
  margin-top: 6px;
}
.ad-section-title {
  font-size: 18px;
  margin: 0 0 6px;
}
.ad-mailing-table td:first-child {
  max-width: 350px;
  overflow-wrap: anywhere;
}
.ad-mailing-table td {
  font-size: 13px;
}
.ad-mailing-table td strong {
  font-size: 13px;
}
@media (max-width: 1200px) {
  .ad-promo-grid {
    grid-template-columns: 1fr 1fr;
  }
}
@media (max-width: 767px) {
  .ad-promo-grid {
    grid-template-columns: 1fr;
  }
  .ad-mailing-table thead {
    display: none;
  }
  .ad-mailing-table,
  .ad-mailing-table tbody {
    display: block;
  }
  .ad-mailing-table tr {
    display: grid;
    grid-template-columns: 1fr;
    gap: 13px;
    padding: 18px;
    border-top: 1px solid var(--ad-line);
  }
  .ad-mailing-table tr:first-child {
    border: 0;
  }
  .ad-mailing-table td {
    border: 0;
    padding: 0;
  }
  .ad-mailing-table td:first-child {
    max-width: none;
  }
}
</style>
