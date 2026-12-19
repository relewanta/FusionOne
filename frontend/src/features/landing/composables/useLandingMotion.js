import { onMounted, ref } from 'vue'

export function useLandingMotion() {
  const ready = ref(false)
  const galleryScene = ref(0)

  function refresh() {
    ready.value = true
  }

  function selectGalleryScene(index) {
    galleryScene.value = Math.max(0, Math.min(2, Number(index) || 0))
  }

  onMounted(refresh)

  return { refresh, ready, galleryScene, selectGalleryScene }
}
