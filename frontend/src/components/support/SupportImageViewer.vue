<template>
  <Teleport to="body"
    ><div
      v-if="modelValue"
      class="support-image-backdrop"
      :style="viewport"
      @click.self="close"
    >
      <section
        ref="panel"
        class="support-image-dialog"
        role="dialog"
        aria-modal="true"
        aria-label="Изображение в переписке"
        tabindex="-1"
      >
        <header>
          <strong>Изображение</strong>
          <SupportDownload
            :src="modelValue"
            label="Скачать изображение"
            icon-only
          />
          <button type="button" aria-label="Закрыть изображение" @click="close">
            <AppIcon name="x" :size="23" />
          </button>
        </header>
        <div class="support-image-content">
          <SupportZoomImage :key="modelValue" :src="modelValue" expanded />
        </div>
      </section></div
  ></Teleport>
</template>
<script setup>
import { ref, watch, onBeforeUnmount } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import SupportZoomImage from './SupportZoomImage.vue'
import SupportDownload from './SupportDownload.vue'
import { useOverlay } from '@/composables/useOverlay'
import { useSupportViewport } from '@/composables/useSupportViewport'
const props = defineProps({ modelValue: String }),
  emit = defineEmits(['update:modelValue']),
  panel = ref(null),
  viewport = useSupportViewport()
const close = () => emit('update:modelValue', '')
useOverlay(() => !!props.modelValue, panel, close)
watch(
  () => props.modelValue,
  (open) => document.body.classList.toggle('support-image-open', !!open),
)
onBeforeUnmount(() => document.body.classList.remove('support-image-open'))
</script>
<style>
body.modal-open.support-image-open {
  touch-action: auto;
}
.support-image-backdrop {
  position: fixed;
  inset-inline: 0;
  top: var(--support-top, 0px);
  height: var(--support-height, 100dvh);
  display: flex;
  align-items: center;
  justify-content: center;
  background: #080e16ed;
  z-index: 270;
  padding: 12px;
}
.support-image-dialog {
  display: flex;
  flex-direction: column;
  width: min(100%, 1050px);
  height: 100%;
  max-height: 1100px;
  min-height: 0;
  color: #eaf4ff;
  outline: 0;
}
.support-image-dialog header {
  display: flex;
  align-items: center;
  gap: 15px;
  padding: 4px 0 12px;
  flex: none;
}
.support-image-dialog strong {
  font: 550 15px system-ui;
  flex: 1;
}
.support-image-dialog > header button {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  flex: none;
  border: 1px solid #ffffff25;
  border-radius: 50%;
  color: inherit;
  background: #ffffff0c;
}
.support-image-dialog > header button:focus-visible {
  outline: 2px solid #c7e7fc;
  outline-offset: 3px;
}
.support-image-content {
  flex: 1;
  min-height: 0;
  overflow: hidden;
  display: flex;
  align-items: center;
  justify-content: center;
  overscroll-behavior: contain;
}
</style>
