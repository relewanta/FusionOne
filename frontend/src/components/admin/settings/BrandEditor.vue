<template>
  <div class="flex flex-col gap-3">
    <BaseInput
      :model-value="modelValue"
      label="Название сервиса (публичный бренд)"
      placeholder="КАЛИТКА VPN"
      hint="Отображается в шапке лендинга, в боте и на страницах оплаты."
      @update:model-value="$emit('update:modelValue', $event)"
    />
  </div>
</template>

<script setup>
import BaseInput from '@/components/ui/BaseInput.vue'

defineProps({ modelValue: { type: String, default: 'КАЛИТКА VPN' } })
defineEmits(['update:modelValue'])
</script>
