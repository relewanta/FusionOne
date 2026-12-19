import { createRouter, createWebHistory } from 'vue-router'

// Вкладки нижней навигации: Главная · Настройка · Кабинет · Поддержка.
// Вложенные страницы (тарифы, выбор платформы) открываются поверх вкладки,
// и Telegram показывает для них кнопку «Назад».
const routes = [
  {
    path: '/',
    component: () => import('../layouts/AppLayout.vue'),
    children: [
      { path: '', name: 'MiniHome', component: () => import('../views/HomeView.vue') },
      { path: 'billing', name: 'MiniBilling', component: () => import('../views/BillingView.vue') },
      { path: 'setup', name: 'MiniSetup', component: () => import('../views/SetupView.vue') },
      { path: 'setup/devices', name: 'MiniSetupDevices', component: () => import('../views/SetupDevicesView.vue') },
      { path: 'account', name: 'MiniAccount', component: () => import('../views/AccountView.vue') },
      { path: 'support', name: 'MiniSupport', component: () => import('../views/SupportView.vue') },
      // Управление подключёнными устройствами (экран остался, в навигации его пока нет)
      { path: 'devices', name: 'MiniDevices', component: () => import('../views/DevicesView.vue') }

    ]
  },
  { path: '/:pathMatch(.*)*', component: () => import('../../views/NotFoundView.vue') }
]

const router = createRouter({
  history: createWebHistory('/app/'),
  routes,
  scrollBehavior(to, from, saved) { return saved || (to.path !== from.path ? { top: 0 } : undefined) }
})

export default router
