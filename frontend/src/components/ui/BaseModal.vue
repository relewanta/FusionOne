<template>
  <Teleport to="body">
    <Transition name="fade">
      <div
        v-if="modelValue"
        ref="dialog"
        class="fixed inset-0 z-[120] flex items-end sm:items-center justify-center p-0 sm:p-6 bg-black/80 backdrop-blur-sm"
        :class="{ 'admin-modal-reduced-effects': reduceEffects }"
        @click.self="close"
        role="dialog"
        aria-modal="true"
        :aria-label="title"
        tabindex="-1"
      >
        <div
          class="relative w-full bg-[#0A0A0A] rounded-t-[32px] sm:rounded-[24px] p-5 sm:p-6 shadow-2xl flex flex-col border-t sm:border border-white/[0.06] text-left max-h-[90dvh] sm:max-h-[calc(100dvh-4rem)] animate-slide-up sm:animate-scale-in pb-[calc(1.5rem+env(safe-area-inset-bottom))] sm:pb-6 pt-3 sm:pt-6"
          :class="[maxWidthClass, panelClass, { 'admin-modal-light': reduceEffects }]"
        >
          <div
            class="w-full flex justify-center pb-4 sm:hidden shrink-0"
            @click="close"
          >
            <div class="w-10 h-1.5 bg-white/10 rounded-full"></div>
          </div>

          <div
            class="flex items-center justify-between border-b border-white/[0.04] pb-4 mb-5 shrink-0"
          >
            <div
              class="flex items-center gap-3 font-semibold text-[15px]"
              :class="iconColor"
            >
              <AdminIcon
                v-if="icon"
                class="ph-bold text-xl sm:text-lg"
                :class="icon"
                :name="icon"
              />
              <span :class="titleColor" class="text-lg sm:text-[15px]">{{
                title
              }}</span>
              <slot name="title-suffix" />
            </div>
            <button
              type="button"
              @click="close"
              class="w-10 h-10 -mr-2 sm:mr-0 flex items-center justify-center text-slate-500 hover:text-white hover:bg-white/[0.06] rounded-xl transition-colors shrink-0"
              aria-label="Закрыть"
              :disabled="busy"
            >
              <AdminIcon class="ph-bold ph-x text-lg" name="ph-x" />
            </button>
          </div>

          <div
            class="min-h-0 overflow-y-auto overscroll-contain custom-scrollbar pr-1 -mr-1 flex flex-col gap-5"
          >
            <slot></slot>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup>
import AdminIcon from "@/components/admin/shared/AdminIcon.vue";
import { computed, ref } from "vue";
import { useOverlay } from "@/composables/useOverlay";

const props = defineProps({
  modelValue: Boolean,
  busy: Boolean,
  title: String,
  icon: String,
  iconColor: { type: String, default: "text-white" },
  titleColor: { type: String, default: "text-white" },
  maxWidth: { type: String, default: "sm" },
  panelClass: { type: String, default: "" },
  autoFocus: { type: Boolean, default: true },
  reduceEffects: { type: Boolean, default: false },
});

const emit = defineEmits(["update:modelValue"]);

const close = () => {
  if (!props.busy) emit("update:modelValue", false);
};
const dialog = ref(null);
useOverlay(() => props.modelValue, dialog, close, {
  autoFocus: props.autoFocus,
});

const maxWidthClass = computed(() => {
  if (props.maxWidth === "xl") return "sm:max-w-4xl";
  if (props.maxWidth === "md") return "sm:max-w-md";
  if (props.maxWidth === "lg") return "sm:max-w-lg";
  return "sm:max-w-sm";
});
</script>

<style scoped>
.animate-slide-up {
  animation: slideUp 0.35s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}
.animate-scale-in {
  animation: scaleIn 0.25s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}
.admin-modal-light {
  animation: adminModalLightEnter 180ms ease-out both;
}
:global(.admin-context [role="dialog"].admin-modal-reduced-effects) {
  backdrop-filter: none !important;
  -webkit-backdrop-filter: none !important;
}
:global(.admin-context [role="dialog"].admin-modal-reduced-effects.fade-enter-active),
:global(.admin-context [role="dialog"].admin-modal-reduced-effects.fade-leave-active) {
  transition: none !important;
  animation: none !important;
}
:global(.admin-context [role="dialog"].admin-modal-reduced-effects > .admin-modal-light) {
  animation: none !important;
  transform: none !important;
}
:global(.admin-context [role="dialog"] > .admin-modal-light) {
  box-shadow: 0 16px 40px rgba(0, 0, 0, .42) !important;
}

@keyframes slideUp {
  from {
    transform: translateY(100%);
    opacity: 0;
  }
  to {
    transform: translateY(0);
    opacity: 1;
  }
}

@keyframes scaleIn {
  from {
    transform: scale(0.97) translateY(8px);
    opacity: 0;
  }
  to {
    transform: scale(1) translateY(0);
    opacity: 1;
  }
}
@keyframes adminModalLightEnter {
  from { transform: translateY(14px); opacity: 0; }
  to { transform: translateY(0); opacity: 1; }
}
</style>
