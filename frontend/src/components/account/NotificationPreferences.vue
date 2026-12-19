<template>
  <AnimatedDisclosure
    v-model="expanded"
    card
    icon="bell"
    title="Уведомления"
    subtitle="Подписка, трафик и ответы поддержки"
    class="notification-preferences"
  >
    <div class="notification-body">
      <p v-if="loading" class="notification-loading" role="status" aria-live="polite">
        <AppIcon name="spinner" :size="17" class="ac-spin" />
        Загружаем настройки…
      </p>
      <form v-else-if="draft" @submit.prevent="save">
        <label
          v-for="item in switches"
          :key="item.key"
          class="notification-option"
        >
          <span class="notification-option-copy"
            ><strong>{{ item.label }}</strong
            ><small>{{ item.description }}</small></span
          >
          <input
            v-model="draft[item.key]"
            type="checkbox"
            role="switch"
            :aria-label="item.label"
            :disabled="saving"
          />
        </label>
        <label class="notification-option"
          ><span class="notification-option-copy"
            ><strong>Тихие часы</strong
            ><small
              >Напоминания и предложения подождут до утра. Оплата и ответы
              поддержки приходят сразу.</small
            ></span
          ><input
            v-model="draft.quiet_hours"
            type="checkbox"
            role="switch"
            aria-label="Тихие часы"
            :disabled="saving"
          /></label
        >
        <div v-if="draft.quiet_hours" class="notification-hours">
          <label class="notification-field"
            >Не беспокоить с<select
              v-model.number="draft.quiet_start"
              :disabled="saving"
            >
              <option v-for="hour in 24" :key="hour" :value="hour - 1">
                {{ String(hour - 1).padStart(2, '0') }}:00
              </option>
            </select></label
          >
          <label class="notification-field"
            >До<select v-model.number="draft.quiet_end" :disabled="saving">
              <option v-for="hour in 24" :key="hour" :value="hour - 1">
                {{ String(hour - 1).padStart(2, '0') }}:00
              </option>
            </select></label
          >
        </div>
        <button
          class="notification-save"
          type="submit"
          :aria-busy="saving"
          :disabled="saving || !dirty"
        >
          <AppIcon v-if="saving" name="spinner" :size="17" class="ac-spin" />
          {{ saving ? 'Сохраняем…' : 'Сохранить настройки' }}
        </button>
      </form>
      <p v-if="error" role="alert">
        {{ error }}
        <button
          type="button"
          class="notification-text-button"
          :disabled="loading || saving"
          @click="load"
        >
          Обновить настройки
        </button>
      </p>
      <p v-if="success" role="status" aria-live="polite">{{ success }}</p>
    </div>
  </AnimatedDisclosure>
</template>
<script setup>
import { computed, ref, watch, onMounted, onBeforeUnmount } from 'vue'
import { userApi } from '@/api'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import AnimatedDisclosure from '@/miniapp/components/AnimatedDisclosure.vue'
import {
  detectedTimezone,
  syncNotificationTimezone,
} from '@/app/notificationTimezone'
const props = defineProps({ userId: { type: String, required: true } })
const expanded = ref(false),
  draft = ref(null),
  original = ref(''),
  loading = ref(false),
  saving = ref(false),
  error = ref(''),
  success = ref('')
