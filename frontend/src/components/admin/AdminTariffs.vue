<template>
  <div class="tariffs-ui">
    <header class="tf-header">
      <div>
        <span class="tf-eyebrow">ПРОДАЖИ</span>
        <h1>Тарифы и трафик</h1>
        <p>Что покупает клиент, сколько платит и какие серверы получает.</p>
      </div>
      <button
        class="tf-button tf-primary"
        @click="tab === 'plans' ? openModal() : bypassRef?.openNewPackage()"
      >
        <AppIcon name="plus" :size="18" />{{
          tab === 'plans' ? 'Добавить тариф' : 'Добавить пакет'
        }}
      </button>
    </header>
    <nav class="tf-tabs tf-tabs--segmented" aria-label="Виды тарифов">
      <button :aria-pressed="tab === 'plans'" @click="tab = 'plans'">
        Подписки<span>{{ tariffs.length }}</span></button
      ><button :aria-pressed="tab === 'traffic'" @click="tab = 'traffic'">
        Обходной трафик
      </button>
    </nav>
    <AdminOperations
      v-if="tab === 'plans'"
      embedded
      section-only="sales"
      sales-scope="ordinary_period"
    />
    <TariffCatalog
      v-show="tab === 'plans'"
      v-model:filter="filter"
      v-model:search="search"
      :tariffs="tariffs"
      :filters="filters"
      :filtered="filtered"
      :loaded="loaded"
      :loading="loading"
      :list-error="listError"
      :group-summary="groupSummary"
      :publishing-id="publishingId"
      :publication-errors="publicationErrors"
      @refresh="fetchTariffs"
      @create="openModal()"
      @edit="openModal"
      @copy="openModal($event, true)"
      @delete="deleteTarget = $event"
      @publish="publishTariff"
    />
    <AdminOperations
      v-if="tab === 'traffic'"
      embedded
      section-only="sales"
      sales-scope="bypass_pack"
    />
    <AdminBypass
      v-show="tab === 'traffic'"
      ref="bypassRef"
      :squads="availableSquads"
      :direct-squads="directSquads"
      :squads-loading="squadsLoading"
      :squads-error="squadsError"
      @dirty-change="bypassDirty = $event"
      @busy-change="bypassBusy = $event"
      @retry-squads="fetchSquads"
      @config-saved="setBypassPolicy"
    />

    <BaseModal
      v-model="leaveNotice"
      title="Несохранённые изменения"
      panel-class="tariff-editor"
      ><p>
        В тарифах или настройках обхода остался черновик. Перейти в другой
        раздел без сохранения?
      </p>
      <div class="tf-actions">
        <button class="tf-button tf-secondary" @click="leaveNotice = false">
          Остаться</button
        ><button class="tf-button tf-danger" @click="confirmLeave">
          Уйти без сохранения
        </button>
      </div></BaseModal
    >
    <BaseModal
      :model-value="modalOpen"
      :busy="saving"
      @update:model-value="requestClose"
      :title="editingId ? 'Редактировать тариф' : 'Новый тариф'"
      max-width="xl"
      panel-class="tariff-editor"
    >
      <form @submit.prevent="submitTariff" novalidate class="tf-editor-form">
        <div v-if="discard" class="tf-warning-box" role="alert">
          <strong>Есть несохранённые изменения</strong>
          <p>
            {{
              discard === 'reload'
                ? 'Заменить черновик сохранённой версией тарифа?'
                : 'Закрыть редактор и потерять этот черновик?'
            }}
          </p>
          <div class="tf-actions">
            <button
              type="button"
              class="tf-button tf-secondary"
              @click="discard = false"
            >
              Продолжить редактирование</button
            ><button
              type="button"
              class="tf-button tf-danger"
              @click="confirmDiscard"
            >
              {{
                discard === 'reload'
                  ? 'Загрузить без черновика'
                  : 'Закрыть без сохранения'
              }}
            </button>
          </div>
        </div>
        <div v-if="saveError" class="tf-error" role="alert">
          {{ saveError
          }}<button
            type="button"
            class="tf-text-button"
            :disabled="saving"
            @click="reloadRequest"
          >
            Загрузить сохранённую версию
          </button>
        </div>
        <div class="tf-editor-grid">
          <fieldset :disabled="saving" class="tf-editor-fields">
            <section class="tf-form-section">
              <h2>Название и срок</h2>
              <label class="tf-field"
                ><span>Название тарифа</span
                ><input
                  v-model="form.name"
                  maxlength="100"
                  placeholder="Например, На месяц"
                  :aria-invalid="!!errors.name"
                  aria-describedby="tf-name-error"
                /><small
                  v-if="errors.name"
                  id="tf-name-error"
                  class="tf-field-error"
                  >{{ errors.name }}</small
                ></label
              >
              <label class="tf-field"
                ><span>Описание <small>необязательно</small></span
                ><textarea
                  v-model="form.description"
                  rows="2"
                  maxlength="2000"
                  placeholder="Коротко о тарифе для клиента"
                />
              </label>
              <div class="tf-period-presets" aria-label="Быстрый выбор срока">
                <button
                  v-for="n in [30, 90, 180, 365]"
                  :key="n"
                  type="button"
                  :aria-pressed="Number(form.duration_days) === n"
                  @click="form.duration_days = n"
                >
                  {{ n }} дн.
                </button>
              </div>
              <div class="tf-two-fields">
                <label class="tf-field"
                  ><span>Срок, дней</span
                  ><input
                    v-model="form.duration_days"
                    type="number"
                    min="1"
                    max="3650"
                    step="1"
                    :aria-invalid="!!errors.duration_days"
                  /><small v-if="errors.duration_days" class="tf-field-error">{{
                    errors.duration_days
                  }}</small></label
                ><label class="tf-field"
                  ><span>Базовая цена, ₽</span
                  ><input
                    v-model="form.price"
                    inputmode="decimal"
                    :aria-invalid="!!errors.price"
                  /><small v-if="errors.price" class="tf-field-error">{{
                    errors.price
                  }}</small></label
                >
              </div>
            </section>
            <section class="tf-form-section">
              <h2>Устройства</h2>
              <div class="tf-two-fields">
                <label class="tf-field"
                  ><span>Включено в цену</span
                  ><select v-model.number="form.included_devices">
                    <option v-for="n in 8" :key="n + 2" :value="n + 2">
                      {{ n + 2 }} {{ deviceWord(n + 2) }}
                    </option>
                  </select></label
                ><label class="tf-field"
                  ><span>Доп. устройство, ₽</span
                  ><input
                    v-model="form.extra_device_price"
                    inputmode="decimal"
                    :aria-invalid="!!errors.extra_device_price"
                  /><small
                    v-if="errors.extra_device_price"
                    class="tf-field-error"
                    >{{ errors.extra_device_price }}</small
                  ></label
                >
              </div>
              <p class="tf-caption">
                Лимит и стоимость дополнительных устройств задаются отдельно для
                каждого тарифа. Изменения действуют для новых покупок.
              </p>
            </section>
            <section class="tf-form-section">
              <h2>Прямые серверы</h2>
              <p class="tf-caption">
                Выберите внутренние группы (Squads) из Remnawave. Обходные
                серверы настраиваются отдельно.
              </p>
              <SquadPicker
                v-model="form.squad_uuids"
                :options="availableSquads"
                :blocked="policy.squad_ids"
                :loading="squadsLoading"
                :error="squadsError"
                @retry="fetchSquads"
              />
              <p v-if="errors.squad_uuids" class="tf-field-error">
                {{ errors.squad_uuids }}
              </p>
            </section>
            <section class="tf-form-section">
              <h2>Продажа и порядок</h2>
              <p v-if="editingId && originalWasActive" class="tf-help">
                Тариф останется опубликованным. Новые условия применятся к новым
                покупкам; созданные счета и оплаченные подписки сохранят свои
                условия.
              </p>
              <label v-if="originalWasActive" class="tf-switch-row"
                ><input
                  type="checkbox"
                  v-model="form.is_active"
                  :aria-invalid="!!errors.is_active"
                /><span
                  ><strong>Доступен для покупки</strong
                  ><small
                    >Снимите отметку, чтобы скрыть тариф и остановить новые
                    покупки. Глобальное состояние продаж не меняется.</small
                  ></span
                ></label
              >
              <p v-else class="tf-help">
                Тариф сохранится скрытым. Для публикации используйте кнопку
                «Опубликовать» в каталоге; глобальное состояние продаж останется
                без изменений.
              </p>
              <label class="tf-field tf-order"
                ><span>Порядок в списке</span
                ><input
                  v-model="form.sort_order"
                  type="number"
                  min="0"
                  max="1000000"
                  step="1"
                /><small>Меньшее число показывается раньше.</small></label
              >
              <p v-if="errors.sort_order" class="tf-field-error">
                {{ errors.sort_order }}
              </p>
            </section>
          </fieldset>
          <aside class="tf-preview" aria-label="Предварительный расчёт цены">
            <span class="tf-eyebrow">КАК УВИДИТ КЛИЕНТ</span>
            <h2>{{ form.name.trim() || 'Название тарифа' }}</h2>
            <strong class="tf-preview-price">{{
              Number.isFinite(decimal(form.price))
                ? money(decimal(form.price)) + ' ₽'
                : '—'
            }}</strong>
            <p>
              {{ form.duration_days || '—' }} дней · {{ form.included_devices }}
              {{ deviceWord(form.included_devices) }}
            </p>
            <span
              class="tf-badge"
              :class="form.is_active ? 'selling' : 'hidden'"
              >{{
                form.is_active
                  ? 'В продаже после сохранения'
                  : 'Скрыт от клиентов'
              }}</span
            >
            <div class="tf-calculator">
              <h3>Проверка стоимости</h3>
              <label class="tf-field"
                ><span>Устройств у клиента</span
                ><select v-model.number="previewDevices">
                  <option
                    v-for="n in MAX_DEVICES"
                    :key="n"
                    :value="n"
                    :disabled="n < Number(form.included_devices)"
                  >
                    {{ n }}
                  </option>
                </select></label
              ><label class="tf-field"
                ><span>Скидка клиента, %</span
                ><input
                  v-model="previewDiscount"
                  type="number"
                  min="0"
                  max="100"
                  step="1"
              /></label>
              <div class="tf-preview-total">
                <span>Итого за период</span
                ><strong>{{
                  Number.isFinite(previewPrice)
                    ? money(previewPrice) + ' ₽'
                    : '—'
                }}</strong>
              </div>
              <p class="tf-caption">
                Скидка используется только для расчёта примера. В тариф она не
                сохраняется.
              </p>
            </div>
            <p class="tf-caption" v-if="editingId">
              Новые условия применяются к следующим покупкам. Уже выставленные
              счета сохраняют свои условия.
            </p>
          </aside>
        </div>
        <footer class="tf-editor-footer">
          <span class="tf-caption">{{
            saving
              ? 'Сохраняем тариф и серверы…'
              : 'Изменения вступят в силу после сохранения.'
          }}</span>
          <div class="tf-actions">
            <button
              type="button"
              class="tf-button tf-secondary"
              :disabled="saving"
              @click="requestClose(false)"
            >
              Отмена</button
            ><button
              type="submit"
              class="tf-button tf-primary"
              :disabled="saving"
            >
              <AppIcon
                v-if="saving"
                name="spinner"
                class="tf-spin"
                :size="17"
              />{{
                saving
                  ? 'Сохраняем…'
                  : editingId
                    ? 'Сохранить изменения'
                    : 'Создать тариф'
              }}
            </button>
          </div>
        </footer>
      </form>
    </BaseModal>
    <BaseModal
      :model-value="!!deleteTarget"
      :busy="deleting"
      @update:model-value="
        (value) => {
          if (!value && !deleting) deleteTarget = null
        }
      "
      title="Удаление тарифа"
      panel-class="tariff-editor"
    >
      <p>Удалить «{{ deleteTarget?.name }}»?</p>
      <p class="tf-caption">
        Можно удалить только скрытый тариф без клиентов и счетов.
        Использовавшийся тариф оставьте скрытым.
      </p>
      <p v-if="deleteError" class="tf-error" role="alert">{{ deleteError }}</p>
      <div class="tf-actions">
        <button
          class="tf-button tf-secondary"
          :disabled="deleting"
          @click="deleteTarget = null"
        >
          Отмена</button
        ><button
          class="tf-button tf-danger"
          :disabled="deleting"
          @click="confirmDelete"
        >
          {{ deleting ? 'Удаляем…' : 'Удалить' }}
        </button>
      </div>
    </BaseModal>
  </div>
