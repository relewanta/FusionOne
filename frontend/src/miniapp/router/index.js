import { createRouter, createWebHistory } from 'vue-router'

const routes = [
  {
    path: '/',
    component: () => import('../layouts/AppLayout.vue'),
    children: [
      { path: '', redirect: '/dashboard' },
      {
        path: 'dashboard',
        name: 'MiniDashboard',
        component: () => import('../../views/DashboardView.vue'),
        props: { miniapp: true },
      },
      {
        path: 'billing',
        redirect: (to) => ({
          path: '/dashboard',
          query: { ...to.query, section: 'billing' },
        }),
      },
      {
        path: 'setup',
        redirect: (to) => ({
          path: '/dashboard',
          query: { ...to.query, section: 'connect' },
        }),
      },
      {
        path: 'setup/devices',
        redirect: (to) => ({
          path: '/dashboard',
          query: { ...to.query, section: 'connect' },
        }),
      },
      {
        path: 'account',
        redirect: (to) => ({
          path: '/dashboard',
          query: { ...to.query, section: 'profile' },
        }),
      },
      {
        path: 'support',
        redirect: (to) => ({
          path: '/dashboard',
          query: { ...to.query, section: 'help' },
        }),
      },
      {
        path: 'guides',
        name: 'MiniGuides',
        component: () => import('@/features/help/components/HelpCenter.vue'),
      },
      {
        path: 'devices',
        redirect: (to) => ({
          path: '/dashboard',
          query: { ...to.query, section: 'devices' },
        }),
      },
    ],
  },
  {
    path: '/:pathMatch(.*)*',
    component: () => import('../../views/NotFoundView.vue'),
  },
]

const router = createRouter({
  history: createWebHistory('/app/'),
  routes,
  scrollBehavior(to, from, saved) {
    return saved || (to.path !== from.path ? { top: 0 } : undefined)
  },
})

export default router