let generation = 0
const switches = [
  {
    key: 'reminders',
    label: 'Срок подписки',
    description: 'Напоминания о продлении и помощь с настройкой.',
  },
  {
    key: 'traffic',
    label: 'Остаток трафика',
    description: 'Предупреждение о малом остатке и окончании пакета «Обход».',
  },
  {
    key: 'support',
    label: 'Ответы поддержки',
    description: 'Сообщение со ссылкой прямо в переписку.',
  },
  {
    key: 'marketing',
    label: 'Предложения сервиса',
    description:
      'Даю согласие получать акции и предложения в Telegram или по электронной почте. Можно отключить в любой момент.',
  },
]
const dirty = computed(
  () => draft.value && JSON.stringify(draft.value) !== original.value,
)
watch(
  () => props.userId,
  () => {
    generation++
    draft.value = null
    original.value = ''
    error.value = ''
    success.value = ''
    loading.value = false
    saving.value = false
    if (expanded.value) load()
  },
)
async function load() {
  if (!props.userId || loading.value) return
  const epoch = generation
  loading.value = true
  error.value = ''
  try {
    await syncNotificationTimezone(props.userId)
    const { data } = await userApi.getNotificationPreferences()
    if (epoch !== generation) return
    if (typeof data.reminders !== 'boolean')
      throw Error('Не удалось загрузить настройки уведомлений.')
    draft.value = { ...data, timezone: detectedTimezone() || data.timezone }
    original.value = JSON.stringify(draft.value)
  } catch (e) {
    if (epoch === generation) error.value = e.message
  } finally {
    if (epoch === generation) loading.value = false
  }
}
async function save() {
  if (!dirty.value || saving.value) return
  const epoch = generation
  saving.value = true
  error.value = ''
  success.value = ''
  try {
    const { data } = await userApi.saveNotificationPreferences(draft.value)
    if (epoch !== generation) return
    draft.value = { ...data, timezone: detectedTimezone() || data.timezone }
    original.value = JSON.stringify(draft.value)
    success.value = 'Настройки сохранены.'
  } catch (e) {
    if (epoch === generation) error.value = e.message
  } finally {
    if (epoch === generation) saving.value = false
  }
}
watch(expanded, (open) => {
  if (open && !draft.value) load()
})
onMounted(() => {
  if (new URLSearchParams(location.search).get('notifications') === '1')
    expanded.value = true
})
onBeforeUnmount(() => {
  generation++
})
</script>
<style scoped>
.notification-body {
  padding: 0;
  min-width: 0;
  font-size: 14px;
  line-height: 1.6;
}
.notification-loading {
  display: inline-flex;
  align-items: center;
  gap: 9px;
}
.notification-option {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 48px;
  gap: 16px;
  align-items: center;
  min-height: 44px;
  padding: 12px 0;
  cursor: pointer;
}
.notification-option input[type='checkbox'][role='switch'] {
  appearance: none;
  position: relative;
  display: block;
  width: 48px;
  min-width: 48px;
  max-width: 48px;
  height: 28px;
  min-height: 28px;
  margin: 0;
  padding: 0;
  border: 1px solid var(--m-line-strong, #c7cbd1);
  border-radius: 999px;
  background: var(--m-surface-2, #f1f2f3);
  box-shadow: none;
  cursor: pointer;
  transition: background-color 180ms ease, border-color 180ms ease;
}
.notification-option input[type='checkbox'][role='switch']::before {
  content: '';
  position: absolute;
  top: 3px;
  left: 3px;
  width: 20px;
  height: 20px;
  border-radius: 50%;
  background: var(--m-muted, #62666b);
  transition: transform 180ms ease, background-color 180ms ease;
}
.notification-option input[type='checkbox'][role='switch']:checked {
  border-color: #c5dc63;
  background: #c5dc63;
}
.notification-option input[type='checkbox'][role='switch']:checked::before {
  transform: translateX(20px);
  background: #17191c;
}
.notification-option input[type='checkbox'][role='switch']:focus-visible {
  outline: 2px solid var(--m-accent-a, #3558f4);
  outline-offset: 3px;
}
.notification-option input[type='checkbox'][role='switch']:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}
.notification-option-copy {
  min-width: 0;
  overflow-wrap: anywhere;
}
.notification-option-copy strong,
.notification-option-copy small {
  display: block;
}
.notification-option strong {
  font-size: 15px;
  font-weight: 600;
}
.notification-option small,
.notification-note {
  color: var(--m-muted, #b8c3d0);
  font-size: 13px;
}
.notification-note {
  margin: 8px 0 18px;
}
.notification-field {
  display: grid;
  gap: 6px;
  font-size: 13px;
  min-width: 0;
}
.notification-field select {
  width: 100%;
  min-width: 0;
  min-height: 46px;
  padding: 10px;
  border: 1px solid #ffffff25;
  border-radius: 10px;
  background: #141a22;
  color: inherit;
  font: inherit;
  font-size: 16px;
}
.notification-hours {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
  margin: 8px 0 16px;
}
.notification-text-button {
  font: inherit;
  font-size: 13px;
  text-align: left;
  overflow-wrap: anywhere;
  color: #acd5f4;
  background: none;
  border: 0;
  padding: 10px 0;
  min-height: 44px;
}
.notification-save {
  min-height: 46px;
  padding: 12px 18px;
  margin-top: 12px;
  max-width: 100%;
  border-radius: 12px;
  border: 1px solid #ffffff25;
  background: #dcebf7;
  color: #102134;
  font: inherit;
  font-weight: 600;
}
.notification-save:disabled {
  opacity: 0.45;
}
button:focus-visible,
summary:focus-visible,
input:focus-visible,
select:focus-visible {
  outline: 2px solid #9bc7e9;
  outline-offset: 3px;
}
</style>
