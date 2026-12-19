import { ref } from "vue";

export const isLoggedIn = ref(
  localStorage.getItem("admin_logged_in") === "true",
);
export const role = ref(localStorage.getItem("admin_role") || "");
export const name = ref(localStorage.getItem("admin_name") || "");
export const adminID = ref(0);
export const initialSetup = ref(false);

export function clearAdminSession() {
  isLoggedIn.value = false;
  role.value = "";
  name.value = "";
  adminID.value = 0;
  initialSetup.value = false;
  localStorage.removeItem("admin_logged_in");
  localStorage.removeItem("admin_role");
  localStorage.removeItem("admin_name");
}
