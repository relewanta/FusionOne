<template>
  <div class="flex flex-col gap-5">
    <BaseInput
      :model-value="revision"
      label="Редакция документов"
      placeholder="Например, 2026-10-v1"
      @update:model-value="$emit('update:revision', $event)"
    />
    <p class="ad-caption">
      Меняйте редакцию при обновлении текста документов, даже если ссылки
      прежние. Пользователи подтвердят новую редакцию при следующем входе.
      Пробный период повторно не выдаётся.
    </p>
    <BaseInput
      :model-value="termsUrl"
      type="url"
      label="Пользовательское соглашение (Terms of Service)"
      placeholder="https://..."
      icon="ph-link"
      mono
      @update:model-value="$emit('update:termsUrl', $event)"
    />
    <BaseInput
      :model-value="rulesUrl"
      type="url"
      label="Правила использования сервиса"
      placeholder="https://..."
      icon="ph-link"
      mono
      @update:model-value="$emit('update:rulesUrl', $event)"
    />
    <BaseInput
      :model-value="privacyUrl"
      type="url"
      label="Политика конфиденциальности (Privacy Policy)"
      placeholder="https://..."
      icon="ph-link"
      mono
      @update:model-value="$emit('update:privacyUrl', $event)"
    />
    <p class="ad-caption">
      Ссылки публикуются после нажатия «Сохранить конфигурацию».
      Для продолжения работы пользователям нужны соглашение и политика.
    </p>
  </div>
</template>

<script setup>
import BaseInput from '@/components/ui/BaseInput.vue'

defineProps({
  revision: { type: String, default: '1' },
  termsUrl: { type: String, default: '' },
  rulesUrl: { type: String, default: '' },
  privacyUrl: { type: String, default: '' },
})
defineEmits([
  'update:revision',
  'update:termsUrl',
  'update:rulesUrl',
  'update:privacyUrl',
])
</script>
