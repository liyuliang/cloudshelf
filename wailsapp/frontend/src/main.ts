import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import './style.css'

const savedTheme = localStorage.getItem('cloudshelf:theme') === 'light' ? 'light' : 'dark'
document.documentElement.dataset.theme = savedTheme

createApp(App).use(createPinia()).mount('#app')
