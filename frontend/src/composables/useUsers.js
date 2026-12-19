import { ref, computed, onBeforeUnmount, watch } from "vue";
import { adminUsersApi } from "@/api";
import { useToast } from "@/composables/useToast";
import { useAuth } from "@/composables/useAuth";
export function useUsers() {
  const { showToast } = useToast(),
    { isAdmin } = useAuth();
  const users = ref([]),
    searchQuery = ref(""),
    loading = ref(false),
    loadError = ref(""),
    loaded = ref(false),
    activeFilter = ref("all"),
    currentPage = ref(1),
    pageLimit = ref(20),
    totalUsers = ref(0);
  const drawerOpen = ref(false),
    selectedUser = ref(null),
    userHistory = ref([]),
    historyLoading = ref(false),
    historyError = ref("");
  const actionModal = ref({
    open: false,
    type: "days",
    val: "",
    reason: "",
    loading: false,
    error: "",
  });
  let searchTimeout,
    sequence = 0,
    historySequence = 0,
    disposed = false;
  const filterTabs = [
    { id: "all", label: "Все" },
    { id: "active", label: "Активные" },
    { id: "inactive", label: "Неактивные" },
  ];
  const totalPages = computed(() =>
    Math.max(1, Math.ceil(totalUsers.value / pageLimit.value)),
  );
  const isExpired = (date) =>
    !date ||
    !Number.isFinite(Date.parse(date)) ||
    Date.parse(date) <= Date.now();
  const filteredUsers = computed(() => users.value);
  async function fetchUsers() {
    const seq = ++sequence;
    loading.value = true;
    loadError.value = "";
    try {
      const { data } = await adminUsersApi.getUsers({
        q: searchQuery.value,
        page: currentPage.value,
        limit: pageLimit.value,
        status: activeFilter.value,
      });
      if (disposed || seq !== sequence) return;
      const list = Array.isArray(data) ? data : data?.data;
      if (
        !Array.isArray(list) ||
        (!Array.isArray(data) && !Number.isInteger(data.total))
      )
        throw Error("Сервер вернул неверный список клиентов.");
      users.value = list;
      totalUsers.value = Array.isArray(data) ? data.length : data.total;
      loaded.value = true;
      if (currentPage.value > totalPages.value) {
        currentPage.value = totalPages.value;
        return fetchUsers();
      }
    } catch (e) {
      if (!disposed && seq === sequence)
        loadError.value = e.message || "Не удалось загрузить клиентов.";
    } finally {
      if (seq === sequence && !disposed) loading.value = false;
    }
  }
  function changePage(page) {
    if (loading.value || page < 1 || page > totalPages.value) return;
    currentPage.value = page;
    fetchUsers();
  }
  function debouncedSearch() {
    currentPage.value = 1;
    sequence++;
    loading.value = true;
    clearTimeout(searchTimeout);
    searchTimeout = setTimeout(fetchUsers, 300);
  }
  watch(activeFilter, () => {
    clearTimeout(searchTimeout);
    currentPage.value = 1;
    fetchUsers();
  });
  async function fetchHistory() {
    if (!selectedUser.value) return;
    const id = selectedUser.value.id,
      seq = ++historySequence;
    historyLoading.value = true;
    historyError.value = "";
    try {
      const { data } = await adminUsersApi.getUserHistory(id);
      if (disposed || seq !== historySequence || id !== selectedUser.value?.id)
        return;
      if (!Array.isArray(data))
        throw Error("Не удалось получить историю клиента.");
      userHistory.value = data;
    } catch (e) {
      if (!disposed && seq === historySequence) historyError.value = e.message;
    } finally {
      if (seq === historySequence && !disposed) historyLoading.value = false;
    }
  }
  function openUser(user) {
    if (actionModal.value.loading) return;
    selectedUser.value = { ...user };
    drawerOpen.value = true;
    userHistory.value = [];
    fetchHistory();
  }
  async function refreshSelected() {
    if (!selectedUser.value || actionModal.value.loading) return;
    actionModal.value.loading = true;
    try {
      const { data } = await adminUsersApi.getUsers({
        q: selectedUser.value.id,
        limit: 1,
        status: "all",
      });
      const list = Array.isArray(data) ? data : data?.data;
      const record = list?.find((user) => user.id === selectedUser.value.id);
      if (!record) throw Error("Клиент не найден. Обновите список.");
      selectedUser.value = { ...record };
      actionModal.value.error =
        "Карточка обновлена. Проверьте срок, лимит и историю перед повторным изменением.";
      fetchHistory();
    } catch (e) {
      actionModal.value.error = e.message;
    } finally {
      actionModal.value.loading = false;
    }
  }
  function openActionModal(type) {
    if (!isAdmin.value || !selectedUser.value) return;
    actionModal.value = {
      open: true,
      type,
      val: type === "devices" ? selectedUser.value.devices || 3 : "",
      reason: "",
      loading: false,
      error: "",
    };
  }
  async function executeAction({ type, value, reason }) {
    if (!isAdmin.value || !selectedUser.value || actionModal.value.loading)
      return;
    const amount = Number(value);
    if (
      !Number.isInteger(amount) ||
      (type === "days"
        ? amount === 0 || Math.abs(amount) > 3650
        : amount < 1 || amount > 10)
    ) {
      actionModal.value.error =
        "Проверьте значение: дни от −3650 до 3650, кроме нуля; устройства от 1 до 10.";
      return;
    }
    if (!reason?.trim() || reason.trim().length > 500) {
      actionModal.value.error = "Укажите причину изменения (до 500 символов).";
      return;
    }
    actionModal.value.loading = true;
    actionModal.value.error = "";
    const user = selectedUser.value;
    try {
      let data;
      if (type === "days")
        ({ data } = await adminUsersApi.addDays({
          user_id: user.id,
          days: amount,
          reason: reason.trim(),
          expected_revision: user.revision,
          expected_expire_at: user.expire_at ?? null,
        }));
      else
        ({ data } = await adminUsersApi.setDevices({
          user_id: user.id,
          devices: amount,
          reason: reason.trim(),
          expected_revision: user.revision,
          expected_devices: user.devices || 3,
        }));
      if (data?.revision) user.revision = data.revision;
      if (data?.expire_at !== undefined) user.expire_at = data.expire_at;
      if (data?.devices !== undefined) user.devices = data.devices;
      actionModal.value.open = false;
      showToast("Изменения сохранены");
      await fetchUsers();
      const refreshed = users.value.find((u) => u.id === user.id);
      if (refreshed && selectedUser.value?.id === user.id)
        selectedUser.value = { ...refreshed };
      if (selectedUser.value?.id === user.id) fetchHistory();
    } catch (e) {
      actionModal.value.error = e.message;
    } finally {
      actionModal.value.loading = false;
    }
  }
  onBeforeUnmount(() => {
    disposed = true;
    sequence++;
    historySequence++;
    clearTimeout(searchTimeout);
  });
  return {
    users,
    searchQuery,
    loading,
    loadError,
    loaded,
    activeFilter,
    currentPage,
    pageLimit,
    totalUsers,
    totalPages,
    filterTabs,
    filteredUsers,
    drawerOpen,
    selectedUser,
    userHistory,
    historyLoading,
    historyError,
    actionModal,
    isExpired,
    fetchUsers,
    fetchHistory,
    refreshSelected,
    changePage,
    debouncedSearch,
    openUser,
    openActionModal,
    executeAction,
  };
}
