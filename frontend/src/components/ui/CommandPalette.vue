<template>
  <BaseModal
    :model-value="modelValue"
    title="Быстрый поиск"
    max-width="lg"
    panel-class="admin-command-palette"
    :auto-focus="false"
    @update:model-value="close"
    ><div class="ad-stack ad-command-layout">
      <label class="ad-label ad-command-search"
        ><span class="ad-sr-only">Поиск клиентов и разделов</span
        ><input
          ref="input"
          class="ad-command-input"
          v-model="query"
          type="search"
          role="combobox"
          aria-autocomplete="list"
          aria-controls="admin-search-results"
          :aria-expanded="true"
          :aria-activedescendant="
            results.length ? 'admin-result-' + highlight : undefined
          "
          placeholder="Имя, email, Telegram ID или раздел"
          maxlength="256"
          @keydown.down.prevent="move(1)"
          @keydown.up.prevent="move(-1)"
          @keydown.enter.prevent="selectCurrent"
      /></label>
      <div
        id="admin-search-results"
        role="listbox"
        aria-label="Результаты поиска"
        class="ad-command-results custom-scrollbar"
      >
        <button
          v-for="(item, index) in results"
          :id="'admin-result-' + index"
          :key="item.kind + '-' + item.id"
          type="button"
          role="option"
          :aria-selected="highlight === index"
          tabindex="-1"
          class="ad-command-result"
          @mouseenter="highlight = index"
          @click="select(item)"
        >
          <span class="ad-command-icon"
            ><AdminIcon
              :name="item.kind === 'user' ? 'user-circle' : item.icon"
              :size="21" /></span
          ><span
            ><strong>{{ item.label }}</strong
            ><small>{{ item.hint }}</small></span
          >
        </button>
      </div>
      <p v-if="searching" role="status" class="ad-caption">Ищем клиентов…</p>
      <p v-if="error" role="alert" class="ad-inline-error">{{ error }}</p>
      <p
        v-if="query.trim() && !searching && !error && !results.length"
        class="ad-caption"
      >
        По этому запросу ничего не найдено. Попробуйте email или Telegram ID.
      </p>
      <p class="ad-caption">↑ ↓ — выбор · Enter — открыть · Escape — закрыть</p>
    </div></BaseModal
  >
</template>
<script setup>
import { ref, computed, watch, onBeforeUnmount, nextTick } from "vue";
import { adminUsersApi } from "@/api";
import BaseModal from "./BaseModal.vue";
import AdminIcon from "@/components/admin/shared/AdminIcon.vue";
const props = defineProps({
    modelValue: Boolean,
    navItems: { type: Array, default: () => [] },
  }),
  emit = defineEmits(["update:modelValue", "selectTab", "selectUser"]);
const query = ref(""),
  users = ref([]),
  searching = ref(false),
  error = ref(""),
  highlight = ref(0),
  input = ref(null);
let timer,
  focusTimer,
  sequence = 0;
const results = computed(() => {
  const q = query.value.trim().toLowerCase();
  return [
    ...props.navItems
      .filter((i) =>
        [i.fullName, i.description].join(" ").toLowerCase().includes(q),
      )
      .map((i) => ({
        ...i,
        kind: "nav",
        label: i.fullName,
        hint: i.description || "Раздел админки",
      })),
    ...users.value.map((u) => ({
      ...u,
      kind: "user",
      label: u.username
        ? "@" + u.username
        : u.email || "Клиент " + u.id.slice(0, 8),
      hint: u.telegram_id ? "Telegram ID " + u.telegram_id : "ID " + u.id,
    })),
  ];
});
watch(query, () => {
  clearTimeout(timer);
  sequence++;
  users.value = [];
  highlight.value = 0;
  error.value = "";
  if (!query.value.trim() || !props.modelValue) {
    searching.value = false;
    return;
  }
  const seq = sequence,
    value = query.value.trim();
  searching.value = true;
  timer = setTimeout(async () => {
    try {
      const { data } = await adminUsersApi.getUsers({ q: value, limit: 5 });
      if (seq !== sequence || !props.modelValue) return;
      const list = Array.isArray(data) ? data : data?.data;
      if (!Array.isArray(list))
        throw Error("Не удалось получить результаты поиска.");
      users.value = list;
    } catch (e) {
      if (seq === sequence && props.modelValue) error.value = e.message;
    } finally {
      if (seq === sequence) searching.value = false;
    }
  }, 280);
});
watch(
  () => props.modelValue,
  async (value) => {
    clearTimeout(focusTimer);
    sequence++;
    clearTimeout(timer);
    users.value = [];
    query.value = "";
    highlight.value = 0;
    error.value = "";
    searching.value = false;
    if (value) {
      await nextTick();
      // On phones, opening the keyboard while the sheet is animating makes
      // the visual viewport resize mid-transition. Let the user tap the field.
      if (window.matchMedia("(min-width: 768px)").matches) {
        focusTimer = window.setTimeout(() => {
          if (props.modelValue) input.value?.focus();
        }, 360);
      }
    }
  },
);
function close() {
  sequence++;
  clearTimeout(timer);
  clearTimeout(focusTimer);
  emit("update:modelValue", false);
}
function move(direction) {
  if (!results.value.length) return;
  highlight.value =
    (highlight.value + direction + results.value.length) % results.value.length;
  document
    .getElementById("admin-result-" + highlight.value)
    ?.scrollIntoView({ block: "nearest" });
}
function select(item) {
  if (item.kind === "nav") emit("selectTab", item.id);
  else emit("selectUser", item);
  close();
}
function selectCurrent() {
  const item = results.value[highlight.value];
  if (item) select(item);
}
onBeforeUnmount(() => {
  sequence++;
  clearTimeout(timer);
  clearTimeout(focusTimer);
});
</script>
<style scoped>
.ad-command-results {
  display: flex;
  flex-direction: column;
  gap: 5px;
  max-height: min(40dvh, 360px);
  overflow: auto;
  overscroll-behavior: contain;
}
.ad-command-result {
  display: flex;
  align-items: center;
  gap: 14px;
  width: 100%;
  padding: 13px;
  border: 1px solid transparent;
  border-radius: 13px;
  text-align: left;
  transition: background-color 0.12s;
}
.ad-command-result[aria-selected="true"] {
  background: #b9daf50b;
  border-color: #b9daf51a;
}
.ad-command-result > span:nth-child(2) {
  flex: 1;
  min-width: 0;
}
.ad-command-icon {
  width: 37px;
  height: 37px;
  display: grid;
  place-items: center;
  border: 1px solid #ffffff10;
  border-radius: 12px;
  background: #ffffff04;
  color: #b9d3eb;
  flex: none;
}
.ad-command-result strong {
  display: block;
  font-size: 14px;
  font-weight: 550;
  color: #e4edf7;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ad-command-result small {
  display: block;
  color: #9caec4;
  font-size: 11px;
  margin-top: 5px;
  overflow-wrap: anywhere;
}
.ad-command-result > svg {
  color: #9caec4;
}
</style>
