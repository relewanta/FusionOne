<template>
  <div class="ad-stack">
    <div class="ad-mailing-grid">
      <form class="ad-card ad-mailing-form" @submit.prevent="review">
        <fieldset class="ad-stack" :disabled="loading">
        <div class="ad-mailing-title">
          <h2>Новая рассылка</h2>
          <AdminTooltip label="Кому отправится рассылка">
            Рассылку получат клиенты с включённым аккаунтом и согласием на предложения в настройках уведомлений, даже если подписка истекла. Перед отправкой согласие проверяется повторно. Сервисные сообщения о подписке и оплате настраиваются отдельно в разделе «Уведомления».
          </AdminTooltip>
        </div>
        <label class="ad-label"
          ><span>Текст сообщения · HTML</span
          ><textarea
            aria-label="Текст сообщения · HTML"
            aria-describedby="mailing-text-hint"
            ref="textareaRef"
            v-model="text"
            rows="9"
            maxlength="4096"
            required
            placeholder="Например, новости сервиса или условия акции"
          /><small id="mailing-text-hint"
            >{{ text.length }} / 4096 символов с разметкой</small
          ></label
        >
        <div class="ad-actions">
          <button
            v-for="tag in ['b', 'i', 'code', 'a']"
            :key="tag"
            type="button"
            class="ad-button ad-secondary"
            @click="insertTag(tag)"
          >
            &lt;{{ tag }}&gt;
          </button>
        </div>
        <label class="ad-label"
          ><span>Кнопки · необязательно</span
          ><textarea
            v-model="buttons"
            rows="3"
            maxlength="24000"
            placeholder="Продлить подписку | https://t.me/your_bot"
          /><small
            >Одна кнопка на строку: название | ссылка. Не более 10
            кнопок.</small
          ></label
        >
        <p v-if="validationError" class="ad-inline-error" role="alert">
          {{ validationError }}
        </p>
        <button
          type="submit"
          class="ad-button ad-primary"
          :disabled="loading || !text.trim()"
        >
          <AdminIcon name="eye" :size="17" />Проверить перед отправкой
        </button>
        </fieldset>
      </form>
      <aside class="ad-card ad-mail-preview">
        <div class="ad-mail-preview-title">
          <span class="ad-eyebrow">ПРЕДПРОСМОТР</span>
          <AdminTooltip label="О предпросмотре">
            Оформление в Telegram и email может отличаться. Поддерживаются жирный, курсив, код и безопасные ссылки.
          </AdminTooltip>
        </div>
        <div v-if="text.trim()" class="ad-rich-preview" v-html="sanitized" />
        <p v-else class="ad-caption">
          Начните писать сообщение — здесь появится предпросмотр.
        </p>
        <div
          v-for="(button, index) in parsedButtons"
          :key="index"
          class="ad-mail-preview-button"
        >
          {{ button.text }}
        </div>
      </aside>
    </div>
    <p v-if="error && !confirmOpen" class="ad-inline-error" role="alert">
      {{ error }}
    </p>
    <BaseModal
      :model-value="confirmOpen"
      :busy="loading"
      title="Подтвердить рассылку"
      max-width="md"
      panel-class="admin-panel"
      @update:model-value="
        (value) => {
          if (!loading) confirmOpen = value;
        }
      "
      ><div class="ad-stack">
        <p class="ad-body">
          Сообщение будет поставлено в очередь для клиентов с включённым
          аккаунтом. Отозвать уже отправленное сообщение нельзя.
        </p>
        <div class="ad-rich-preview" v-html="sanitized" />
        <p class="ad-caption">
          {{ parsedButtons.length }} кнопок · {{ text.length }} символов
        </p>
        <p v-if="error" class="ad-inline-error" role="alert">{{ error }}</p>
        <div class="ad-actions ad-end">
          <button
            type="button"
            class="ad-button ad-secondary"
            :disabled="loading"
            @click="confirmOpen = false"
          >
            Вернуться к тексту</button
          ><button
            type="button"
            class="ad-button ad-primary"
            :disabled="loading"
            @click="send"
          >
            {{ loading ? "Ставим в очередь…" : "Отправить рассылку" }}
          </button>
        </div>
      </div></BaseModal
    >
  </div>
