<template>
  <div class="flex flex-col gap-5">
    <div
      class="p-5 rounded-[16px] bg-[#121212] border border-white/[0.04] flex flex-col sm:flex-row items-start sm:items-center justify-between gap-4"
    >
      <div class="flex items-center gap-4 min-w-0">
        <div
          class="w-14 h-14 rounded-xl bg-[#0A0A0A] border border-white/[0.06] flex items-center justify-center p-2 shrink-0 relative overflow-hidden"
        >
          <img
            v-if="!imageFailed"
            @error="imageFailed = true"
            :src="logoPreview || '/logo.png'"
            alt="Логотип сервиса"
            class="w-full h-full object-contain rounded-lg"
          />
          <AdminIcon v-else name="shield-check" :size="26" />
        </div>
        <div class="flex flex-col min-w-0 gap-1">
          <span class="text-[14px] font-semibold text-white"
            >Логотип проекта</span
          >
          <span class="text-[11px] text-slate-500 leading-relaxed">{{
            fileName || "Рекомендуется PNG, квадрат 512x512, до 2 МБ"
          }}</span>
        </div>
      </div>

      <button
        type="button"
        :disabled="uploading"
        @click="fileInput.click()"
        class="min-h-[40px] px-4 rounded-xl bg-white/[0.04] hover:bg-white/[0.08] border border-white/[0.06] text-white font-medium text-[13px] flex items-center justify-center gap-2 cursor-pointer transition-all shrink-0 select-none w-full sm:w-auto"
      >
        <AdminIcon
          class="ph-bold ph-upload-simple text-base"
          name="ph-upload-simple"
        />
        <span>{{ logoBase64 ? "Изменить файл" : "Выбрать файл" }}</span>
        <input
          ref="fileInput"
          type="file"
          accept="image/png, image/jpeg"
          @change="handleLogoSelect"
          class="hidden"
        />
      </button>
    </div>

    <BaseButton
      v-if="logoBase64"
      variant="primary"
      size="md"
      icon="ph-check"
      :loading="uploading"
      :disabled="!props.revision"
      @click="submitLogo"
    >
      Применить логотип
    </BaseButton>
  </div>
</template>

<script setup>
import AdminIcon from "@/components/admin/shared/AdminIcon.vue";
import { ref, watch, onBeforeUnmount } from "vue";
import { adminSettingsApi } from "@/api";
import { useToast } from "@/composables/useToast";
import BaseButton from "@/components/ui/BaseButton.vue";

const props = defineProps({ revision: { type: String, default: "" } });
const emit = defineEmits(["uploaded", "dirty-change", "busy-change"]);
const { showToast } = useToast();

const fileInput = ref(null),
  imageFailed = ref(false);
const logoBase64 = ref("");
const logoPreview = ref("");
const fileName = ref("");
const uploading = ref(false);

let sequence = 0;
watch(logoPreview, () => {
  imageFailed.value = false;
});
watch(logoBase64, (value) => emit("dirty-change", !!value));
watch(uploading, (value) => emit("busy-change", value));
onBeforeUnmount(() => {
  sequence++;
  emit("dirty-change", false);
  emit("busy-change", false);
});
const handleLogoSelect = (event) => {
  if (uploading.value) return;
  const current = ++sequence;
  const file = event.target.files[0];
  if (!file) return;
  if (file.size > 2 * 1024 * 1024) {
    showToast("Файл слишком большой (макс. 2 МБ)", true);
    return;
  }
  if (!["image/png", "image/jpeg"].includes(file.type)) {
    showToast("Выберите PNG или JPEG", true);
    return;
  }
  fileName.value = file.name;
  const reader = new FileReader();
  reader.onerror = () => showToast("Не удалось прочитать файл", true);
  reader.onload = (e) => {
    if (current !== sequence) return;
    logoPreview.value = e.target.result;
    logoBase64.value = e.target.result.split(",")[1];
  };
  reader.readAsDataURL(file);
};

const submitLogo = async () => {
  if (uploading.value || !logoBase64.value || !props.revision) return;
  uploading.value = true;
  try {
    const {data}=await adminSettingsApi.uploadLogo(logoBase64.value,props.revision);
    if(typeof data?.revision!=="string" || !data.revision) throw Error("Перечитайте сохранённые настройки перед следующей загрузкой.");
    showToast("Логотип обновлен");
    logoBase64.value = "";
    fileName.value = "";
    emit("uploaded",data.revision);
  } catch (err) {
    showToast(err.message, true);
  } finally {
    uploading.value = false;
  }
};
</script>
