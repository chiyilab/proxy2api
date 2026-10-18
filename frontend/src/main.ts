import { createApp } from 'vue'
import App from './App.vue'
import router from './router'
import { installTooltip } from './utils/tooltip'
import './style.css'

installTooltip()
createApp(App).use(router).mount('#app')
