import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import { sitePrefix } from './admin'
import PriceList from './views/PriceList.vue'
import RefundContact from './views/RefundContact.vue'
import 'element-plus/es/components/button/style/css'
import 'element-plus/es/components/input/style/css'
import 'element-plus/es/components/table/style/css'
import 'element-plus/es/components/dialog/style/css'
import './style.css'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: sitePrefix + '/:scope(platform|tenant)/image-prices', component: PriceList },
    { path: sitePrefix + '/:scope(platform|tenant)/refund-contact', component: RefundContact },
    { path: '/:pathMatch(.*)*', component: { render: () => null } },
  ],
})

createApp(App).use(router).mount('#app')
