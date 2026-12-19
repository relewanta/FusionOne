import { ref, computed, onMounted } from "vue";
import { adminSettingsApi } from "@/api";
import { useToast } from "@/composables/useToast";
export function useSettings() {
  const { showToast } = useToast(),
    settings = ref(null),
    original = ref(null),
    revision = ref(""),
    integrationLinks = ref(null),
    loading = ref(true),
    isSaving = ref(false),
    loadError = ref(""),
    saveError = ref(""),
    savedMessage = ref("");
  const dirty = computed(
    () =>
      !!settings.value &&
      !!original.value &&
      JSON.stringify(settings.value) !== JSON.stringify(original.value),
  );
  const canSave = computed(
    () => dirty.value && !loading.value && !loadError.value && !isSaving.value,
  );
  function normalizeInstructions(input) {
    const result = { ios: [], android: [], windows: [], mac: [] };
    for (const key of Object.keys(result)) {
      const value = input?.[key];
      result[key] = Array.isArray(value)
        ? value.map(String)
        : typeof value === "string"
          ? value
              .split("\n")
              .map((s) => s.replace(/^\d+[.)]\s*/, "").trim())
              .filter(Boolean)
          : [];
    }
    return result;
  }
  function normalize(data) {
    if (typeof data?.app_name !== "string" || !Array.isArray(data.vpn_apps))
      throw Error("Сервер вернул неполные настройки.");
    return {
      app_name: data.app_name,
      guide_articles: Array.isArray(data.guide_articles) ? data.guide_articles.map(a=>({...a})) : [],
      landing_faq_text: data.landing_faq_text || "",
      account_faq_text: data.account_faq_text || "",
      account_faq_enabled: data.account_faq_enabled === true,
      terms_url: data.terms_url || "",
      rules_url: data.rules_url || "",
      privacy_url: data.privacy_url || "",
      legal_revision: data.legal_revision || "1",
      trial_tariff_id: data.trial_tariff_id || "",
      trial_enabled: Boolean(data.trial_enabled),
      // Zero is the persisted value when trial access is disabled. Preserve it
      // so unrelated presentation settings can round-trip without changing a
      // field owned by the independent trial publication controls.
      trial_days:
        data.trial_days !== null &&
        data.trial_days !== "" &&
        Number.isInteger(Number(data.trial_days))
        ? Number(data.trial_days)
        : 3,
      trial_devices: Number(data.trial_devices) || 3,
      trial_bypass_gb: Number(data.trial_bypass_gb ?? 0),
      vpn_apps: data.vpn_apps.map((app) => ({
        ...app,
        encrypted_links: Boolean(app.encrypted_links),
        links: { ios: "", android: "", windows: "", mac: "", ...app.links },
        instructions: normalizeInstructions(app.instructions),
      })),
      support_channel: data.support_channel || "web",
      storage_backend: data.storage_backend || "local",
      support_media_max_days: Number(data.support_media_max_days) || 0,
      support_media_max_size_mb: Number(data.support_media_max_size_mb) || 0,
    };
  }
  async function fetchSettings() {
    if (isSaving.value) return;
    loading.value = true;
    loadError.value = "";
    saveError.value = "";
    try {
      const { data } = await adminSettingsApi.getSettings();
      const next = normalize(data);
      settings.value = next;
      original.value = structuredClone(next);
      revision.value = data.revision || "";
      integrationLinks.value = data.integration_links || null;
    } catch (e) {
      loadError.value = "Не удалось загрузить настройки. Сохранение отключено.";
    } finally {
      loading.value = false;
    }
  }
  function validation() {
    const data = settings.value;
    if (!data?.app_name.trim() || [...data.app_name].length > 100)
      return "Укажите название сервиса до 100 символов.";
    if (!/^[a-zA-Z0-9._-]{1,64}$/.test(data.legal_revision)) return "Укажите редакцию документов: до 64 букв, цифр, точек или дефисов.";
    const minTrialDays = data.trial_enabled ? 1 : 0;
    if (!Number.isInteger(data.trial_days) || data.trial_days < minTrialDays || data.trial_days > 30 || !Number.isInteger(data.trial_devices) || data.trial_devices < 1 || data.trial_devices > 20) return "Пробный доступ: от 1 до 30 дней и от 1 до 20 устройств.";
    if (!Number.isInteger(data.trial_bypass_gb) || data.trial_bypass_gb < 0 || data.trial_bypass_gb > 1000) return "Обходной трафик пробного периода: от 0 до 1000 ГБ.";
    if(data.trial_enabled && !data.trial_tariff_id) return "Выберите тариф с серверами пробного доступа в разделе «Регистрация».";
    const http = (value) => {
      if (!value) return true;
      if (value.startsWith("/") && !value.startsWith("//")) return true;
      try {
        const url = new URL(value);
        return (
          ["http:", "https:"].includes(url.protocol) &&
          !url.username &&
          !url.password
        );
      } catch {
        return false;
      }
    };
    if (
      ![
        data.terms_url,
        data.rules_url,
        data.privacy_url,
        ...data.vpn_apps.flatMap((a) => Object.values(a.links || {})),
      ].every(http)
    )
      return "Проверьте ссылки: допустимы HTTP(S) или путь на вашем сайте.";
    if (!data.vpn_apps.length || data.vpn_apps.length > 20)
      return "Настройте от 1 до 20 VPN-приложений.";
    const ids = new Set();
    for (const app of data.vpn_apps) {
      if (
        !/^[a-zA-Z0-9_-]{1,64}$/.test(app.id) ||
        ids.has(app.id) ||
        !app.name.trim()
      )
        return "У каждого приложения должны быть имя и уникальный ID (латинские буквы, цифры, дефис, подчёркивание).";
      ids.add(app.id);
      if (app.encrypted_links) {
        const scheme = app.scheme || ({ happ: 'happ://add/', incy: 'incy://add/' })[app.id] || '';
        if (!/^(happ|incy):\/\//.test(scheme)) return 'Шифрование ссылок доступно только для Happ и Incy.';
      }
      if (/^(happ|incy):\/\/crypt/.test(app.scheme || '')) return 'Укажите обычную схему импорта и используйте переключатель шифрования.';
    }
    if (
      !Number.isInteger(data.support_media_max_days) ||
      data.support_media_max_days < 0 ||
      data.support_media_max_days > 3650 ||
      !Number.isInteger(data.support_media_max_size_mb) ||
      data.support_media_max_size_mb < 0 ||
      data.support_media_max_size_mb > 1e7
    )
      return "Проверьте срок хранения (0–3650 дней) и целый объём медиа.";
    return "";
  }
  async function submitSettings() {
    if (!canSave.value) return false;
    saveError.value = validation();
    savedMessage.value = "";
    if (saveError.value) return false;
    isSaving.value = true;
    const payload = JSON.parse(JSON.stringify(settings.value));
    try {
      const { data } = await adminSettingsApi.saveSettings({
        ...payload,
        expected_revision: revision.value,
      });
      if (!data?.revision)
        throw Error(
          "Сервер не подтвердил версию настроек. Обновите сохранённую версию перед повтором.",
        );
      settings.value = normalize(data);
      original.value = structuredClone(normalize(data));
      revision.value = data.revision;
      integrationLinks.value = data.integration_links || null;
      savedMessage.value = "Настройки сохранены";
      showToast("Настройки сохранены");
      window.dispatchEvent(
        new CustomEvent("admin:settings-saved", { detail: data }),
      );
      return true;
    } catch (e) {
      saveError.value = e.message;
      return false;
    } finally {
      isSaving.value = false;
    }
  }
  onMounted(fetchSettings);
  return {
    settings,
    integrationLinks,
    original,
    revision,
    dirty,
    loading,
    isSaving,
    loadError,
    saveError,
    savedMessage,
    canSave,
    fetchSettings,
    submitSettings,
  };
}
