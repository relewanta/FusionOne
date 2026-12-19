import { installPressFeedback } from '@/app/pressFeedback'
import { installHttpSessionHandling } from '@/app/httpSession'
import { createApp } from 'vue'
import App from './App.vue'
import AppIcon from './components/AppIcon.vue'
import router from './router'
import './styles/base.css' // Переиспользуем базовые стили (Tailwind)
import './styles/miniapp.css' // Визуальная система Mini App

installHttpSessionHandling()

const app = createApp(App)
app.component('AppIcon', AppIcon)
app.use(router)
app.mount('#app')

const stopFeedback = installPressFeedback()
if (import.meta.hot) import.meta.hot.dispose(stopFeedback)
