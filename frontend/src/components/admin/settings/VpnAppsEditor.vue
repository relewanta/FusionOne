<template>
  <div class="flex flex-col gap-6 min-w-0">
    <div
      class="flex items-center gap-2 overflow-x-auto pb-2 shrink-0 custom-scrollbar select-none"
    >
      <button
        v-for="(appItem, aIdx) in apps"
        :key="aIdx"
        type="button"
        @click="activeAppIdx = aIdx"
        class="min-h-[44px] px-4 rounded-xl text-[13px] font-medium transition-all flex items-center justify-center gap-2 shrink-0 border"
        :class="
          activeAppIdx === aIdx
            ? 'bg-white/[0.08] text-white border-white/[0.12]'
            : 'bg-transparent border-transparent text-slate-400 hover:text-white hover:bg-white/[0.04]'
        "
      >
        <span>{{ appItem.name || `Клиент ${aIdx + 1}` }}</span>
        <AdminIcon
          v-if="appItem.badge === 'star' || appItem.badge === 'TOP'"
          class="ph-fill ph-star text-white text-sm"
          name="ph-star"
        />
      </button>

      <button
        type="button"
        @click="addApp"
        class="min-h-[36px] px-3 rounded-xl border border-dashed border-white/[0.12] hover:border-white/[0.3] text-slate-400 hover:text-white text-[13px] font-medium transition-all flex items-center justify-center gap-1.5 shrink-0"
      >
        <AdminIcon class="ph-bold ph-plus text-base" name="ph-plus" /><span
          >Добавить</span
        >
      </button>
    </div>

    <div
      v-if="currentApp"
      class="flex flex-col gap-6 bg-[#121212] border border-white/[0.04] rounded-[20px] p-4 sm:p-6 min-w-0"
    >
      <div
        class="flex items-center justify-between pb-4 border-b border-white/[0.04]"
      >
        <span class="text-[16px] font-semibold text-white truncate pr-4">{{
          currentApp.name || "Новый клиент"
        }}</span>
        <BaseButton
          variant="danger"
          size="sm"
          icon="ph-trash"
          @click="removeApp(activeAppIdx)"
          :disabled="apps.length <= 1"
          class="shrink-0"
          >Убрать приложение</BaseButton
        >
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-2 gap-5">
        <BaseInput
          v-model="currentApp.name"
          label="Название"
          placeholder="Happ, Incy..."
        />
        <BaseInput
          v-model="currentApp.id"
          label="ID приложения"
          placeholder="happ"
          mono
        />
        <div class="sm:col-span-2">
          <BaseInput
            v-model="currentApp.description"
            label="Описание"
            placeholder="Быстрое подключение и высокий аптайм..."
          />
        </div>

        <label
          class="flex items-center gap-3 sm:col-span-2 p-4 rounded-xl bg-[#000000] border border-white/[0.06] cursor-pointer select-none transition-colors hover:border-white/[0.15]"
        >
          <input
            type="checkbox"
            :checked="currentApp.badge === 'star' || currentApp.badge === 'TOP'"
            @change="(e) => (currentApp.badge = e.target.checked ? 'star' : '')"
            class="w-4 h-4 rounded bg-[#121212] border border-white/[0.2] accent-white cursor-pointer shrink-0"
          />
          <span
            class="text-[13px] font-medium text-white flex items-center gap-2"
          >
            <AdminIcon
              class="ph-fill ph-star text-white text-base"
              name="ph-star"
            /><span>Отображать со звездочкой</span>
          </span>
        </label>
        <div class="sm:col-span-2">
          <BaseInput
            v-model="currentApp.scheme"
            hint="Для ручного импорта оставьте поле пустым. Поддерживаются схемы популярных VPN-клиентов."
            label="Импорт подписки (схема)"
            placeholder="happ://add/"
            mono
          />
        </div>
        <div v-if="supportsEncryption" class="app-encryption">
          <label class="flex items-center justify-between gap-4 cursor-pointer">
            <span class="min-w-0">
              <span class="block text-sm font-semibold text-white">Шифровать ссылки подписки</span>
              <span class="block mt-1 text-[13px] leading-relaxed text-slate-400">{{ currentApp.encrypted_links ? 'Зашифрованный импорт' : 'Обычная ссылка' }} · {{ encryptionFormat }}</span>
            </span>
            <input v-model="currentApp.encrypted_links" type="checkbox" role="switch" class="import-encryption-toggle" aria-label="Шифровать ссылки подписки" />
          </label>
          <p class="text-[13px] leading-relaxed text-slate-400">Применяется к добавлению и копированию подписки в браузере и Telegram. Уже добавленные подписки продолжат работать. Требуется актуальная версия {{ currentApp.name }}.</p>
          <p class="text-[12px] leading-relaxed text-slate-500">Скрывает исходный адрес при просмотре. Не запрещает пересылать ссылку. Формат конфигурации JSON / Base64 задаётся отдельно в Remnawave.</p>
        </div>
      </div>

      <div class="flex flex-col gap-4 mt-2">
        <h4
          class="text-[11px] font-medium uppercase tracking-wider text-slate-500 px-0.5"
        >
          Ссылки на скачивание
        </h4>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <BaseInput
            v-model="currentApp.links.ios"
            label="iOS"
            icon="ph-apple-logo"
            placeholder="https://..."
            mono
          />
          <BaseInput
            v-model="currentApp.links.android"
            label="Android"
            icon="ph-android-logo"
            placeholder="https://..."
            mono
          />
          <BaseInput
            v-model="currentApp.links.windows"
            label="Windows"
            icon="ph-windows-logo"
            placeholder="https://..."
            mono
          />
          <BaseInput
            v-model="currentApp.links.mac"
            label="macOS"
            icon="ph-apple-logo"
            placeholder="https://..."
            mono
          />
        </div>
      </div>

      <div class="flex flex-col gap-4 mt-4 border-t border-white/[0.04] pt-6">
        <h4
          class="text-[11px] font-medium uppercase tracking-wider text-slate-500 px-0.5"
        >
          Пошаговая инструкция
        </h4>
        <div
          class="flex items-center gap-1 p-1 rounded-xl bg-[#000000] border border-white/[0.06] select-none overflow-x-auto custom-scrollbar"
        >
          <button
            v-for="osKey in ['ios', 'android', 'windows', 'mac']"
            :key="osKey"
            type="button"
            @click="activeOs = osKey"
            class="min-h-[32px] px-4 text-[12px] font-semibold rounded-lg transition-all flex items-center justify-center gap-2 shrink-0"
            :class="
              activeOs === osKey
                ? 'bg-white/[0.1] text-white shadow-sm'
                : 'text-slate-500 hover:text-white'
            "
          >
            <AdminIcon
              class="ph-fill text-sm"
              :class="
                osKey === 'android'
                  ? 'ph-android-logo'
                  : osKey === 'windows'
                    ? 'ph-windows-logo'
                    : 'ph-apple-logo'
              "
              :name="
                osKey === 'android'
                  ? 'ph-android-logo'
                  : osKey === 'windows'
                    ? 'ph-windows-logo'
                    : 'ph-apple-logo'
              "
            /><span>{{ osKey.toUpperCase() }}</span>
          </button>
        </div>

        <div class="flex flex-col gap-3 mt-2">
          <div
            v-for="(stepText, stepIdx) in currentApp.instructions[activeOs]"
            :key="stepIdx"
            draggable="true"
            @dragstart="onDragStart($event, stepIdx)"
            @dragover.prevent
            @drop="onDrop($event, stepIdx)"
            class="guide-step-edit"
          >
            <div
              class="cursor-grab active:cursor-grabbing text-slate-600 hover:text-white transition-colors p-2 shrink-0 w-8 h-8 flex items-center justify-center"
              title="Перетащить"
            >
              <AdminIcon
                class="ph-bold ph-dots-six-vertical text-lg"
                name="ph-dots-six-vertical"
              />
            </div>
            <span
              class="w-8 h-8 rounded-lg bg-white/[0.04] border border-white/[0.06] text-white text-[12px] font-mono font-bold flex items-center justify-center shrink-0"
              >{{ stepIdx + 1 }}</span
            >
            <textarea
              rows="3"
              :aria-label="`Шаг ${stepIdx + 1} для ${currentApp.name}`"
              :id="`step_input_${activeAppIdx}_${activeOs}_${stepIdx}`"
              v-model="currentApp.instructions[activeOs][stepIdx]"
              @keydown.ctrl.enter.prevent.stop="handleStepEnter(stepIdx)"
              :placeholder="`Шаг ${stepIdx + 1}`"
              class="flex-1 min-w-0 min-h-[40px] px-3 rounded-xl bg-[#000000] border border-white/[0.06] text-white text-[13px] outline-none focus:border-white transition-all resize-y leading-relaxed py-2"
            ></textarea>
            <div class="flex flex-col shrink-0"><button type="button" :disabled="stepIdx === 0" :aria-label="'Поднять шаг ' + (stepIdx + 1)" class="w-8 h-8 disabled:opacity-20" @click="moveStep(stepIdx, -1)">↑</button><button type="button" :disabled="stepIdx === currentApp.instructions[activeOs].length - 1" :aria-label="'Опустить шаг ' + (stepIdx + 1)" class="w-8 h-8 disabled:opacity-20" @click="moveStep(stepIdx, 1)">↓</button></div>
            <button
              type="button"
              :aria-label="'Удалить шаг ' + (stepIdx + 1)"
              @click="currentApp.instructions[activeOs].splice(stepIdx, 1)"
              class="w-8 h-8 rounded-lg text-slate-500 hover:text-rose-500 hover:bg-rose-500/10 flex items-center justify-center shrink-0 transition-colors"
            >
              <AdminIcon class="ph-bold ph-trash text-base" name="ph-trash" />
            </button>
          </div>
          <button
            type="button"
            :disabled="(currentApp.instructions[activeOs]?.length || 0) >= 30"
            @click="addStep"
            class="min-h-[36px] px-3 rounded-xl border border-dashed border-white/[0.12] hover:border-white/[0.3] text-slate-400 hover:text-white text-[12px] font-medium transition-all flex items-center justify-center gap-1.5 self-start mt-2"
          >
            <AdminIcon class="ph-bold ph-plus text-base" name="ph-plus" /><span
              >Добавить шаг</span
            >
          </button>
        </div>
      </div>
    </div>
    <AdminConfirm
      :model-value="removeTarget !== null"
      title="Убрать VPN-приложение?"
      description="После сохранения оно исчезнет из списка подключения. Подписки клиентов продолжат работать."
      confirm-label="Убрать из списка"
      @update:model-value="
        (v) => {
          if (!v) removeTarget = null;
        }
      "
      @confirm="confirmRemove"
    />
  </div>
