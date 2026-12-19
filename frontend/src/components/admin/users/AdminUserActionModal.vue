<template>
  <BaseModal
    :model-value="modelValue"
    :busy="loading"
    :title="
      actionType === 'days'
        ? 'Изменить срок подписки'
        : 'Изменить лимит устройств'
    "
    panel-class="admin-panel"
    @update:model-value="close"
    ><form @submit.prevent="handleSubmit" class="ad-stack">
      <p class="ad-body">
        Клиент:
        <strong>{{
          user?.username ? "@" + user.username : user?.email || user?.id
        }}</strong>
      </p>
      <fieldset :disabled="loading" class="ad-stack">
        <label class="ad-label"
          ><span>{{
            actionType === "days"
              ? "Количество дней (+ или −)"
              : "Новый лимит устройств"
          }}</span
          ><input
            v-model="formValue"
            :aria-label="
              actionType === 'days'
                ? 'Количество дней (+ или −)'
                : 'Новый лимит устройств'
            "
            type="number"
            :min="actionType === 'days' ? -3650 : 1"
            :max="actionType === 'days' ? 3650 : 10"
            step="1"
            required
          /><small>{{
            actionType === "days"
              ? "Положительное значение продлевает, отрицательное сокращает срок."
              : "От 1 до 10 устройств. Уменьшение лимита может ограничить подключение клиента."
          }}</small></label
        >
        <div class="ad-actions">
          <button
            v-for="value in actionType === 'days'
              ? [7, 15, 30, -7]
              : [1, 3, 5, 10]"
            :key="value"
            class="ad-button ad-secondary"
            type="button"
            :aria-pressed="Number(formValue) === value"
            @click="formValue = value"
          >
            {{
              actionType === "days"
                ? (value > 0 ? "+" : "") + value + " дн."
                : value
            }}
          </button>
        </div>
        <label class="ad-label"
          ><span>Причина изменения</span
          ><textarea
            v-model="formReason"
            aria-label="Причина изменения"
            rows="2"
            maxlength="500"
            required
            placeholder="Например, компенсация за недоступность сервиса"
          /><small
            >Будет записана в историю вместе с именем сотрудника.</small
          ></label
        >
      </fieldset>
      <p
        v-if="
          Number(formValue) < 0 ||
          (actionType === 'devices' && Number(formValue) < (user?.devices || 3))
        "
        class="ad-inline-error"
      >
        Вы уменьшаете доступ клиента. Проверьте выбранное значение перед
        подтверждением.
      </p>
      <div v-if="error" class="ad-inline-error" role="alert">
        {{ error
        }}<button
          class="ad-button ad-secondary"
          type="button"
          :disabled="loading"
          @click="$emit('refresh')"
        >
          Обновить карточку
        </button>
      </div>
      <div class="ad-actions ad-end">
        <button
          type="button"
          class="ad-button ad-secondary"
          :disabled="loading"
          @click="close(false)"
        >
          Отмена</button
        ><button type="submit" class="ad-button ad-primary" :disabled="loading">
          {{ loading ? "Сохраняем…" : "Подтвердить изменение" }}
        </button>
      </div>
    </form></BaseModal
  >
</template>
<script setup>
import { ref, watch } from "vue";
import BaseModal from "@/components/ui/BaseModal.vue";
const props = defineProps({
    modelValue: Boolean,
    actionType: { type: String, default: "days" },
    initialValue: { type: [Number, String], default: "" },
    initialReason: { type: String, default: "" },
    loading: Boolean,
    error: String,
    user: Object,
  }),
  emit = defineEmits(["update:modelValue", "submit", "refresh"]);
const formValue = ref(props.initialValue),
  formReason = ref(props.initialReason);
watch(
  () => props.modelValue,
  (value) => {
    if (value) {
      formValue.value = props.initialValue;
      formReason.value = props.initialReason;
    }
  },
);
function close(value) {
  if (!props.loading) emit("update:modelValue", value);
}
function handleSubmit() {
  if (!props.loading)
    emit("submit", {
      type: props.actionType,
      value: formValue.value,
      reason: formReason.value,
    });
}
</script>
