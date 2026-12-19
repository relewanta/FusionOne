<template>
  <div class="miniapp-layout">
    <main class="app-main">
      <button
        v-if="supportState.unread_count"
        class="support-notification m-support-notification"
        type="button"
        @click="supportOpen = true"
      >
        <span
          ><strong
            >Поддержка ответила
            <span class="support-unread-count">{{
              supportState.unread_count > 99 ? "99+" : supportState.unread_count
            }}</span></strong
          ><small>{{
            supportState.last_sender_type === "admin"
              ? supportState.last_message
              : "Откройте переписку"
          }}</small></span
        >
      </button>
      <PaymentStatus :user-id="String(user.id || '')" :show-summary="route.path === '/' || billingOpen" @fulfilled="fulfilled" />
      <div class="page-stage"><TrialActivation v-if="billingOpen && profile?.trial_pending && !profile?.has_bought" :status="profile.trial_status" /><router-view v-else v-slot="{ Component }"
        ><Transition name="page" @before-enter="element => { element.inert = false }" @leave-cancelled="element => { element.inert = false }" @before-leave="element => { element.inert = true }"
          ><component
            :is="billingOpen ? HomeView : Component"
            :key="billingOpen ? '/' : route.path" /></Transition
      ></router-view></div>
    </main>
    <nav class="app-nav" aria-label="Основная навигация">
      <div class="nav-shell">
        <div class="nav-grid">
          <span
            class="nav-indicator"
            aria-hidden="true"
            :style="{ '--nav-index': Math.max(0, activeIndex) }"
          ></span>
          <router-link
            v-for="(item, i) in navItems"
            :key="item.path"
            :to="item.path"
            class="nav-item"
            :class="{ 'is-active': i === activeIndex }"
            :aria-current="i === activeIndex ? 'page' : undefined"
            ><AppIcon :name="item.icon" :size="22" weight="bold" /><span
              >{{ item.label
              }}<span
                v-if="item.path === '/support' && supportState.unread_count"
                class="support-nav-dot"
                aria-label="Есть непрочитанные ответы"
              ></span></span
          ></router-link>
        </div>
      </div>
    </nav>
    <UserSupportChat v-model="supportOpen" :user-id="String(user.id || '')" />
    <BottomSheet
      contained
      :model-value="billingOpen"
      :title="purchaseTitle"
      @update:model-value="dismissBilling"
      @closed="billingRetained = false"
    >
      <BillingView
        v-if="billingOpen || billingRetained"
        embedded
        @checkout-started="dismissBilling(false)"
      />
    </BottomSheet>
  </div>
</template>
<script setup>
import TrialActivation from '@/components/account/TrialActivation.vue'
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import UserSupportChat from "@/components/support/UserSupportChat.vue";
import { useSupportInboxPolling } from "@/composables/useSupportInbox";
import { useRoute, useRouter } from "vue-router";
import PaymentStatus from "@/components/account/PaymentStatus.vue";
import BottomSheet from "../components/BottomSheet.vue";
import HomeView from "../views/HomeView.vue";
import BillingView from "../views/BillingView.vue";
import { useMiniappData } from "../composables/useMiniappData";
const route = useRoute(),
  router = useRouter(),
  { load, user, profile } = useMiniappData();
const supportOpen = ref(false),
  { state: supportState } = useSupportInboxPolling(() => user.value.id);
const openSupport = () => {
  supportOpen.value = true;
};
watch(
  () => [route.query.chat, user.value.id],
  ([chat, id]) => {
    if (chat === "1" && id) supportOpen.value = true;
  },
  { immediate: true },
);
watch(supportOpen, (open) => {
  if (!open && route.query.chat) {
    const query = { ...route.query };
    delete query.chat;
    router.replace({ query });
  }
});
const billingOpen = computed(() => route.path === "/billing"),
  billingRetained = ref(false),
  purchaseTitle = computed(() => {
    if (route.query.target === "bypass") return "Добавить обходной трафик";
    return profile.value?.has_active_vpn && profile.value?.has_bought
      ? "Продлить подписку"
      : "Оформить подписку";
  });
