import { ref, onMounted, onBeforeUnmount, computed } from "vue";
// visualViewport follows the software keyboard, including Telegram WebViews.
export function useSupportViewport() {
  const height = ref(window.visualViewport?.height || window.innerHeight),
    top = ref(window.visualViewport?.offsetTop || 0);
  let frame;
  function sync() {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => {
      height.value = window.visualViewport?.height || window.innerHeight;
      top.value = window.visualViewport?.offsetTop || 0;
    });
  }
  onMounted(() => {
    window.visualViewport?.addEventListener("resize", sync);
    window.visualViewport?.addEventListener("scroll", sync);
    window.addEventListener("resize", sync);
  });
  onBeforeUnmount(() => {
    cancelAnimationFrame(frame);
    window.visualViewport?.removeEventListener("resize", sync);
    window.visualViewport?.removeEventListener("scroll", sync);
    window.removeEventListener("resize", sync);
  });
  return computed(() => ({
    "--support-height": height.value + "px",
    "--support-top": top.value + "px",
  }));
}
