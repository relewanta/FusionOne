<template>
  <section
    class="ad-support-layout"
    :class="{ 'ad-support-in-chat': selectedTicket }"
    aria-label="Работа с обращениями"
  >
    <header class="ad-support-heading">
      <div>
        <h1>Поддержка</h1>
        <p>Обращения клиентов и сохранённые ответы.</p>
      </div>
      <button
        v-if="isAdmin"
        type="button"
        class="ad-button ad-secondary"
        aria-label="Управление шаблонами ответов"
        @click="templatesOpen = true"
      >
        <AdminIcon name="message" :size="17" />Шаблоны ответов
      </button>
    </header>
    <div class="ad-support-columns">
      <TicketList
        :tickets="tickets"
        :can-manage-templates="isAdmin"
        @manage-templates="templatesOpen = true"
        :total="ticketTotal"
        :page="ticketPage"
        :query-value="ticketQuery"
        :waiting="waitingFilter"
        @search="filterTickets"
        @page="filterTickets({ page: $event })"
        :selected-id="selectedTicket?.id"
        :status="statusFilter"
        :loading="ticketsLoading"
        :error="ticketsError"
        :busy="replyLoading || closeLoading"
        :draft-ids="draftIds"
        :class="{ 'ad-hide-mobile': selectedTicket }"
        @update:status="
          (status) => {
            statusFilter = status;
            filterTickets({ waiting: false });
          }
        "
        @retry="fetchTickets()"
        @select="selectTicket"
      /><TicketChat
        ref="chat"
        :ticket="selectedTicket"
        :messages="messages"
        :templates="templates"
        :loading="messagesLoading"
        :error="messagesError"
        :reply-loading="replyLoading"
        :close-loading="closeLoading"
        :on-send-reply="sendReply"
        :has-more="hasMoreMessages"
        :older-loading="olderLoading"
        @read="readMessages"
        @older="loadOlderMessages"
        :class="{ 'ad-hide-mobile': !selectedTicket }"
        @draft-change="draftState"
        @back="selectedTicket = null"
        @retry="retryMessages"
        @close="closeOpen = true"
        @claim="claimTicket"
      />
    </div>
    <AdminConfirm
      v-model="closeOpen"
      title="Закрыть обращение?"
      description="Переписка будет перенесена в архив. Неотправленный черновик для этого клиента будет удалён."
      confirm-label="Закрыть обращение"
      :danger="false"
      :busy="closeLoading"
      :error="closeError"
      @confirm="confirmClose"
    />
    <BaseModal
      v-model="templatesOpen"
      title="Шаблоны ответов"
      max-width="lg"
      panel-class="admin-panel admin-template-modal"
      reduce-effects
      :busy="templateBusy"
      ><template #title-suffix>
        <AdminTooltip label="О шаблонах ответов" :max-width="300">
          Шаблоны доступны всем операторам. Содержимое вставляется в ответ, а не
          отправляется автоматически.
        </AdminTooltip>
      </template>
      <div class="ad-stack">
        <p v-if="templatesError" class="ad-inline-error" role="alert">
          {{ templatesError
          }}<button class="ad-button ad-secondary" @click="fetchTemplates">
            Повторить
          </button>
        </p>
        <article
          v-for="template in templates"
          :key="template.id"
          class="ad-template-item"
        >
          <div>
            <strong>{{ template.title }}</strong>
            <p>{{ template.text }}</p>
          </div>
          <button
            class="ad-icon-button"
            :aria-label="'Удалить шаблон ' + template.title"
            :disabled="templateBusy"
            @click="deleteTemplateTarget = template"
          >
            <AdminIcon name="trash" :size="18" />
          </button>
        </article>
        <form @submit.prevent="createTemplate" class="ad-stack">
          <fieldset :disabled="templateBusy" class="ad-stack">
            <label class="ad-label"
              ><span>Название нового шаблона</span
              ><input v-model="templateTitle" required maxlength="100" /></label
            ><label class="ad-label"
              ><span>Текст ответа</span
              ><textarea
                v-model="templateText"
                required
                maxlength="4096"
                rows="3"
              />
            </label>
          </fieldset>
          <p v-if="templateError" class="ad-inline-error" role="alert">
            {{ templateError }}
          </p>
          <button
            class="ad-button ad-primary"
            :disabled="
              templateBusy || !templateTitle.trim() || !templateText.trim()
            "
          >
            {{ templateBusy ? "Сохраняем…" : "Добавить шаблон" }}
          </button>
        </form>
      </div></BaseModal
    >
    <AdminConfirm
      :model-value="!!deleteTemplateTarget"
      title="Удалить шаблон ответа?"
      description="Шаблон исчезнет у всех операторов. Уже отправленные ответы сохранятся."
      :busy="templateBusy"
      :error="templateError"
      @update:model-value="
        (value) => {
          if (!value) deleteTemplateTarget = null;
        }
      "
      @confirm="removeTemplate"
    />
    <AdminConfirm
      v-model="leaveOpen"
      title="Несохранённые изменения"
      description="В поддержке остались неотправленные ответы или черновик шаблона."
      confirm-label="Уйти без сохранения"
      :busy="replyLoading || closeLoading || templateBusy"
      @confirm="leave"
    />
  </section>
