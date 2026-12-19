const app = new URL(self.location.href).searchParams.get('app') === 'admin' ? 'admin' : 'account'
const cacheName = `fusion-${app}-static-v1`
const staticAsset = /^\/assets\/.+\.(?:js|css|woff2?|png|svg|webp)$/i

self.addEventListener('install', (event) => {
  event.waitUntil(caches.open(cacheName).then((cache) => cache.add('/pwa-offline.html')))
})

self.addEventListener('activate', (event) => {
  event.waitUntil((async () => {
    const names = await caches.keys()
    await Promise.all(names.filter((name) => name.startsWith(`fusion-${app}-static-`) && name !== cacheName).map((name) => caches.delete(name)))
    await self.clients.claim()
  })())
})

self.addEventListener('message', (event) => {
  if (event.data?.type === 'SKIP_WAITING') self.skipWaiting()
})

self.addEventListener('fetch', (event) => {
  const request = event.request
  if (request.method !== 'GET') return
  const url = new URL(request.url)
  if (url.origin !== self.location.origin) return

  // API responses, logos, payment URLs, documents and subscriptions always go
  // directly to the network. No private or mutable application data is cached.
  if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/payment/') || url.pathname === '/logo.png') return

  if (request.mode === 'navigate') {
    event.respondWith(fetch(request).catch(async () => {
      const cache = await caches.open(cacheName)
      return (await cache.match('/pwa-offline.html')) || Response.error()
    }))
    return
  }

  if (staticAsset.test(url.pathname)) {
    event.respondWith((async () => {
      const cache = await caches.open(cacheName)
      const cached = await cache.match(request)
      if (cached) return cached
      const response = await fetch(request)
      if (response.ok && response.type === 'basic') await cache.put(request, response.clone())
      return response
    })())
  }
})
