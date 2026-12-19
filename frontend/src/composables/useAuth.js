import { computed } from "vue";
import { adminAuthApi } from "@/api";
import {
  isLoggedIn,
  role,
  name,
  adminID,
  initialSetup,
  clearAdminSession,
} from "@/composables/adminSession";

// Синхронизация сессии между несколькими вкладками браузера
if (typeof window !== "undefined") {
  window.addEventListener("storage", (event) => {
    if (event.key === "admin_logged_in") {
      isLoggedIn.value = event.newValue === "true";
      role.value = localStorage.getItem("admin_role") || "";
      name.value = localStorage.getItem("admin_name") || "";
    }
  });
}

export function useAuth() {
  const isAdmin = computed(() => role.value === "admin");
  const isModerator = computed(() => role.value === "moderator");

  const login = async (credentials) => {
    const res = await adminAuthApi.login(credentials);
    if (res.data.mfa_required === true) return res.data;
    if (res.data.success) {
      isLoggedIn.value = true;
      role.value = res.data.role || "";
      name.value = res.data.name || "Сотрудник";

      localStorage.setItem("admin_logged_in", "true");
      localStorage.setItem("admin_role", role.value);
      localStorage.setItem("admin_name", name.value);
      return res.data;
    }
    throw new Error(res.data?.error || "Неверный ответ сервера");
  };

  const logout = async () => {
    await adminAuthApi.logout();
    clearAdminSession();
  };

  const validateSession = async () => {
    const { data } = await adminAuthApi.me();
    if (
      !Number.isInteger(data?.id) ||
      data.id <= 0 ||
      !["admin", "moderator"].includes(data.role)
    )
      throw new Error("Сервер не подтвердил права доступа.");
    adminID.value = data.id;
    initialSetup.value = data.initial_setup === true;
    role.value = data.role;
    name.value = data.name || data.login || "Сотрудник";
    localStorage.setItem("admin_role", role.value);
    localStorage.setItem("admin_name", name.value);
    return data;
  };

  return {
    isLoggedIn,
    role,
    name,
    isAdmin,
    isModerator,
    adminID,
    initialSetup,
    validateSession,
    login,
    logout,
  };
}