</template>
<script setup>
import { ref, computed, onMounted } from "vue";
import { useSupport } from "@/composables/useSupport";
import { useAuth } from "@/composables/useAuth";
import { useAdminDraft } from "@/composables/useAdminDraft";
import { adminSupportApi } from "@/api";
import { useToast } from "@/composables/useToast";
import BaseModal from "@/components/ui/BaseModal.vue";
import TicketList from "./support/TicketList.vue";
import TicketChat from "./support/TicketChat.vue";
import AdminIcon from "./shared/AdminIcon.vue";
import AdminConfirm from "./shared/AdminConfirm.vue";
import AdminTooltip from "./shared/AdminTooltip.vue";
const { isAdmin } = useAuth(),
  { showToast } = useToast();
const {
  tickets,
  ticketTotal,
  ticketPage,
  ticketQuery,
  waitingFilter,
  filterTickets,
  ticketsLoading,
  ticketsError,
  statusFilter,
  selectedTicket,
  messages,
  messagesLoading,
  messagesError,
  hasMoreMessages,
  olderLoading,
  readMessages,
  loadOlderMessages,
  templates,
  templatesError,
  replyLoading,
  closeLoading,
  fetchTickets,
  fetchTemplates,
  selectTicket,
  sendReply,
  closeTicket,
  markSupportAsRead,
  retryMessages,
} = useSupport();
const chat = ref(null),
  hasDraft = ref(false),
  draftIds = ref([]),
  closeOpen = ref(false),
  closeError = ref(""),
  templatesOpen = ref(false),
  templateTitle = ref(""),
  templateText = ref(""),
  templateBusy = ref(false),
  templateError = ref(""),
  deleteTemplateTarget = ref(null);
const dirty = computed(
  () => hasDraft.value || !!templateTitle.value || !!templateText.value,
);
const { leaveOpen, leave } = useAdminDraft(
  dirty,
  () => replyLoading.value || closeLoading.value || templateBusy.value,
);
async function claimTicket(){
 if(!selectedTicket.value)return
 try{await adminSupportApi.claim(selectedTicket.value.id);await fetchTickets(false);const fresh=tickets.value.find(t=>t.id===selectedTicket.value?.id);if(fresh)selectedTicket.value=fresh;showToast('Вы назначены ответственным за обращение')}catch(e){showToast(e.message,true)}
}
function draftState(value, ids) {
  hasDraft.value = value;
  draftIds.value = ids || [];
}
async function confirmClose() {
  closeError.value = "";
  if (await closeTicket()) {
    chat.value?.discardCurrent();
    closeOpen.value = false;
  } else
    closeError.value =
      "Не удалось закрыть обращение. Проверьте связь и повторите.";
}
async function createTemplate() {
  if (templateBusy.value || !isAdmin.value) return;
  templateBusy.value = true;
  templateError.value = "";
  try {
    await adminSupportApi.createTemplate({
      title: templateTitle.value.trim(),
      text: templateText.value.trim(),
    });
    templateTitle.value = "";
    templateText.value = "";
    await fetchTemplates();
    showToast("Шаблон добавлен");
  } catch (e) {
    templateError.value = e.message;
  } finally {
    templateBusy.value = false;
  }
}
async function removeTemplate() {
  if (templateBusy.value || !deleteTemplateTarget.value) return;
  templateBusy.value = true;
  templateError.value = "";
  try {
    await adminSupportApi.deleteTemplate(
      deleteTemplateTarget.value.id, deleteTemplateTarget.value.revision,
    );
    deleteTemplateTarget.value = null;
    await fetchTemplates();
    showToast("Шаблон удалён");
  } catch (e) {
    templateError.value = e.message;
  } finally {
    templateBusy.value = false;
  }
}
onMounted(() => {
  markSupportAsRead();
  fetchTickets();
  fetchTemplates();
});
</script>
<style scoped>
.ad-support-layout {
  display: flex;
  flex-direction: column;
  gap: 22px;
  height: 100%;
  min-height: 0;
  padding: 28px 30px;
}
.ad-support-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 18px;
  flex: none;
}
.ad-support-heading h1 {
  margin: 0;
  font-size: 27px;
}
.ad-support-heading p {
  font-size: 13px;
  margin: 7px 0 0;
  color: var(--ad-muted);
}
.ad-support-heading .ad-button {
  font-size: 13px;
}
.ad-support-columns {
  flex: 1;
  min-height: 0;
  display: flex;
  gap: 20px;
}
.ad-template-item {
  display: flex;
  align-items: flex-start;
  gap: 15px;
  padding: 15px 0;
  border-bottom: 1px solid var(--ad-line);
}
.ad-template-item > div {
  flex: 1;
  min-width: 0;
}
.ad-template-item strong {
  font-size: 14px;
  font-weight: 550;
}
.ad-template-item p {
  font-size: 13px;
  color: var(--ad-muted);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  margin: 7px 0 0;
}
@media (max-width: 767px) {
  .ad-support-layout {
    padding: 12px;
    gap: 12px;
  }
  .ad-support-heading {
    display: none;
    align-items: flex-start;
  }
  .ad-support-heading h1 {
    font-size: 24px;
  }
  .ad-support-heading p {
    font-size: 12px;
    max-width: 210px;
  }
  .ad-support-heading .ad-button {
    font-size: 0;
    padding: 12px;
  }
  .ad-support-heading .ad-button svg {
    width: 19px;
    height: 19px;
  }
  .ad-support-columns {
    gap: 0;
  }
  .ad-support-in-chat {
    padding: 0;
    gap: 0;
  }
  .ad-support-in-chat .ad-support-heading {
    display: none;
  }
  .ad-hide-mobile {
    display: none !important;
  }
}
</style>
