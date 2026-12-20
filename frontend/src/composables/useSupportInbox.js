import { ref, watch, onBeforeUnmount } from "vue";
import { userApi } from "@/api";
import { sameSupportState } from "@/utils/supportMessages.js";
const state = ref({ unread_count: 0, latest_message_id: 0, ticket_status: "" }),
  stateError = ref("");
let owner = "",
  generation = 0,
  pending = null;
export function useSupportInbox() {
  async function refresh() {
    if (!owner) return;
    if (pending) return pending;
    const epoch = generation;
    const request = (async () => {
      try {
        const { data } = await userApi.getSupportState();
        if (epoch !== generation) return;
        if (!Number.isInteger(data.unread_count) || data.unread_count < 0)
          throw Error("Неверный ответ сервера");
        if (!sameSupportState(state.value, data)) state.value = data;
        stateError.value = "";
      } catch (e) {
        if (epoch === generation)
          stateError.value = "Не удалось проверить ответы поддержки.";
      } finally {
        if (pending === request) pending = null;
      }
    })();
    pending = request;
    return request;
  }
  function setOwner(id) {
    const next = String(id || "");
    if (owner === next) return;
    owner = next;
    generation++;
    pending = null;
    state.value = { unread_count: 0, latest_message_id: 0, ticket_status: "" };
    stateError.value = "";
  }
  return { state, stateError, refresh, setOwner };
}
export function useSupportInboxPolling(identity) {
  const inbox = useSupportInbox();
  let timer;
  const visible = () => {
    if (!document.hidden) inbox.refresh();
  };
  watch(
    identity,
    (id) => {
      clearInterval(timer);
      inbox.setOwner(id);
      if (id) {
        inbox.refresh();
        timer = setInterval(visible, 8000);
      }
    },
    { immediate: true },
  );
  document.addEventListener("visibilitychange", visible);
  onBeforeUnmount(() => {
    clearInterval(timer);
    document.removeEventListener("visibilitychange", visible);
    inbox.setOwner("");
  });
  return inbox;
}
