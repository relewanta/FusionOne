<template>
  <div class="ad-stack settings-category">
    <div>
      <h2>Регистрация и пробный доступ</h2>
      <p class="ad-caption">
        Одна настройка для бота, сайта и Mini App. Пробный период выдаётся один
        раз после первого принятия условий.
      </p>
    </div>
    <label class="trial-toggle"
      ><span
        ><strong>Выдавать пробный доступ новым пользователям</strong
        ><small
          >Выключение останавливает новые активации. Уже выданные периоды
          сохраняются.</small
        ></span
      ><input
        :checked="settings.trial_enabled"
        @change="
          $emit('update:settings', {
            ...settings,
            trial_enabled: $event.target.checked,
          })
        "
        type="checkbox"
        role="switch"
        aria-label="Выдавать пробный доступ новым пользователям"
    /></label>
    <label class="ad-field"
      ><span>Серверы пробного доступа</span
      ><select
        aria-label="Серверы пробного доступа"
        :value="settings.trial_tariff_id"
        :disabled="tariffsLoading || Boolean(tariffsError)"
        @change="
          $emit('update:settings', {
            ...settings,
            trial_tariff_id: $event.target.value,
          })
        "
      >
        <option value="">
          {{
            tariffsLoading ? 'Загружаем тарифы…' : 'Выберите тариф с серверами'
          }}
        </option>
        <option
          v-for="tariff in tariffs"
          :key="tariff.id"
          :value="tariff.id"
          :disabled="!tariff.squad_uuids?.length"
        >
          {{ tariff.name }} · {{ tariff.is_active ? 'в продаже' : 'скрытый' }} ·
          групп: {{ tariff.squad_uuids?.length || 0 }}
        </option>
      </select></label
    >
    <p class="ad-caption">
      Из тарифа берём только группы серверов. Срок и количество устройств
      задаются ниже. Можно выбрать скрытый тариф. Порядок тарифов на пробный
      доступ не влияет.
    </p>
    <p v-if="tariffsError" role="alert" class="ad-caption">
      {{ tariffsError }}
      <button
        type="button"
        class="ad-button ad-secondary"
        @click="$emit('reload')"
      >
        Повторить загрузку
      </button>
    </p>
    <p
      v-else-if="settings.trial_enabled && !tariffsLoading && !serversReady"
      role="alert"
      class="ad-caption"
    >
      {{
        settings.trial_tariff_id
          ? 'Выбранный тариф недоступен или в нём нет серверов. Выберите другой или добавьте группы в тариф.'
          : 'Выберите тариф с группами серверов перед включением пробного доступа.'
      }}
    </p>
    <p v-else-if="serversReady" role="status" class="ad-caption">
      Для новых активаций: {{ selectedTariff.name }}. Групп серверов:
      {{ selectedTariff.squad_uuids.length }}.
    </p>
    <div class="ad-two">
      <label class="ad-field"
        ><span>Продолжительность, дней</span
        ><input
          :value="settings.trial_days"
          @input="
            $emit('update:settings', {
              ...settings,
              trial_days: Number($event.target.value),
            })
          "
          type="number"
          min="1"
          max="30"
          step="1"
          :disabled="!settings.trial_enabled" /></label
      ><label class="ad-field"
        ><span>Устройств в пробном периоде</span
        ><input
          :value="settings.trial_devices"
          @input="
            $emit('update:settings', {
              ...settings,
              trial_devices: Number($event.target.value),
            })
          "
          type="number"
          min="1"
          max="20"
          step="1"
          :disabled="!settings.trial_enabled"
      /></label>
    </div>
    <label class="ad-field">
      <span>Обходной трафик в пробном периоде, ГБ</span>
      <input :value="settings.trial_bypass_gb ?? 0" type="number" min="0" max="1000" step="1" placeholder="Например, 5" :disabled="!settings.trial_enabled"
        @input="$emit('update:settings', { ...settings, trial_bypass_gb: Number($event.target.value) })" />
    </label>
    <p class="ad-caption">Укажите 5, чтобы включить 5 ГБ для серверов «Обход». 0 — без пробного трафика. Сначала включите обход и настройте его группы в разделе «Тарифы». Трафик начисляется один раз; новые входы и повторные попытки активации не пополняют баланс.</p>
    <p
      v-if="!settings.terms_url || !settings.privacy_url"
      class="ad-caption"
      role="status"
    >
      Регистрация пока недоступна: добавьте пользовательское соглашение и
      политику конфиденциальности в разделе «Документы».
    </p>
    <p class="ad-caption">
      Изменение срока, устройств и трафика применяется к новым заявкам на пробный доступ.
      Повторный вход, другой канал или обновление документов не выдают его
      снова.
    </p>
  </div>
</template>
<script setup>
import { computed } from 'vue'
const props = defineProps({
  settings: { type: Object, required: true },
  tariffs: { type: Array, default: () => [] },
  tariffsLoading: Boolean,
  tariffsError: String,
})
defineEmits(['update:settings', 'reload'])
const selectedTariff = computed(() =>
  props.tariffs.find((t) => t.id === props.settings.trial_tariff_id),
)
const serversReady = computed(() =>
  Boolean(selectedTariff.value?.squad_uuids?.length),
)
</script>
<style scoped>
.trial-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
  padding: 18px 0;
  border-bottom: 1px solid var(--ad-line);
}
.trial-toggle strong,
.trial-toggle small {
  display: block;
}
.trial-toggle strong {
  font-size: 14px;
}
.trial-toggle small {
  margin-top: 7px;
  font-size: 12px;
  line-height: 1.6;
  color: var(--ad-muted);
}
.trial-toggle input {
  appearance: none;
  position: relative;
  width: 46px;
  height: 28px;
  flex: none;
  margin: 0;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: 999px;
  background: var(--admin-kit-raised, var(--ad-raised));
  cursor: pointer;
  transition: background-color 160ms ease, border-color 160ms ease;
}
.trial-toggle input::before {
  position: absolute;
  top: 3px;
  left: 3px;
  width: 20px;
  height: 20px;
  border-radius: 50%;
  background: var(--admin-kit-muted, var(--ad-muted));
  content: '';
  transition: transform 160ms ease, background-color 160ms ease;
}
.trial-toggle input:checked {
  border-color: var(--admin-kit-accent, var(--ad-blue));
  background: var(--admin-kit-accent, var(--ad-blue));
}
.trial-toggle input:checked::before {
  transform: translateX(18px);
  background: var(--admin-kit-bg, var(--ad-bg));
}
.trial-toggle input:focus-visible {
  outline: 2px solid var(--admin-kit-accent, var(--ad-blue));
  outline-offset: 3px;
}
.ad-field {
  display: grid;
  gap: 10px;
  font-size: 13px;
}
.ad-field input,
.ad-field select {
  width: 100%;
  min-width: 0;
  background: #ffffff05;
  border: 1px solid var(--ad-line);
  border-radius: 12px;
  padding: 12px;
  color: inherit;
}
.ad-field input:disabled,
.ad-field select:disabled {
  opacity: 0.45;
}
.ad-field select {
  max-width: 100%;
  text-overflow: ellipsis;
}
.ad-field option {
  background: var(--admin-kit-surface, var(--ad-surface));
  color: var(--admin-kit-text, var(--ad-text));
}
@media (prefers-reduced-motion: reduce) {
  .trial-toggle input,
  .trial-toggle input::before {
    transition: none;
  }
}
</style>
