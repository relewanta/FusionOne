import { ref, computed, watch, nextTick } from 'vue'
import { useRouter, useRoute } from 'vue-router'

export function useAccountNavigation(branding) {
  const router = useRouter(),
    route = useRoute()
  const purchaseTarget = ref(
    ['bypass', 'devices'].includes(route.query.target)
      ? route.query.target
      : 'subscription',
  )
  function openTraffic() {
    openPurchase('bypass')
  }
  function renewSubscription() {
    openPurchase('subscription')
  }
  function openPurchase(target) {
    purchaseTarget.value = target
    const query = { ...route.query, section: 'billing', target }
    delete query.order
    router.push({
      path: '/dashboard',
      query,
    })
  }
  watch(
    () => route.query.target,
    (value) => {
      if (route.query.section === 'billing')
        purchaseTarget.value = ['bypass', 'devices'].includes(value)
          ? value
          : 'subscription'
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
    navigation.some((item) => item.id === section.value) ? section.value : null,
  )
  const activeNavigationIndex = computed(() =>
    navigation.findIndex((item) => item.id === navigationSection.value),
  )
  const sectionLink = (id) => {
    const query = { ...route.query, section: id }
    if (query.target === 'device-extension') delete query.target
    if (id !== 'billing') delete query.order
    return { path: '/dashboard', query }
  }
  const go = (id) => router.push(sectionLink(id))
  const mainElement = ref(null)
  const devicePurchase = computed(
    () =>
      section.value === 'devices' && route.query.target === 'device-extension',
  )
  function returnToDevices() {
    router.push({ path: '/dashboard', query: { section: 'devices' } })
  }
  watch([section, devicePurchase], async () => {
    await nextTick()
    window.scrollTo(0, 0)
    mainElement.value?.focus({ preventScroll: true })
  })
  const pageTitle = computed(() =>
    devicePurchase.value
      ? 'Дополнительные места'
      : {
          overview: 'Мой доступ',
          connect: 'Подключение',
          billing: 'Покупки',
          devices: 'Мои устройства',
          help: 'Чем помочь?',
          profile: 'Профиль',
        }[section.value],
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
    devicePurchase,
    returnToDevices,
  }
}
