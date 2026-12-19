<template>
  <div class="tf-squad-picker">
    <p v-if="loading" class="tf-muted" role="status">
      Загружаем группы серверов…
    </p>
    <div v-else-if="error" class="tf-error" role="alert">
      {{ error }}
      <button type="button" class="tf-text-button" @click="$emit('retry')">
        Повторить загрузку групп
      </button>
    </div>
    <template v-else>
      <label v-if="options.length > 5" class="tf-field"
        ><span class="tf-sr-only">Найти группу серверов</span
        ><input
          v-model="search"
          type="search"
          placeholder="Найти группу серверов"
      /></label>
      <div v-if="!options.length && !modelValue.length" class="tf-empty-small">
        В панели пока нет групп серверов. Создайте внутреннюю группу (Squad) в
        Remnawave.
      </div>
      <div v-else class="tf-squad-list">
        <label
          v-for="s in filtered"
          :key="s.id"
          class="tf-squad"
          :class="{ unavailable: blocked.includes(s.id) }"
          ><input
            type="checkbox"
            :value="s.id"
            :checked="modelValue.includes(s.id)"
            :disabled="disabled || (blocked.includes(s.id) && !modelValue.includes(s.id))"
            @change="toggle(s.id, $event.target.checked)"
          /><span
            >{{ s.name
            }}<small v-if="blocked.includes(s.id)">{{ blockedLabel }}</small
            ><small v-else-if="s.missing"
              >Нет в текущем списке панели. Можно убрать из тарифа.</small
            ></span
          ></label
        >
      </div>
      <p v-if="showSummary" class="tf-caption">
        Выбрано: {{ modelValue.length }}. Группы задают доступные серверы, не
        цену тарифа.
      </p>
    </template>
  </div>
</template>
<script setup>
import { computed, ref } from "vue";
const props = defineProps({
  modelValue: { type: Array, default: () => [] },
  options: { type: Array, default: () => [] },
  blocked: { type: Array, default: () => [] },
  loading: Boolean,
  error: String,
  disabled: Boolean,
  showSummary: { type: Boolean, default: true },
  blockedLabel: {
    type: String,
    default: "Используется для обхода — исключите из подписки",
  },
});
const emit = defineEmits(["update:modelValue", "retry"]);
const search = ref("");
const filtered = computed(() =>
  [
    ...props.options,
    ...props.modelValue
      .filter((id) => !props.options.some((s) => s.id === id))
      .map((id) => ({ id, name: id, missing: true })),
  ].filter((s) => s.name.toLowerCase().includes(search.value.toLowerCase())),
);
function toggle(id, on) {
  emit(
    "update:modelValue",
    on
      ? [...new Set([...props.modelValue, id])]
      : props.modelValue.filter((s) => s !== id),
  );
}
</script>
