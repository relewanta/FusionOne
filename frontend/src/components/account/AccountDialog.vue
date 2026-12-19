<template>
  <dialog
    ref="dialog"
    class="account-ui ac-dialog"
    :aria-label="title"
    @cancel.prevent="close"
    @click="backdrop"
  >
    <div class="ac-dialog-inner">
      <header class="ac-between">
        <h2>{{ title }}</h2>
        <button
          class="ac-icon-button"
          aria-label="Закрыть окно"
          :disabled="busy"
          @click="close"
        >
          <AppIcon name="x" />
        </button>
      </header>
      <slot />
    </div>
  </dialog>
</template>
<script setup>
import { ref, watch, onUnmounted } from "vue";
import AppIcon from "@/miniapp/components/AppIcon.vue";
const props = defineProps({
  modelValue: Boolean,
  title: String,
  busy: Boolean,
});
const emit = defineEmits(["update:modelValue"]);
const dialog = ref(null);
let oldOverflow = "";
const close = () => {
  if (!props.busy) emit("update:modelValue", false);
};
const backdrop = (e) => {
  if (e.target === dialog.value) {
    const r = dialog.value.getBoundingClientRect();
    if (
      e.clientX < r.left ||
      e.clientX > r.right ||
      e.clientY < r.top ||
      e.clientY > r.bottom
    )
      close();
  }
};
watch(
  () => props.modelValue,
  (open) => {
    if (open) {
      oldOverflow = document.body.style.overflow;
      dialog.value?.showModal();
      document.body.style.overflow = "hidden";
    } else {
      dialog.value?.close();
      document.body.style.overflow = oldOverflow;
    }
  },
  { flush: "post" },
);
onUnmounted(() => {
  if (dialog.value?.open) document.body.style.overflow = oldOverflow;
});
</script>