watch(
  () => billingOpen.value,
  (open) => {
    if (open) {
      billingRetained.value = true;
    }
  },
  { immediate: true },
);
const navItems = [
  {
    path: "/",
    label: "Главная",
    icon: "home",
    match: ["/", "/billing", "/devices"],
  },
  { path: "/setup", label: "Настройка", icon: "sliders", match: ["/setup"] },
  { path: "/support", label: "Помощь", icon: "help", match: ["/support"] },
  {
    path: "/account",
    label: "Профиль",
    icon: "user-circle",
    match: ["/account"],
  },
];
const activeIndex = computed(() =>
  navItems.findIndex((item) =>
    item.match.some((base) =>
      base === "/"
        ? route.path === "/"
        : route.path === base || route.path.startsWith(base + "/"),
    ),
  ),
);
function dismissBilling(value) {
  if (value === false && billingOpen.value) router.replace("/");
}
function fulfilled() {
  load();
  window.dispatchEvent(new Event("fusion:purchase-fulfilled"));
}
const onVisible = () => {
  if (document.visibilityState === "visible") load();
};
onMounted(() => {
  document.addEventListener("visibilitychange", onVisible);
  window.addEventListener("fusion:open-support", openSupport);
});
onUnmounted(() => {
  document.removeEventListener("visibilitychange", onVisible);
  window.removeEventListener("fusion:open-support", openSupport);
});
</script>
<style scoped>
.m-support-notification {
  width: calc(100% - 36px);
  margin: 0 18px 16px;
}
.miniapp-layout {
  width: 100%;
  max-width: 1120px;
  min-height: 100dvh;
  margin: 0 auto;
  position: relative;
  padding-top: var(--tg-content-safe-area-inset-top, 0px);
}
.app-main {
  padding-top: 20px;
  padding-bottom: calc(105px + env(safe-area-inset-bottom));
}
.app-nav {
  position: fixed;
  bottom: 0;
  inset-inline: 0;
  z-index: 50;
  display: flex;
  justify-content: center;
  padding: 8px 17px calc(13px + env(safe-area-inset-bottom));
  pointer-events: none;
}
.nav-shell {
  width: 100%;
  max-width: 566px;
  padding: 7px;
  background:
    linear-gradient(160deg, rgba(54, 53, 62, 0.35), rgba(18, 18, 23, 0.4)),
    rgba(20, 20, 26, 0.86);
  border: 1px solid rgba(220, 236, 250, 0.16);
  border-radius: 100px;
  backdrop-filter: blur(16px) saturate(120%);
  -webkit-backdrop-filter: blur(16px) saturate(120%);
  box-shadow:
    0 6px 18px #0005,
    inset 0 1px 0 #ffffff14,
    inset 0 -1px 0 #ffffff08;
  pointer-events: auto;
}
.nav-grid {
  position: relative;
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  isolation: isolate;
}
.nav-indicator {
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  width: 25%;
  z-index: -1;
  border-radius: 100px;
  background: linear-gradient(135deg, #ffffff, #e8f0f7);
  box-shadow:
    inset 0 1px 0 #fff,
    0 2px 10px #0003;
  transform: translateX(calc(var(--nav-index) * 100%));
  transition: transform 460ms cubic-bezier(0.22, 0.9, 0.26, 1.025);
}
.nav-item {
  min-height: 55px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-direction: column;
  gap: 6px;
  color: var(--m-muted);
  border-radius: 100px;
  font-size: 12px;
  font-weight: 550;
  white-space: nowrap;
  min-width: 0;
  transition:
    color 240ms,
    transform 110ms;
}
.nav-item.is-active {
  color: #172333;
}
.nav-item.is-active svg {
  filter: none;
}
.nav-item svg {
  transition: transform 260ms;
}
.nav-item.is-active svg {
  transform: translateY(-1px);
}
@media (min-width: 370px) {
  .nav-item {
    font-size: 12px;
  }
}
@media (prefers-reduced-transparency: reduce) {
  .nav-shell {
    background: var(--m-surface-2);
    backdrop-filter: none;
    -webkit-backdrop-filter: none;
  }
}
@media (max-width: 350px) {
  .app-nav {
    padding-inline: 10px;
  }
  .nav-shell {
    padding: 5px;
  }
  .nav-item {
    font-size: 11px;
    min-height: 55px;
    gap: 5px;
  }
}
.page-stage{position:relative;min-height:calc(100svh - 180px)}
.page-enter-active {
  transition:
    opacity 220ms var(--m-ease),
    transform 220ms var(--m-ease);
}
.page-leave-active { position:absolute;inset:0;pointer-events:none;transition:opacity 140ms ease; }
.page-enter-from {
  opacity: 0.35;
  transform: translateY(4px);
}
.page-leave-to {
  opacity: 0;
}
@media(prefers-reduced-motion:reduce){.page-enter-active,.page-leave-active{transition:none}.page-enter-from{transform:none}}
@media (min-width: 920px) {
  .miniapp-layout {
    padding-left: 214px;
    min-height: 750px;
    margin-top: 30px;
    border: 1px solid var(--m-line);
    border-radius: 24px;
  }
  .app-main {
    padding: 24px 8px 30px;
  }
  .app-nav {
    position: absolute;
    top: 108px;
    left: 18px;
    right: auto;
    bottom: auto;
    width: 177px;
    padding: 0;
  }
  .nav-shell {
    border-radius: 20px;
    padding: 7px;
  }
  .nav-grid {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }
  .nav-item {
    flex-direction: row;
    justify-content: flex-start;
    padding: 12px 15px;
    border-radius: 13px;
    min-height: 49px;
    font-size: 14px;
    gap: 12px;
  }
  .nav-indicator {
    width: 100%;
    height: 49px;
    bottom: auto;
    border-radius: 13px;
    transform: translateY(calc(var(--nav-index) * 56px));
  }
  .nav-item.is-active {
    background: transparent;
  }
  .miniapp-layout::before {
    content: "";
    position: absolute;
    left: 213px;
    top: 0;
    bottom: 0;
    width: 1px;
    background: var(--m-line);
  }
}
</style>
