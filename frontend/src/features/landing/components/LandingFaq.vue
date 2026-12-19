<template>
  <section
    class="section faq-section"
    id="faq"
    aria-labelledby="questions-title"
  >
    <div class="wrap faq-grid">
      <div class="faq-copy">
        <h2 class="section-title" id="questions-title">
          {{ items.length ? 'Вопросы о подключении' : 'Помощь и инструкции' }}
        </h2>
        <p class="section-lead">
          {{
            items.length
              ? 'Ответы на частые вопросы о подписке и настройке.'
              : 'Откройте инструкцию для своего устройства или напишите в поддержку.'
          }}
        </p>
      </div>

      <div class="faq-content-area">
        <p v-if="loading && !items.length" class="section-lead" role="status">
          Загружаем ответы…
        </p>
        <p v-else-if="error" class="faq-error" role="status">
          {{ error }}
          <button type="button" class="text-link" @click="refresh">
            Загрузить ещё раз
          </button>
        </p>
        <div v-else-if="items.length" class="faq-list">
          <article
            v-for="(item, index) in items"
            :key="item.question"
            class="faq-item"
          >
            <h3>
              <button
                :id="`faq-button-${index}`"
                type="button"
                :aria-expanded="openIndex === index"
                :aria-controls="`faq-answer-${index}`"
                @click="openIndex = openIndex === index ? null : index"
              >
                <span>{{ item.question }}</span><span
                  class="faq-plus"
                  aria-hidden="true"
                />
              </button>
            </h3>
            <div
              :id="`faq-answer-${index}`"
              class="faq-answer"
              role="region"
              :aria-labelledby="`faq-button-${index}`"
              :aria-hidden="openIndex !== index"
              :inert="openIndex !== index"
              @transitionend.self="$emit('layout')"
            >
              <div>
                <p class="faq-content">{{ item.answer }}</p>
              </div>
            </div>
          </article>
        </div>
        <div v-else class="help-links">
          <RouterLink to="/guides" class="help-link">
            <LandingIcon name="book" /><span
              ><strong>Открыть инструкции</strong
              ><small
                >Пошаговая настройка для поддерживаемых устройств</small
              ></span
            ><LandingIcon name="arrow-up" />
          </RouterLink>
          <SiteLink
            site="user"
            to="/dashboard?section=help&chat=1"
            class="help-link"
          >
            <LandingIcon name="chat" /><span
              ><strong>Написать в поддержку</strong
              ><small>Вопросы по подключению, оплате и подписке</small></span
            ><LandingIcon name="arrow-up" />
          </SiteLink>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, ref, watch, nextTick } from 'vue'
import { RouterLink } from 'vue-router'
import SiteLink from '@/components/SiteLink.vue'
import LandingIcon from './LandingIcon.vue'
import { useFaq } from '@/features/help/useFaq'

const props = defineProps({ extra: { type: String, default: '' } })
const emit = defineEmits(['layout'])
const openIndex = ref(null)
const {
  items: questions,
  error,
  loading,
  refresh,
} = useFaq(
  'landing',
  computed(() => props.extra),
)
const items = computed(() =>
  questions.value.map((item) => ({ question: item.q, answer: item.a })),
)

watch(items, async () => {
  openIndex.value = null
  await nextTick()
  emit('layout')
})
watch(openIndex, async () => {
  await nextTick()
  emit('layout')
})
</script>
