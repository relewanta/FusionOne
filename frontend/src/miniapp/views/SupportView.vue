<template>
  <div class="m-page m-stack">
    <header>
      <h1 class="m-title">Помощь</h1>
      <p class="m-sub">Разберёмся вместе.</p>
    </header>
    <button class="m-support-entry" type="button" @click="openChat">
      <span class="m-support-entry-icon"
        ><AppIcon name="message" :size="25" /></span
      ><span
        ><strong>{{
          state.unread_count
            ? 'Есть ответ от поддержки'
            : state.ticket_status
              ? 'Переписка с поддержкой'
              : 'Написать в поддержку'
        }}</strong
        ><small>{{
          state.ticket_status
            ? 'Все сообщения и вложения — в одном чате'
            : 'Поможем с подключением, оплатой и подпиской'
        }}</small></span
      ><span v-if="state.unread_count" class="support-unread-count">{{
        state.unread_count > 99 ? '99+' : state.unread_count
      }}</span
      >
    </button>
    <section class="m-card rounded-[22px] p-5">
      <div class="m-tile t-blue w-12 h-12 rounded-2xl mb-4">
        <AppIcon name="chat" :size="24" />
      </div>
      <h2 class="text-lg font-semibold">Не получается подключиться?</h2>
      <p class="m-sub">
        Пройдите короткую настройку: установите приложение, добавьте подписку и
        включите VPN.
      </p>
      <button
        @click="router.push('/setup')"
        class="m-btn-primary w-full rounded-2xl mt-5"
      >
        Открыть инструкцию
      </button>
    </section>
    <section
      v-if="faqEnabled && (questions.length || faqLoading || faqError)"
      aria-label="Частые вопросы"
    >
      <h2 class="text-base font-semibold mb-3">Частые вопросы</h2>
      <p v-if="faqLoading && !questions.length" class="m-note" role="status">
        Загружаем вопросы…
      </p>
      <p v-if="faqError" class="m-note" role="status">
        {{ faqError }}
        <button type="button" class="underline" @click="refreshFaq">
          Повторить
        </button>
      </p>
      <div class="help-questions">
        <AnimatedDisclosure
          v-for="item in questions"
          :key="item.q"
          :title="item.q"
          ><p style="white-space: pre-wrap">{{ item.a }}</p></AnimatedDisclosure
        >
      </div>
    </section>
    <button
      v-if="config?.support_url"
      @click="contactSupport"
      class="m-btn-ghost w-full rounded-2xl"
    >
      <AppIcon name="message" :size="20" />Открыть бот поддержки
    </button>
    <p v-if="error" class="m-note" role="alert">
      Не удалось загрузить контакты.
      <button @click="load" class="underline">Повторить</button>
    </p>
  </div>
</template>
<script setup>
import { useSupportInbox } from '@/composables/useSupportInbox'
const { state } = useSupportInbox()
const openChat = () => window.dispatchEvent(new Event('fusion:open-support'))
import { useFaq } from '@/features/help/useFaq'
import AnimatedDisclosure from '../components/AnimatedDisclosure.vue'
import { computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useMiniappData } from '../composables/useMiniappData'
import { openExternal } from '../composables/useTelegram'
const router = useRouter()
const { config, error, load } = useMiniappData()
const {
  items: questions,
  enabled: faqEnabled,
  loading: faqLoading,
  error: faqError,
  refresh: refreshFaq,
} = useFaq(
  'account',
  computed(() => config.value?.account_faq_text),
  computed(() => config.value?.account_faq_enabled),
)
const contactSupport = () => {
  const url = config.value?.support_url
  const tg = window.Telegram?.WebApp
  if (url?.startsWith('https://t.me/') && tg?.openTelegramLink)
    tg.openTelegramLink(url)
  else openExternal(url)
}
onMounted(load)
</script>
<style scoped>
.m-support-entry {
  display: flex;
  align-items: center;
  gap: 13px;
  width: 100%;
  padding: 18px;
  border: 1px solid #a9d6fb2a;
  border-radius: 20px;
  background: linear-gradient(130deg, #3557733d, #1b222a);
  text-align: left;
}
.m-support-entry > span:nth-child(2) {
  flex: 1;
  min-width: 0;
}
.m-support-entry strong {
  font-size: 16px;
  line-height: 1.4;
  display: block;
}
.m-support-entry small {
  display: block;
  margin-top: 5px;
  font-size: 13px;
  line-height: 1.5;
  color: var(--m-muted);
}
.m-support-entry-icon {
  display: grid;
  place-items: center;
  width: 46px;
  height: 46px;
  border-radius: 15px;
  background: #b9dcf518;
  color: #c7e7ff;
  flex: none;
}
.faq + .faq {
  border-top: 1px solid var(--m-line);
}
.faq summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 18px;
  font-size: 14px;
  font-weight: 500;
  list-style: none;
}
.faq summary::-webkit-details-marker {
  display: none;
}
.faq summary svg {
  flex-shrink: 0;
  color: var(--m-muted);
}
.faq[open] summary svg {
  transform: rotate(45deg);
}
.faq p {
  padding: 0 18px 18px;
  color: var(--m-muted);
  line-height: 1.65;
  font-size: 14px;
}
</style>
