<template>
  <Teleport to="body">
    <Transition name="fade">
      <div
        v-if="modelValue"
        ref="dialog"
        class="fixed inset-0 z-[110] flex items-end sm:items-center justify-center sm:justify-end p-0 sm:p-4 bg-black/80 backdrop-blur-sm"
        @click.self="close"
        role="dialog"
        aria-modal="true"
        :aria-label="title"
        tabindex="-1"
      >
        <div
          class="w-full h-[90dvh] sm:h-auto sm:max-h-[calc(100dvh-2rem)] bg-[#0A0A0A] rounded-t-[32px] sm:rounded-[24px] border-t sm:border border-white/[0.06] shadow-2xl flex flex-col overflow-hidden animate-slide-up sm:animate-slide-left pb-[calc(1rem+env(safe-area-inset-bottom))] sm:pb-0"
          :style="{ width: smWidth, maxWidth: '100%' }"
        >
          <div
            class="w-full flex justify-center pt-3 pb-1 sm:hidden shrink-0"
            @click="close"
          >
            <div class="w-10 h-1.5 bg-white/10 rounded-full"></div>
          </div>

          <div
            class="flex items-center justify-between px-5 py-4 sm:px-6 sm:py-5 shrink-0"
            :class="hideHeaderDivider ? 'border-b-0' : 'border-b border-white/[0.04]'"
          >
            <div class="flex items-center gap-3">
              <div
                v-if="icon"
                class="w-9 h-9 rounded-lg bg-white/[0.04] border border-white/[0.06] flex items-center justify-center text-white"
              >
                <AdminIcon
                  class="ph-bold text-[17px]"
                  :class="icon"
                  :name="icon"
                />
              </div>
              <slot name="title">
                <h3 class="text-[15px] font-semibold text-white">{{ title }}</h3>
              </slot>
            </div>
            <button
              type="button"
              @click="close"
              class="w-10 h-10 -mr-2 sm:mr-0 rounded-xl bg-transparent sm:bg-white/[0.02] hover:bg-white/[0.06] flex items-center justify-center text-slate-500 hover:text-white transition-all shrink-0"
              aria-label="Закрыть"
            >
              <AdminIcon class="ph-bold ph-x text-lg" name="ph-x" />
            </button>
          </div>

          <div
            class="p-5 sm:p-6 overflow-y-auto custom-scrollbar flex flex-col gap-6 flex-1"
          >
            <slot></slot>
          </div>

          <div
            v-if="$slots.footer"
            class="p-5 sm:p-6 border-t border-white/[0.04] bg-[#121212] shrink-0"
          >
            <slot name="footer"></slot>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup>
import AdminIcon from "@/components/admin/shared/AdminIcon.vue";
import { ref } from "vue";
import { useOverlay } from "@/composables/useOverlay";

const props = defineProps({
  modelValue: Boolean,
  title: String,
  icon: String,
  smWidth: { type: String, default: "500px" },
  hideHeaderDivider: { type: Boolean, default: false },
});

const emit = defineEmits(["update:modelValue"]);
const close = () => emit("update:modelValue", false);
const dialog = ref(null);
useOverlay(() => props.modelValue, dialog, close);
</script>

<style scoped>
.animate-slide-left {
  animation: slideLeft 0.3s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}
.animate-slide-up {
  animation: slideUp 0.35s cubic-bezier(0.16, 1, 0.3, 1) forwards;
}

@keyframes slideLeft {
  from {
    transform: translateX(100%);
    opacity: 0;
  }
  to {
    transform: translateX(0);
    opacity: 1;
  }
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
</style>
