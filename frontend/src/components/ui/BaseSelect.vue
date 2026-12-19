<template>
  <div class="flex flex-col gap-1.5 w-full text-left">
    <label
      v-if="label"
      :for="selectID"
      class="text-[13px] font-medium text-slate-400 px-0.5"
    >
      {{ label }}
    </label>

    <div
      class="relative flex items-center rounded-xl bg-[#0A0A0A] border border-white/[0.08] hover:border-white/[0.15] focus-within:border-white focus-within:ring-1 focus-within:ring-white/[0.1] transition-all duration-200"
      :class="disabled ? 'opacity-50 pointer-events-none bg-white/[0.02]' : ''"
    >
      <div
        v-if="icon"
        class="pl-3.5 flex items-center justify-center text-slate-500 pointer-events-none shrink-0"
      >
        <AdminIcon class="ph-bold text-lg" :class="icon" :name="icon" />
      </div>

      <select
        :id="selectID"
        :aria-describedby="hint ? selectID + '-hint' : undefined"
        :value="modelValue"
        :disabled="disabled"
        class="w-full min-h-[44px] sm:min-h-[40px] bg-transparent text-white text-[14px] sm:text-[13px] outline-none transition-all appearance-none cursor-pointer pr-10"
        :class="[icon ? 'pl-2.5' : 'pl-3.5']"
        @change="$emit('update:modelValue', $event.target.value)"
      >
        <slot>
          <option
            v-for="opt in options"
            :key="opt.value ?? opt"
            :value="opt.value ?? opt"
            class="bg-[#121212] text-white"
          >
            {{ opt.label ?? opt }}
          </option>
        </slot>
      </select>

      <div
        class="absolute right-3 flex items-center justify-center pointer-events-none text-slate-500"
      >
        <AdminIcon class="ph-bold ph-caret-down text-sm" name="ph-caret-down" />
      </div>
    </div>

    <span
      v-if="hint"
      :id="selectID + '-hint'"
      class="text-xs text-slate-500 px-0.5 leading-relaxed"
      >{{ hint }}</span
    >
  </div>
</template>

<script setup>
import AdminIcon from "@/components/admin/shared/AdminIcon.vue";
import { getCurrentInstance } from "vue";
const selectID = "select-" + getCurrentInstance().uid;
defineProps({
  modelValue: { type: [String, Number], default: "" },
  label: { type: String, default: "" },
  options: { type: Array, default: () => [] },
  icon: { type: String, default: "" },
  hint: { type: String, default: "" },
  disabled: { type: Boolean, default: false },
});

defineEmits(["update:modelValue"]);
</script>
