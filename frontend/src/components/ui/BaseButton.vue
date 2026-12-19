<template>
  <button
    :type="type"
    :disabled="disabled || loading"
    :aria-disabled="disabled || loading"
    :aria-busy="loading"
    class="inline-flex items-center justify-center transition-all duration-200 select-none outline-none focus-visible:ring-2 focus-visible:ring-offset-2 focus-visible:ring-offset-black disabled:opacity-50 disabled:pointer-events-none active:scale-[0.98]"
    :class="[variantClasses, sizeClasses, block ? 'w-full' : '']"
  >
    <AdminIcon
      v-if="loading"
      class="ph-bold ph-spinner-gap animate-spin shrink-0"
      :class="iconSizeClass"
      :name="iconSizeClass"
    />
    <template v-else>
      <AdminIcon
        v-if="icon"
        class="ph-bold shrink-0"
        :class="[icon, iconSizeClass]"
        :name="[icon, iconSizeClass]"
      />
      <slot></slot>
      <AdminIcon
        v-if="trailingIcon"
        class="ph-bold shrink-0"
        :class="[trailingIcon, iconSizeClass]"
        :name="[trailingIcon, iconSizeClass]"
      />
    </template>
  </button>
</template>

<script setup>
import AdminIcon from "@/components/admin/shared/AdminIcon.vue";
import { computed } from "vue";

const props = defineProps({
  variant: {
    type: String,
    default: "primary", // 'primary' | 'secondary' | 'ghost' | 'danger' | 'emerald'
  },
  size: {
    type: String,
    default: "md", // 'sm' | 'md' | 'lg' | 'icon-sm' | 'icon-md'
  },
  type: {
    type: String,
    default: "button",
  },
  icon: {
    type: String,
    default: "",
  },
  trailingIcon: {
    type: String,
    default: "",
  },
  loading: {
    type: Boolean,
    default: false,
  },
  disabled: {
    type: Boolean,
    default: false,
  },
  block: {
    type: Boolean,
    default: false,
  },
});

const variantClasses = computed(() => {
  switch (props.variant) {
    case "primary":
      return "admin-base-btn-primary font-semibold";
    case "secondary":
      return "admin-base-btn-secondary font-medium border";
    case "danger":
      return "admin-base-btn-danger font-medium border";
    case "emerald":
      return "admin-base-btn-primary font-semibold";
    case "ghost":
      return "admin-base-btn-ghost font-medium";
    default:
      return "admin-base-btn-primary font-semibold";
  }
});

const sizeClasses = computed(() => {
  switch (props.size) {
    case "sm":
      return "min-h-[36px] sm:min-h-[32px] px-3 rounded-lg text-[13px] gap-1.5";
    case "lg":
      return "min-h-[48px] px-6 rounded-xl text-sm gap-2.5";
    case "icon-sm":
      return "w-9 h-9 sm:w-8 sm:h-8 rounded-lg p-0 flex items-center justify-center shrink-0";
    case "icon-md":
      return "w-11 h-11 sm:w-10 sm:h-10 rounded-xl p-0 flex items-center justify-center shrink-0";
    case "md":
    default:
      return "min-h-[44px] sm:min-h-[40px] px-4 rounded-xl text-[14px] gap-2";
  }
});

const iconSizeClass = computed(() => {
  switch (props.size) {
    case "sm":
    case "icon-sm":
      return "text-[14px]";
    case "lg":
      return "text-lg";
    default:
      return "text-base";
  }
});
</script>