</template>

<script setup>
import AdminIcon from "@/components/admin/shared/AdminIcon.vue";
import { ref, computed, nextTick, watch } from "vue";
import BaseInput from "@/components/ui/BaseInput.vue";
import BaseButton from "@/components/ui/BaseButton.vue";
import AdminConfirm from "../shared/AdminConfirm.vue";

const props = defineProps({ modelValue: Array });
const emit = defineEmits(["update:modelValue"]);
const apps = computed({
  get: () => props.modelValue,
  set: (val) => emit("update:modelValue", val),
});

const activeAppIdx = ref(0);
const activeOs = ref("android");
const draggedStepIdx = ref(null);
const currentApp = computed(
  () => apps.value?.[activeAppIdx.value] || apps.value?.[0],
);
const encryptionClient = computed(() => {
  const app = currentApp.value;
  const scheme = app?.scheme || ({ happ: 'happ://add/', incy: 'incy://add/' })[app?.id] || '';
  return /^(happ|incy):\/\//.exec(scheme)?.[1] || '';
});
const supportsEncryption = computed(() => Boolean(encryptionClient.value));
const encryptionFormat = computed(() => encryptionClient.value === 'happ' ? 'Happ crypt4' : 'Incy crypt1');
watch(encryptionClient, () => {
  if (currentApp.value && !supportsEncryption.value) currentApp.value.encrypted_links = false;
});

