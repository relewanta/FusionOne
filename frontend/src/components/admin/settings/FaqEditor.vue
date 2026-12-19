<template>
  <div class="faq-editor">
    <div class="faq-tools">
      <p>
        {{ items.length }}
        {{ plural(items.length, 'вопрос', 'вопроса', 'вопросов') }} · обычный
        текст, без HTML
      </p>
      <button
        type="button"
        class="ad-button ad-secondary"
        :aria-pressed="preview"
        @click="preview = !preview"
      >
        {{ preview ? 'Редактировать' : 'Предпросмотр' }}
      </button>
    </div>
    <div v-if="preview" class="faq-preview">
      <AnimatedDisclosure
        v-for="(item, index) in items"
        :key="index"
        :title="item.q || 'Новый вопрос'"
        ><p class="faq-answer">
          {{ item.a || 'Ответ пока не заполнен.' }}
        </p></AnimatedDisclosure
      >
      <p v-if="!items.length" class="ad-caption">
        Вопросов пока нет. Добавьте первый в редакторе.
      </p>
    </div>
    <template v-else>
      <div v-for="(item, index) in items" :key="index" class="faq-edit-item">
        <div class="faq-item-actions">
          <strong>Вопрос {{ index + 1 }}</strong
          ><button
            type="button"
            :disabled="index === 0"
            :aria-label="`Поднять вопрос ${index + 1}`"
            @click="move(index, -1)"
          >
            ↑</button
          ><button
            type="button"
            :disabled="index === items.length - 1"
            :aria-label="`Опустить вопрос ${index + 1}`"
            @click="move(index, 1)"
          >
            ↓</button
          ><button
            type="button"
            :aria-label="`Удалить вопрос ${index + 1}`"
            @click="items.splice(index, 1)"
          >
            <AdminIcon name="trash" :size="17" />
          </button>
        </div>
        <label class="faq-field"
          >Вопрос<input
            v-model="item.q"
            type="text"
            placeholder="Например, как подключить другое устройство?"
        /></label>
        <label class="faq-field"
          >Ответ<textarea
            v-model="item.a"
            rows="4"
            placeholder="Объясните просто и по шагам"
          ></textarea>
        </label>
      </div>
      <button
        type="button"
        class="ad-button ad-secondary"
        @click="items.push({ q: '', a: '' })"
      >
        <AdminIcon name="plus" :size="18" />Добавить вопрос
      </button>
    </template>
  </div>
</template>
<script setup>
import { ref, watch, nextTick } from 'vue'
import AdminIcon from '@/components/admin/shared/AdminIcon.vue'
import AnimatedDisclosure from '@/miniapp/components/AnimatedDisclosure.vue'
import { plural } from '@/shared/lib/format'
import { parseFaq, serializeFaq } from '@/features/help/content'
const props = defineProps({ modelValue: { type: String, default: '' } })
const emit = defineEmits(['update:modelValue'])
const items = ref([]),
  preview = ref(false)
let parsing = false
watch(
  () => props.modelValue,
  (value) => {
    if (value === serializeFaq(items.value)) return
    parsing = true
    const parsed = parseFaq(value)
    items.value = parsed.items
    nextTick(() => {
      parsing = false
    })
  },
  { immediate: true },
)
watch(
  items,
  () => {
    if (!parsing) emit('update:modelValue', serializeFaq(items.value))
  },
  { deep: true },
)
function move(index, delta) {
  const next = index + delta
  if (next < 0 || next >= items.value.length) return
  const [item] = items.value.splice(index, 1)
  items.value.splice(next, 0, item)
}
</script>
<style scoped>
.faq-editor {
  display: grid;
  gap: 22px;
  min-width: 0;
}
.faq-tools {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.faq-tools p {
  font-size: 12px;
  color: var(--ad-muted);
}
.faq-field {
  display: grid;
  gap: 8px;
  font-size: 12px;
  color: var(--ad-muted);
  min-width: 0;
}
.faq-field :is(input, textarea) {
  width: 100%;
  min-width: 0;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: var(--admin-kit-radius-md, 12px);
  background: rgba(12, 13, 16, 0.72);
  color: var(--admin-kit-text, var(--ad-text));
  padding: 13px;
  font-size: 14px;
  line-height: 1.65;
  resize: vertical;
}
.faq-field :is(input, textarea):focus {
  outline: 2px solid var(--admin-kit-accent, var(--ad-blue));
  outline-offset: 2px;
}
.faq-edit-item {
  display: grid;
  gap: 16px;
  padding: 20px;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  background: var(--admin-kit-card, var(--ad-surface));
  border-radius: var(--admin-kit-radius-lg, 14px);
}
.faq-item-actions {
  display: flex;
  gap: 6px;
  align-items: center;
}
.faq-item-actions strong {
  flex: 1;
  font-size: 13px;
}
.faq-item-actions button {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: 11px;
}
.faq-item-actions button:disabled {
  opacity: 0.25;
}
.faq-preview {
  --m-line: var(--admin-kit-line, var(--ad-line));
  --m-muted: var(--admin-kit-muted, var(--ad-muted));
  --m-faint: var(--admin-kit-dim, var(--ad-muted));
  --m-link: var(--admin-kit-accent, var(--ad-blue));
  --m-ease: cubic-bezier(0.22, 1, 0.36, 1);
}
.faq-answer {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.8;
  color: var(--ad-muted);
  font-size: 14px;
}
.faq-preview .faq-answer {
  margin: 0;
}
</style>
