import { createRouter, createWebHistory } from 'vue-router'
import { webApi } from '@/api'
import {
  beginAccountEntry,
  clearAccountEntry,
  finishAccountEntry,
  requiredAccountStep,
} from '@/app/accountEntry'
import { createUserRouteGuard } from '@/app/userRouteGuard'
import { useUserAuth } from '@/composables/useUserAuth'
import {
  authDestination,
  resumeOrder,
} from '@/features/billing/model/orderReturn'

const routes = [
  {
    path: '/orders/:id',
    name: 'Order',
    meta: { requiresUser: true },
    component: () => import('@/views/OrderView.vue'),
  },
  {
    path: '/',
    name: 'Home',
    component: () => import('@/views/HomeView.vue'),
  },
  {
    path: '/guides',
    name: 'Guides',
    component: () => import('@/features/help/components/HelpCenter.vue'),
  },
  {
    path: '/guides/:slug',
    name: 'GuideArticle',
    component: () => import('@/features/help/components/HelpCenter.vue'),
  },
  {
    path: '/documents/:kind',
    name: 'LegalDocument',
    component: () =>
      import('@/features/legal/components/PublicLegalDocument.vue'),
  },
  {
    path: '/documents/:kind/:version',
    name: 'LegalDocumentRevision',
    component: () =>
      import('@/features/legal/components/PublicLegalDocument.vue'),
  },
  {
    path: '/login',
    name: 'Login',
    component: () => import('@/views/LoginView.vue'),
  },
  {
    path: '/register',
    name: 'Register',
    component: () => import('@/views/RegisterView.vue'),
  },
  {
    path: '/onboarding',
    name: 'Onboarding',
    meta: { requiresUser: true },
    component: () => import('@/views/OnboardingView.vue'),
  },
  {
    path: '/dashboard',
    name: 'Dashboard',
    meta: { requiresUser: true },
    component: () => import('@/views/DashboardView.vue'),
  },
  {
    path: '/admin',
    alias: ['/admin.html'],
    name: 'Admin',
    component: () => import('@/views/AdminView.vue'),
  },
  {
    path: '/admin/mfa-recovery',
    name: 'AdminMFARecovery',
    component: () => import('@/views/AdminMFARecoveryView.vue'),
  },
  {
    path: '/:pathMatch(.*)*',
    component: () => import('@/views/NotFoundView.vue'),
  },
]

// The UI kit is a design preview with synthetic fixtures, not a production
// admin surface. Keep it available in development only.
if (import.meta.env.DEV) {
  routes.unshift({
    path: '/admin-ui-kit',
    name: 'AdminUIKit',
    component: () => import('@/views/AdminUIKitView.vue'),
  })
}

const router = createRouter({
  history: createWebHistory(),
  routes,
  scrollBehavior(to, from, saved) {
    return saved || (to.path !== from.path ? { top: 0 } : undefined)
  },
})

const { validateSession } = useUserAuth()
router.beforeEach(
  createUserRouteGuard(validateSession, {
    getConfig: webApi.getConfig,
    requiredStep: requiredAccountStep,
    hasLoginHint: () => localStorage.getItem('user_logged_in') === 'true',
    authDestination: (to) => authDestination(to.query.order),
    routeQuery: (to) => {
      const order = to.name === 'Order' ? resumeOrder(to.params.id) : ''
      return order ? { ...to.query, order } : to.query
    },
    setPending: beginAccountEntry,
  }),
)
router.afterEach((to, _from, failure) => {
  if (failure) clearAccountEntry()
  else if (!to.meta.requiresUser) clearAccountEntry()
})
router.onError(() => {
  finishAccountEntry()
})

export default router
