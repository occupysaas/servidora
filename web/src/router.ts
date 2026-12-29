import { createRouter, createWebHistory } from 'vue-router'
import NotFoundPage from './pages/NotFoundPage.vue'
import SignInPage from './pages/SignInPage.vue'
import { useSessionStore } from './stores/session'

declare module 'vue-router' {
  interface RouteMeta {
    /** Message key of the page's name, for its heading and the browser tab. */
    title: string
    /** Can be opened without signing in. */
    public?: boolean
    /** Only administrators see it in the navigation. The server checks it itself. */
    administrator?: boolean
    /** Self-service portal surface without the staff navigation sidebar. */
    portal?: boolean
  }
}

/** Pages in the navigation, in order. */
export const navigation = [
  { path: '/', meta: { title: 'nav.home' }, component: () => import('./pages/HomePage.vue') },
  { path: '/queue', meta: { title: 'queue.title' }, component: () => import('./queue/QueuePage.vue') },
  { path: '/catalog', meta: { title: 'catalog.title' }, component: () => import('./catalog/CatalogPage.vue') },
  { path: '/requests', meta: { title: 'request.mine' }, component: () => import('./requests/RequestsPage.vue') },
  { path: '/approvals', meta: { title: 'approval.title' }, component: () => import('./approvals/ApprovalsPage.vue') },
  { path: '/portal', meta: { title: 'portal.nav', portal: true }, component: () => import('./portal/PortalPage.vue') },
  { path: '/changes', meta: { title: 'change.title' }, component: () => import('./changes/ChangesPage.vue') },
  { path: '/reports', meta: { title: 'reports.title' }, component: () => import('./reports/ReportsPage.vue') },
  { path: '/tables', meta: { title: 'tables.title', administrator: true }, component: () => import('./admin/TablesPage.vue') },
  { path: '/slas', meta: { title: 'sla.title', administrator: true }, component: () => import('./sla/SlasPage.vue') },
  { path: '/flows', meta: { title: 'flows.title', administrator: true }, component: () => import('./flows/FlowsPage.vue') },
  { path: '/imports', meta: { title: 'imports.title', administrator: true }, component: () => import('./imports/ImportPage.vue') },
  { path: '/gidora', meta: { title: 'gidora.title', administrator: true }, component: () => import('./gidora/GidoraSettingsPage.vue') },
  { path: '/email', meta: { title: 'emailAdmin.title', administrator: true }, component: () => import('./email/EmailPage.vue') },
  { path: '/log', meta: { title: 'log.title', administrator: true }, component: () => import('./pages/LogPage.vue') },
]

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    ...navigation,
    { path: '/records/:table', meta: { title: 'nav.records' }, component: () => import('./records/RecordsPage.vue') },
    { path: '/account', meta: { title: 'account.title' }, component: () => import('./pages/AccountPage.vue') },
    { path: '/approve', meta: { title: 'approval.one', public: true }, component: () => import('./approvals/LinkPage.vue') },
    { path: '/sign-in', meta: { title: 'signIn.title', public: true }, component: SignInPage },
    { path: '/:path(.*)*', meta: { title: 'notFound.title' }, component: NotFoundPage },
  ],
  scrollBehavior: (to, from, saved) => saved ?? (to.path === from.path ? false : { top: 0 }),
})

/** The page to open after signing in: the `to` in the address, if it is one of ours. */
export const afterSignIn = (to: unknown, staff = true) => (typeof to === 'string' && /^\/(?![/\\])/.test(to) ? to : staff ? '/' : '/portal')

router.beforeEach(async (to) => {
  const session = useSessionStore()
  if (session.status === 'unknown') await session.load()
  if (session.status === 'signedOut' && !to.meta.public) return { path: '/sign-in', query: to.fullPath === '/' ? {} : { to: to.fullPath } }
  if (session.status === 'signedIn' && to.path === '/sign-in') return afterSignIn(to.query.to, session.user?.staff)
  if (session.status === 'signedIn' && to.path === '/' && !session.user?.staff) return '/portal'
})