</template>
<script setup>
import { ref, computed, watch, nextTick } from "vue";
import BaseModal from "@/components/ui/BaseModal.vue";
import AdminIcon from "../shared/AdminIcon.vue";
import AdminTooltip from "../shared/AdminTooltip.vue";
import { sanitizeRichText } from "@/utils/sanitizeRichText";
import { newId } from "@/features/admin-tariffs/model/catalog";
const props = defineProps({ loading: Boolean, error: String }),
  emit = defineEmits(["submit", "dirty-change"]);
const text = ref(""),
  buttons = ref(""),
  textareaRef = ref(null),
  confirmOpen = ref(false),
  validationError = ref(""),
  requestID = ref(newId()),
  submittedContent = ref("");
const sanitized = computed(() => sanitizeRichText(text.value)),
  parsedButtons = computed(() =>
    buttons.value.trim()
      ? buttons.value
          .trim()
          .split("\n")
          .map((line) => {
            const [title, ...url] = line.split("|");
            return { text: title.trim(), url: url.join("|").trim() };
          })
      : [],
  );
watch(
  () => Boolean(text.value || buttons.value),
  (value) => emit("dirty-change", value),
  { immediate: true },
);
function insertTag(tag) {
  const el = textareaRef.value,
    start = el?.selectionStart ?? text.value.length,
    end = el?.selectionEnd ?? start,
    selected = text.value.slice(start, end),
    insertion =
      tag === "a"
        ? '<a href="https://example.com">' + (selected || "ссылка") + "</a>"
        : `<${tag}>${selected}</${tag}>`;
  if (text.value.length + insertion.length - (end - start) > 4096) return;
  text.value = text.value.slice(0, start) + insertion + text.value.slice(end);
  nextTick(() => {
    el?.focus();
    el?.setSelectionRange(start + insertion.length, start + insertion.length);
  });
}
function review() {
  validationError.value = "";
  if (!text.value.trim() || [...text.value].length > 4096) {
    validationError.value = "Введите сообщение до 4096 символов.";
    return;
  }
  if (
    parsedButtons.value.length > 10 ||
    parsedButtons.value.some((b) => {
      try {
        return (
          !b.text ||
          [...b.text].length > 64 ||
          !["https:", "http:", "tg:"].includes(new URL(b.url).protocol)
        );
      } catch {
        return true;
      }
    })
  ) {
    validationError.value =
      "Проверьте кнопки: название до 64 символов и безопасная ссылка, не более 10 строк.";
    return;
  }
  confirmOpen.value = true;
}
function send() {
  if (props.loading) return;
  const content = JSON.stringify([text.value.trim(), buttons.value.trim()]);
  submittedContent.value = content;
  emit("submit", {
    text: text.value.trim(),
    buttons: buttons.value.trim(),
    request_id: requestID.value,
  });
}
defineExpose({
  reset: () => {
    text.value = "";
    buttons.value = "";
    confirmOpen.value = false;
    requestID.value = newId();
    submittedContent.value = "";
  },
});
</script>
<style scoped>
.ad-mailing-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
  align-items: start;
  gap: 25px;
}
.ad-mailing-form { min-width: 0; }
.ad-mailing-grid h2 {
  font-size: 18px;
  margin: 0;
}
.ad-mailing-title {
  display: flex;
  align-items: center;
  gap: 8px;
}
.ad-mail-preview {
  align-self: start;
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.ad-mail-preview-title {
  display: flex;
  gap: 8px;
  align-items: center;
}
.ad-mail-preview-title .ad-eyebrow {
  margin: 0;
}
.ad-rich-preview {
  font-size: 14px;
  line-height: 1.65;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  padding: 17px;
  background: #101720;
  border: 1px solid #ffffff10;
  border-radius: 16px;
  color: #e3ebf6;
}
.ad-rich-preview :deep(a) {
  color: #b9daf5;
  text-decoration: underline;
}
.ad-rich-preview :deep(pre) {
  white-space: pre-wrap;
}
.ad-mail-preview-button {
  display: flex;
  justify-content: center;
  align-items: center;
  gap: 7px;
  padding: 11px;
  border: 1px solid var(--ad-line);
  background: #ffffff04;
  border-radius: 11px;
  font-size: 13px;
}
.ad-mailing-form > fieldset {
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}
@media (max-width: 1100px) {
  .ad-mailing-grid {
    grid-template-columns: 1fr;
  }
  .ad-mail-preview {
    order: 2;
  }
}
</style>