const addApp = () => {
  apps.value.push({
    id: `app_${Date.now()}`,
    name: "",
    description: "",
    badge: "star",
    scheme: "",
    encrypted_links: false,
    links: { ios: "", android: "", windows: "", mac: "" },
    instructions: { ios: [], android: [], windows: [], mac: [] },
  });
  activeAppIdx.value = apps.value.length - 1;
};
const removeTarget = ref(null);
const removeApp = (idx) => {
  if (apps.value.length > 1) removeTarget.value = idx;
};
const confirmRemove = () => {
  if (removeTarget.value === null) return;
  apps.value.splice(removeTarget.value, 1);
  activeAppIdx.value = Math.min(activeAppIdx.value, apps.value.length - 1);
  removeTarget.value = null;
};
function moveStep(index, delta) {
  const list = currentApp.value.instructions[activeOs.value], next = index + delta;
  if (next < 0 || next >= list.length) return;
  const [item] = list.splice(index, 1); list.splice(next, 0, item);
}
const addStep = () => {
  if (!currentApp.value.instructions[activeOs.value])
    currentApp.value.instructions[activeOs.value] = [];
  if (currentApp.value.instructions[activeOs.value].length < 30) currentApp.value.instructions[activeOs.value].push("");
};
const handleStepEnter = (stepIdx) => {
  if ((currentApp.value.instructions[activeOs.value]?.length || 0) >= 30) return;
  currentApp.value.instructions[activeOs.value].splice(stepIdx + 1, 0, "");
  nextTick(() => {
    const el = document.getElementById(
      `step_input_${activeAppIdx.value}_${activeOs.value}_${stepIdx + 1}`,
    );
    if (el) el.focus();
  });
};
const onDragStart = (e, stepIdx) => {
  draggedStepIdx.value = stepIdx;
  e.dataTransfer.effectAllowed = "move";
};
const onDrop = (e, targetIdx) => {
  e.preventDefault();
  if (draggedStepIdx.value === null || draggedStepIdx.value === targetIdx)
    return;
  const list = currentApp.value.instructions[activeOs.value];
  const [movedItem] = list.splice(draggedStepIdx.value, 1);
  list.splice(targetIdx, 0, movedItem);
  draggedStepIdx.value = null;
};
</script>

