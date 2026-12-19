<template>
  <div class="flex flex-col gap-6">
    <BaseSelect
      :model-value="channel"
      label="Канал работы с поддержкой"
      :options="[
        { value: 'web', label: 'Только Web (Панель администратора)' },
        { value: 'telegram', label: 'Только Telegram (Группа операторов)' },
        { value: 'both', label: 'Web + Telegram (Синхронно)' },
      ]"
      @update:model-value="$emit('update:channel', $event)"
    />

    <div class="flex flex-col gap-1">
      <BaseSelect
        :model-value="storage"
        label="Хранилище медиа-файлов"
        :options="[
          { value: 'local', label: 'Локальное (на сервере)' },
        ]"
        @update:model-value="$emit('update:storage', $event)"
      />
    </div>

    <div class="flex flex-col gap-4 mt-2 pt-6 border-t border-white/[0.04]">
      <div class="flex flex-col gap-1">
        <h3
          class="text-[11px] font-semibold text-white uppercase tracking-wider"
        >
          Автоочистка старых медиа-файлов
        </h3>
        <p class="text-[12px] text-slate-500">
          Фоновое удаление скриншотов и документов для экономии места
        </p>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <BaseInput
          :model-value="maxDays"
          type="number"
          label="Хранить дней (0 = вечно)"
          placeholder="30"
          mono
          @update:model-value="$emit('update:maxDays', Number($event))"
        />
        <BaseInput
          :model-value="maxSize"
          type="number"
          label="Макс. объем (МБ, 0 = без лимита)"
          placeholder="1024"
          mono
          @update:model-value="$emit('update:maxSize', Number($event))"
        />
      </div>
    </div>
  </div>
</template>

<script setup>
import BaseSelect from "@/components/ui/BaseSelect.vue";
import BaseInput from "@/components/ui/BaseInput.vue";

defineProps({
  channel: { type: String, default: "web" },
  storage: { type: String, default: "local" },
  maxDays: { type: Number, default: 0 },
  maxSize: { type: Number, default: 0 },
});
defineEmits([
  "update:channel",
  "update:storage",
  "update:maxDays",
  "update:maxSize",
]);
</script>
