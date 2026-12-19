<template><AppIcon :name="resolved" :size="size" /></template>
<script setup>
import { computed, normalizeClass, useAttrs } from "vue";
import AppIcon from "@/miniapp/components/AppIcon.vue";
const props = defineProps({
  name: { type: [String, Array, Object], default: "circle" },
  size: { type: [String, Number], default: "1em" },
});
const aliases = {
  "apple-logo": "apple-logo",
  "android-logo": "android-logo",
  "windows-logo": "windows-logo",
  "dots-six-vertical": "dots-six-vertical",
  "squares-four": "grid",
  "users-three": "users",
  user: "user-circle",
  "user-plus": "users",
  "users-slash": "users",
  "gear-six": "settings",
  ticket: "tag",
  "paper-plane-tilt": "send",
  "magnifying-glass": "search",
  list: "menu",
  "sign-out": "logout",
  "pencil-simple": "edit",
  "warning-circle": "alert",
  warning: "alert",
  key: "lock",
  "lock-key": "lock",
  "check-circle": "check",
  "caret-right": "chevron-right",
  "caret-left": "arrow-left",
  "caret-down": "chevron-down",
  "arrow-square-out": "arrow-up-right",
  "floppy-disk": "check",
  lightning: "zap",
  question: "help",
  "app-window": "grid",
  palette: "settings",
  link: "link",
  "clock-counter-clockwise": "clock",
  "spinner-gap": "spinner",
  "currency-rub": "credit-card",
  "chart-line-up": "chart",
  crown: "shield-check",
  command: "search",
  "upload-simple": "upload",
  "download-simple": "download",
  image: "image",
  eye: "eye",
  paperclip: "link",
  robot: "robot",
  megaphone: "megaphone",
  "dots-three": "more",
  "arrows-clockwise": "refresh",
};
const attrs = useAttrs();
const resolved = computed(() => {
  const values = normalizeClass([props.name, attrs.class]);
  const raw =
    values
      .split(/\s+/)
      .find(
        (x) =>
          x.startsWith("ph-") &&
          !["ph-bold", "ph-fill", "ph-light", "ph-regular"].includes(x),
      )
      ?.slice(3) || (typeof props.name === "string" ? props.name : "circle");
  return aliases[raw] || raw;
});
</script>