<style scoped>
.guide-step-edit{display:grid;grid-template-columns:28px minmax(0,1fr) 32px;gap:8px;min-width:0;align-items:start}.guide-step-edit>div:first-child{display:none}.guide-step-edit>span{grid-column:1;grid-row:1}.guide-step-edit>textarea{grid-column:2;grid-row:1 / span 2;min-height:112px;width:100%}.guide-step-edit>div:nth-of-type(2){grid-column:3;grid-row:1}.guide-step-edit>button{grid-column:3;grid-row:2}
.app-encryption{grid-column:1 / -1;display:grid;gap:10px;min-width:0;padding:16px 0 0;border-top:1px solid var(--admin-kit-line, var(--ad-line))}.app-encryption>label{display:flex;align-items:center;justify-content:space-between;gap:16px;cursor:pointer}.app-encryption>label>span{min-width:0}.app-encryption>p{margin:0;color:var(--admin-kit-muted, var(--ad-muted));font-size:13px;line-height:1.6}.app-encryption>p+p{font-size:12px}

.import-encryption-toggle{appearance:none;position:relative;flex:none;width:46px;height:28px;border:1px solid #ffffff24;border-radius:99px;background:#ffffff14;cursor:pointer;transition:background .2s,border-color .2s}
.import-encryption-toggle::after{content:"";position:absolute;top:3px;left:3px;width:20px;height:20px;border-radius:50%;background:#e2e8f0;box-shadow:0 2px 5px #0004;transition:transform .2s,background .2s}
.import-encryption-toggle:checked{background:var(--admin-kit-accent, var(--ad-blue));border-color:var(--admin-kit-accent, var(--ad-blue))}
.import-encryption-toggle:checked::after{transform:translateX(18px);background:var(--admin-kit-bg, var(--ad-bg))}
.import-encryption-toggle:focus-visible{outline:2px solid var(--admin-kit-accent, var(--ad-blue));outline-offset:4px}
@media(prefers-reduced-motion:reduce){.import-encryption-toggle,.import-encryption-toggle::after{transition:none}}
</style>
