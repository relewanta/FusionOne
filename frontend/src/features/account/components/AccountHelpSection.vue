<template>
  <section class="ac-card ac-help-strip">
    <span class="ac-tile"><AppIcon name="message" :size="25" /></span>
    <div>
      <h2>
        {{
          supportState.ticket_status
            ? 'Ваш разговор с поддержкой'
            : 'Поможем с вашим вопросом'
        }}
      </h2>
      <p>Напишите, что не получается. При необходимости приложите скриншот.</p>
    </div>
    <button class="ac-button ac-primary" @click="$emit('support')">
      {{
        supportState.ticket_status
          ? 'Открыть переписку'
          : 'Написать в поддержку'
      }}
    </button>
  </section>
  <p v-if="supportStateError" class="ac-note" role="status">
    {{ supportStateError }} Откройте чат для проверки.
  </p>
  <RouterLink to="/guides" class="ac-help-guide">
    <span class="ac-help-guide-icon"
      ><AppIcon name="devices" :size="20"
    /></span>
    <span class="ac-help-guide-copy">
      <strong>Инструкции по настройке</strong>
      <small>Пошагово для телефона и компьютера</small>
    </span>
    <span class="ac-help-guide-arrow" aria-hidden="true"
      ><AppIcon name="arrow-right" :size="18"
    /></span>
  </RouterLink>
  <section
    v-if="questions.length || faqLoading || faqError"
    class="ac-card ac-help-faq"
  >
    <div v-if="faqEnabled" class="account-faq" aria-label="Частые вопросы">
      <h2 v-if="questions.length || faqLoading || faqError">Частые вопросы</h2>
      <p v-if="faqLoading && !questions.length" class="ac-note" role="status">
        Загружаем вопросы…
      </p>
      <p v-if="faqError" class="ac-note" role="status">
        {{ faqError }}
        <button type="button" @click="refreshFaq">Повторить</button>
      </p>
      <AnimatedDisclosure
        v-for="item in questions"
        :key="item.q"
        :title="item.q"
        ><p style="white-space: pre-wrap">{{ item.a }}</p></AnimatedDisclosure
      >
    </div>
  </section>
</template>
<script setup>
import { computed } from 'vue'
import { useFaq } from '@/features/help/useFaq'
import AnimatedDisclosure from '@/miniapp/components/AnimatedDisclosure.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
const props = defineProps({
  supportState: { type: Object, required: true },
  supportStateError: String,
  accountFaqText: { type: String, default: '' },
  accountFaqEnabled: { type: Boolean, default: false },
})
const {
  items: questions,
  enabled: faqEnabled,
  loading: faqLoading,
  error: faqError,
  refresh: refreshFaq,
} = useFaq(
  'account',
  computed(() => props.accountFaqText),
  computed(() => props.accountFaqEnabled),
)
defineEmits(['support'])
</script>

<style scoped>
.ac-help-guide {
  display: flex;
  min-height: 82px;
  align-items: center;
  gap: 14px;
  padding: 15px 17px;
  border: 1.5px solid #171717;
  border-radius: 16px;
  color: #171717;
  background: #e9edff;
  box-shadow: 0 4px 0 #171717;
  text-decoration: none;
  transition:
    transform 150ms ease,
    box-shadow 150ms ease;
}
.ac-help-guide-icon {
  display: grid;
  width: 42px;
  height: 42px;
  flex: none;
  place-items: center;
  border: 1.5px solid #171717;
  border-radius: 13px;
  color: #3f5ed1;
  background: #fff;
}
.ac-help-guide-copy {
  display: grid;
  min-width: 0;
  gap: 4px;
  flex: 1;
}
.ac-help-guide-copy strong {
  font-size: 15px;
  font-weight: 850;
}
.ac-help-guide-copy small {
  color: #5b5e68;
  font-size: 12px;
  line-height: 1.4;
}
.ac-help-guide-arrow {
  flex: none;
  color: #3f5ed1;
}
@media (hover: hover) and (pointer: fine) {
  .ac-help-guide:hover {
    box-shadow: 0 6px 0 #171717;
    transform: translateY(-2px);
  }
}
@media (max-width: 560px) {
  .ac-help-guide {
    min-height: 74px;
    padding: 13px 14px;
  }
  .ac-help-guide-copy strong {
    font-size: 14px;
  }
}
</style>
