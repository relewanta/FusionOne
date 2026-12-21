import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import path from 'path'
import { createDevMockApiPlugin } from './tests/visual-preview/dev-mock-api.js'

const devMockApi = process.env.FUSION_DEV_MOCK_API === '1'

export default defineConfig({
  plugins: [
    vue(),
    ...(devMockApi ? [createDevMockApiPlugin()] : []),
    {
      name: 'miniapp-history',
      configureServer(server) {
        server.middlewares.use((req, _res, next) => {
          if (
            req.method === 'GET' &&
            req.headers.accept?.includes('text/html')
          ) {
            const path = (req.url || '').split('?')[0]
            if (/^\/app(?:\/|$)/.test(path)) req.url = '/app.html'
            else if (/^\/admin(?:\/mfa-recovery)?\/?$/.test(path))
              req.url = '/admin.html'
            else if (/^\/dashboard\/?$/.test(path)) req.url = '/account.html'
          }
          next()
        })
      },
    },
  ],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  build: {
    rollupOptions: {
      input: {
        main: path.resolve(__dirname, 'index.html'),
        miniapp: path.resolve(__dirname, 'app.html'),
        admin: path.resolve(__dirname, 'admin.html'),
        account: path.resolve(__dirname, 'account.html'),
      },
    },
  },
  server: {
    host: process.env.FUSION_DEV_HTTPS === '1' ? '0.0.0.0' : undefined,
    strictPort: process.env.FUSION_DEV_HTTPS === '1',
    allowedHosts:
      process.env.FUSION_DEV_ALLOWED_HOSTS?.split(',')
        .map((host) => host.trim())
        .filter(Boolean) || undefined,
    hmr:
      process.env.FUSION_DEV_HTTPS === '1'
        ? { protocol: 'wss', clientPort: 443, path: '/__vite_hmr' }
        : undefined,
    proxy: devMockApi
      ? {}
      : {
          '/api': {
            target: 'http://localhost:8080',
            changeOrigin: true,
          },
          '/logo.png': {
            target: 'http://localhost:8080',
            changeOrigin: true,
          },
        },
  },
})
