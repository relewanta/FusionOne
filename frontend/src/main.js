import { installHttpSessionHandling } from '@/app/httpSession'
import { createApp } from 'vue'
import App from './App.vue'
import router from './router'
import './assets/style.css'

installHttpSessionHandling(router)

const app = createApp(App)
app.use(router)
app.mount('#app')
