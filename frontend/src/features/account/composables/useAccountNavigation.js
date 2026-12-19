import { ref, computed, watch, nextTick } from 'vue'
import { useRouter, useRoute } from 'vue-router'

export function useAccountNavigation(branding) {
  const router = useRouter(),
    route = useRoute()
  const purchaseTarget = ref(
    route.query.target === 'bypass' ? 'bypass' : 'subscription',
  )
  function openTraffic() {
    openPurchase('bypass')
  }
  function renewSubscription() {
    openPurchase('subscription')
  }
  function openPurchase(target) {
    purchaseTarget.value = target
    router.push({
      path: '/dashboard',
      query: { ...route.query, section: 'billing', target },
    })
  }
  watch(
    () => route.query.target,
    (value) => {
      if (route.query.section === 'billing')
        purchaseTarget.value = value === 'bypass' ? 'bypass' : 'subscription'
    },
  )
  const navigation = [
    { id: 'overview', label: 'Главная', icon: 'home' },
    { id: 'connect', label: 'Подключение', icon: 'sliders' },
    { id: 'help', label: 'Помощь', icon: 'help' },
    { id: 'profile', label: 'Профиль', icon: 'user-circle' },
  ]
  const mobileNavigation = navigation
  const section = computed(() =>
    [...navigation.map((n) => n.id), 'profile', 'devices', 'billing'].includes(
      route.query.section,
    )
      ? route.query.section
      : 'overview',
  )
  const navigationSection = computed(() =>
    ['billing', 'devices'].includes(section.value) ? 'overview' : section.value,
  )
  const activeNavigationIndex = computed(() =>
    Math.max(
      0,
      navigation.findIndex((item) => item.id === navigationSection.value),
    ),
  )
  const sectionLink = (id) => ({
    path: '/dashboard',
    query: { ...route.query, section: id },
  })
  const go = (id) => router.push(sectionLink(id))
  const mainElement = ref(null)
  watch(section, async () => {
    await nextTick()
    window.scrollTo(0, 0)
    mainElement.value?.focus({ preventScroll: true })
  })
  const pageTitle = computed(
    () =>
      ({
        overview: 'Мой доступ',
        connect: 'Подключение',
        billing: 'Покупки',
        devices: 'Мои устройства',
        help: 'Чем помочь?',
        profile: 'Профиль',
      })[section.value],
  )
  watch(
    pageTitle,
    (title) => {
      document.title = `${title} · ${branding.name}`
    },
    { immediate: true },
  )
  return {
    router,
    route,
    purchaseTarget,
    openTraffic,
    renewSubscription,
    navigation,
    mobileNavigation,
    section,
    navigationSection,
    activeNavigationIndex,
    sectionLink,
    go,
    mainElement,
    pageTitle,
  }
}
