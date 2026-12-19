import { watch, nextTick, onBeforeUnmount } from "vue";
const stack = [];
let appWasInert = false;
function updateLayers() {
  const root = document.getElementById("app");
  if (root) root.inert = stack.length ? true : appWasInert;
  document.body.classList.toggle("modal-open", stack.length > 0);
  for (const entry of stack) {
    if (entry.element.value) entry.element.value.inert = entry !== stack.at(-1);
  }
}
export function useOverlay(open, element, close, { autoFocus = true } = {}) {
  const token = { element };
  let previous;
  const keydown = (event) => {
    if (stack.at(-1) !== token) return;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopImmediatePropagation();
      close();
      return;
    }
    if (event.key !== "Tab") return;
    const nodes = [
      ...(element.value?.querySelectorAll(
        'button:not(:disabled),a[href],input:not(:disabled),textarea:not(:disabled),select:not(:disabled),[tabindex="0"]',
      ) || []),
    ].filter(
      (n) =>
        n.getClientRects().length && n.tabIndex >= 0 && !n.closest("[inert]"),
    );
    if (!nodes.length) {
      event.preventDefault();
      element.value?.focus();
      return;
    }
    const first = nodes[0],
      last = nodes.at(-1);
    if (
      event.shiftKey &&
      (document.activeElement === first ||
        !element.value.contains(document.activeElement))
    ) {
      event.preventDefault();
      last.focus();
    } else if (
      !event.shiftKey &&
      (document.activeElement === last ||
        !element.value.contains(document.activeElement))
    ) {
      event.preventDefault();
      first.focus();
    }
  };
  const release = () => {
    const index = stack.indexOf(token);
    if (index < 0) return;
    const wasTop = stack.at(-1) === token;
    stack.splice(index, 1);
    document.removeEventListener("keydown", keydown, true);
    updateLayers();
    if (element.value) element.value.inert = false;
    if (wasTop && previous?.isConnected) previous.focus();
  };
  watch(
    open,
    async (value) => {
      if (!value) {
        release();
        return;
      }
      if (stack.includes(token)) return;
      previous = document.activeElement;
      if (!stack.length)
        appWasInert = document.getElementById("app")?.inert || false;
      stack.push(token);
      document.addEventListener("keydown", keydown, true);
      await nextTick();
      updateLayers();
      if (open()) {
        if (!autoFocus) {
          element.value?.focus();
          return;
        }
        const visible = [
          ...(element.value?.querySelectorAll(
            'input:not([type=hidden]):not(:disabled),textarea:not(:disabled),select:not(:disabled),button:not(:disabled),a[href],[tabindex="0"]',
          ) || []),
        ].filter(
          (node) =>
            node.getClientRects().length &&
            node.tabIndex >= 0 &&
            !node.closest("[inert]"),
        );
        const preferred = document.body.classList.contains("admin-context")
          ? visible.find((node) => node.matches("input,textarea,select"))
          : null;
        (preferred || visible[0] || element.value)?.focus();
      }
    },
    { immediate: true },
  );
  onBeforeUnmount(release);
}
