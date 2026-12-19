<template>
  <details
    ref="details"
    class="m-disclosure"
    :class="{ 'profile-panel': card }"
  >
    <summary
      :aria-expanded="target"
      :aria-controls="id"
      @click.prevent="toggle"
    >
      <AppIcon
        v-if="icon"
        :name="icon"
        :size="20"
        class="disclosure-icon"
      /><span class="disclosure-copy"
        ><span>{{ title }}</span
        ><small v-if="subtitle">{{ subtitle }}</small></span
      ><AppIcon name="plus" :size="18" class="disclosure-toggle" />
    </summary>
    <div :id="id" ref="body" class="disclosure-body"><slot /></div>
  </details>
</template>
<script setup>
import { ref, watch, onMounted, onBeforeUnmount } from 'vue'
import AppIcon from './AppIcon.vue'
import { tween, settle, motionPreference } from './numberMotion'
const props = defineProps({
  title: { type: String, required: true },
  subtitle: String,
  icon: String,
  card: Boolean,
  modelValue: Boolean,
})
const emit = defineEmits(['update:modelValue'])
const details = ref(null),
  body = ref(null),
  target = ref(false),
  id = 'faq-' + Math.random().toString(36).slice(2)
let cycle = 0
function finish() {
  const el = details.value
  if (!el) return
  cycle++
  el.getAnimations({ subtree: true }).forEach((a) => a.cancel())
  el.open = target.value
  el.style.height = ''
}
function toggle() {
  const el = details.value,
    summary = el.querySelector('summary'),
    current = el.getBoundingClientRect().height
  const opacity = Number(getComputedStyle(body.value).opacity),
    revision = ++cycle
  target.value = !target.value
  emit('update:modelValue', target.value)
  el.getAnimations({ subtree: true }).forEach((a) => a.cancel())
  if (motionPreference.matches) {
    finish()
    return
  }
  el.open = true
  el.style.height = ''
  const end = target.value
    ? el.getBoundingClientRect().height
    : summary.getBoundingClientRect().height +
      parseFloat(getComputedStyle(el).borderTopWidth || 0) +
      parseFloat(getComputedStyle(el).borderBottomWidth || 0)
  el.style.height = current + 'px'
  const height = tween(
    el,
    [{ height: current + 'px' }, { height: end + 'px' }],
    { duration: 280 },
  )
  const fade = tween(
    body.value,
    [
      {
        opacity: target.value ? Math.min(opacity, 0.45) : opacity,
        transform: 'translateY(0)',
      },
      {
        opacity: target.value ? 1 : 0,
        transform: target.value ? 'translateY(0)' : 'translateY(-3px)',
      },
    ],
    { duration: target.value ? 230 : 180, fill: 'forwards' },
  )
  settle([height, fade]).then(() => {
    if (cycle === revision) finish()
  })
}
watch(
  () => props.modelValue,
  (value) => {
    if (Boolean(value) !== target.value) toggle()
  },
)
let observer,
  bodyWidth = 0
const preference = () => {
  if (motionPreference.matches) finish()
}
onMounted(() => {
  if (props.modelValue && !target.value) toggle()
  motionPreference.addEventListener('change', preference)
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver((entries) => {
      const width = entries[0]?.contentRect.width || 0
      if (
        bodyWidth > 0 &&
        width > 0 &&
        Math.abs(width - bodyWidth) > 1 &&
        details.value?.style.height
      )
        finish()
      if (width > 0) bodyWidth = width
    })
    observer.observe(body.value)
  }
})
onBeforeUnmount(() => {
  observer?.disconnect()
  motionPreference.removeEventListener('change', preference)
  finish()
})
</script>
<style scoped>
.m-disclosure {
  overflow: hidden;
  border-bottom: 1px solid var(--m-line, #c2e3ff20);
}
summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
  min-height: 66px;
  padding: 19px 0;
  list-style: none;
  font-size: 15px;
  font-weight: 550;
  cursor: pointer;
}
summary::-webkit-details-marker {
  display: none;
}
summary svg {
  flex-shrink: 0;
  color: var(--m-faint, #8c9baa);
  transition:
    transform 280ms var(--m-ease, cubic-bezier(0.22, 1, 0.36, 1)),
    color 200ms;
}
summary[aria-expanded='true'] .disclosure-toggle {
  transform: rotate(45deg);
  color: var(--m-link, #c2e3ff);
}
.disclosure-body {
  padding-bottom: 22px;
  font-size: 14px;
  line-height: 1.7;
  color: var(--m-muted, #a3aab7);
}
.disclosure-copy {
  flex: 1;
  min-width: 0;
}
.disclosure-copy small {
  display: block;
  margin-top: 5px;
  color: var(--m-muted, var(--ac-muted, #a3aab7));
  font-size: 12px;
  font-weight: 400;
  line-height: 1.5;
}
.profile-panel {
  border: 1px solid var(--m-line, var(--ac-line, #ffffff18));
  border-radius: 20px;
  background: var(--m-surface, var(--ac-surface, #1a2028));
  color: inherit;
  min-width: 0;
  max-width: 100%;
}
.profile-panel summary {
  padding: 18px;
  min-height: 74px;
  gap: 14px;
  font-size: 15px;
  line-height: 1.4;
}
.profile-panel .disclosure-icon {
  color: #b9d4e9;
  flex: none;
}
.profile-panel .disclosure-body {
  padding: 0 18px 18px;
}
.profile-panel summary:focus-visible {
  outline: 2px solid #9bc7e9;
  outline-offset: -4px;
  border-radius: 20px;
}
@media (prefers-reduced-motion: reduce) {
  summary svg {
    transition: none;
  }
}
</style>