</template>
<script setup>
import AdminOperations from './AdminOperations.vue'
import { useTariffCatalog } from '@/features/admin-tariffs/composables/useTariffCatalog'
import { ref } from 'vue'
import TariffCatalog from '@/features/admin-tariffs/components/TariffCatalog.vue'
import BaseModal from '@/components/ui/BaseModal.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import SquadPicker from './tariffs/SquadPicker.vue'
import AdminBypass from './AdminBypass.vue'
import { MAX_DEVICES, money } from '@/features/admin-tariffs/model/catalog'
import { deviceWord } from '@/shared/lib/format'
import './tariffs/tariffs.css'
const bypassRef = ref(null)
const {
  tab,
  openModal,
  tariffs,
  filters,
  filter,
  search,
  loading,
  fetchTariffs,
  listError,
  loaded,
  filtered,
  groupSummary,
  deleteTarget,
  availableSquads,
  directSquads,
  squadsLoading,
  squadsError,
  bypassDirty,
  bypassBusy,
  fetchSquads,
  setBypassPolicy,
  policy,
  leaveNotice,
  confirmLeave,
  modalOpen,
  saving,
  requestClose,
  editingId,
  originalWasActive,
  submitTariff,
  discard,
  confirmDiscard,
  saveError,
  reloadRequest,
  form,
  errors,
  decimal,
  previewDevices,
  previewDiscount,
  previewPrice,
  deleting,
  deleteError,
  confirmDelete,
  publishTariff,
  publishingId,
  publicationErrors,
} = useTariffCatalog()
</script>
