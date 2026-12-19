import { computed, onBeforeUnmount, ref } from "vue";
import { onBeforeRouteLeave, onBeforeRouteUpdate, useRouter } from "vue-router";

// Route changes wait for confirmation; cancel leaves every entered value intact.
export function useAdminDraft(dirty, busy = () => false) {
  const router = useRouter(),
    leaveOpen = ref(false),
    leaveTarget = ref(null);
  let allowed = false;
  const isDirty = computed(() =>
    Boolean(typeof dirty === "function" ? dirty() : dirty.value),
  );
  function guard(to) {
    if (allowed || (!isDirty.value && !busy())) return true;
    leaveTarget.value = to.fullPath;
    leaveOpen.value = true;
    return false;
  }
  onBeforeRouteLeave(guard);
  onBeforeRouteUpdate((to, from) =>
    to.query.tab === from.query.tab ? true : guard(to),
  );
  function leave() {
    if (busy()) return;
    allowed = true;
    leaveOpen.value = false;
    router.push(leaveTarget.value);
  }
  function unload(e) {
    if (isDirty.value || busy()) {
      e.preventDefault();
      e.returnValue = "";
    }
  }
  window.addEventListener("beforeunload", unload);
  onBeforeUnmount(() => window.removeEventListener("beforeunload", unload));
  return { leaveOpen, leave };
}
