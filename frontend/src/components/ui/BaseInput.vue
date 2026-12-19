<template>
  <div class="flex flex-col gap-1.5 w-full text-left">
    <div
      v-if="label || $slots.labelExtra"
      class="flex items-center justify-between px-0.5"
    >
      <label :for="inputId" class="text-[13px] font-medium text-slate-400">
        {{ label }}
        <span v-if="required" aria-hidden="true" class="text-rose-500 ml-0.5">*</span>
      </label>
      <slot name="labelExtra"></slot>
    </div>

    <div
      class="relative flex items-center rounded-xl bg-[#0A0A0A] border transition-all duration-200"
      :class="[
        error
          ? 'border-rose-500/50 focus-within:border-rose-500 focus-within:ring-1 focus-within:ring-rose-500/50'
          : 'border-white/[0.08] hover:border-white/[0.15] focus-within:border-white/[0.3] focus-within:ring-1 focus-within:ring-white/[0.1]',
        disabled ? 'opacity-50 pointer-events-none bg-white/[0.02]' : '',
      ]"
    >
      <div
        v-if="icon"
        class="pl-3.5 flex items-center justify-center text-slate-500 pointer-events-none shrink-0"
      >
        <AdminIcon class="ph-bold text-lg" :class="icon" :name="icon" />
      </div>

      <input
        :id="inputId"
        :name="name"
        :type="type"
        :value="modelValue"
        :placeholder="placeholder"
        :disabled="disabled"
        :required="required"
        :inputmode="inputmode"
        :maxlength="maxlength"
        :minlength="minlength"
        :pattern="pattern"
        :autocomplete="autocomplete"
        :aria-invalid="error ? true : undefined"
        :aria-describedby="
          error ? inputId + '-error' : hint ? inputId + '-hint' : undefined
        "
        class="w-full bg-transparent text-white outline-none transition-all placeholder:text-slate-600 disabled:cursor-not-allowed"
        :class="[
          sizeClass,
          icon ? 'pl-2.5' : 'pl-3.5',
          clearable && modelValue ? 'pr-10' : 'pr-3.5',
          mono ? 'font-mono text-[13px]' : 'font-sans text-[14px]',
        ]"
        @input="$emit('update:modelValue', $event.target.value)"
        @blur="$emit('blur', $event)"
        @focus="$emit('focus', $event)"
        @keydown.enter="$emit('enter', $event)"
      />

      <button
        v-if="clearable && modelValue"
        type="button"
        @click="$emit('update:modelValue', '')"
        class="absolute right-2 w-8 h-8 flex items-center justify-center text-slate-500 hover:text-white transition-colors rounded-lg"
        aria-label="Очистить"
      >
        <AdminIcon class="ph-bold ph-x text-sm" name="ph-x" />
      </button>

      <div v-if="$slots.suffix" class="pr-3 flex items-center shrink-0">
        <slot name="suffix"></slot>
      </div>
    </div>

    <span
      v-if="error"
      :id="inputId + '-error'"
      class="text-xs text-rose-500 font-medium px-0.5"
      >{{ error }}</span
    >
    <span
      v-else-if="hint"
      :id="inputId + '-hint'"
      class="text-xs text-slate-500 px-0.5 leading-relaxed"
      >{{ hint }}</span
    >
  </div>
</template>

<script setup>
import AdminIcon from '@/components/admin/shared/AdminIcon.vue'
import { computed, getCurrentInstance } from 'vue'

const props = defineProps({
  modelValue: { type: [String, Number], default: '' },
  name: { type: String, default: undefined },
  label: { type: String, default: '' },
  placeholder: { type: String, default: '' },
  type: { type: String, default: 'text' },
  size: { type: String, default: 'md' },
  icon: { type: String, default: '' },
  error: { type: String, default: '' },
  hint: { type: String, default: '' },
  mono: { type: Boolean, default: false },
  required: { type: Boolean, default: false },
  disabled: { type: Boolean, default: false },
  clearable: { type: Boolean, default: false },
  maxlength: { type: [String, Number], default: undefined },
  minlength: { type: [String, Number], default: undefined },
  pattern: { type: String, default: undefined },
  inputmode: { type: String, default: undefined },
  autocomplete: { type: String, default: undefined },
})

defineEmits(['update:modelValue', 'blur', 'focus', 'enter'])

const instance = getCurrentInstance()
const inputId = computed(() => `input-${instance?.uid || Date.now()}`)

const sizeClass = computed(() => {
  switch (props.size) {
    case 'sm':
      return 'min-h-[40px] sm:min-h-[36px] py-1.5'
    case 'lg':
      return 'min-h-[52px] sm:min-h-[48px] py-3'
    case 'md':
    default:
      return 'min-h-[44px] sm:min-h-[40px] py-2'
  }
})
</script>
