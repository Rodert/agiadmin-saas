import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import { sitePrefix } from './admin'
import Overview from './views/Overview.vue'
import Directory from './views/Directory.vue'
import SiteSettings from './views/SiteSettings.vue'
import Security from './views/Security.vue'
import PriceList from './views/PriceList.vue'
import RefundContact from './views/RefundContact.vue'
import ImageSettings from './views/ImageSettings.vue'
import SystemPage from './views/SystemPage.vue'
import 'element-plus/es/components/button/style/css'
import 'element-plus/es/components/input/style/css'
import 'element-plus/es/components/table/style/css'
import 'element-plus/es/components/dialog/style/css'
import 'element-plus/es/components/switch/style/css'
import 'element-plus/es/components/tree/style/css'
import './style.css'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: sitePrefix + '/:scope(platform|tenant)/overview', component: Overview },
    { path: sitePrefix + '/platform/tenants', component: Directory, props: { kind: 'tenants' } },
    { path: sitePrefix + '/tenant/users', component: Directory, props: { kind: 'users' } },
    { path: sitePrefix + '/:scope(platform|tenant)/admins', component: Directory, props: { kind: 'admins' } },
    { path: sitePrefix + '/tenant/site-settings', component: SiteSettings },
    { path: sitePrefix + '/:scope(platform|tenant)/security', component: Security },
    { path: sitePrefix + '/:scope(platform|tenant)/image-prices', component: PriceList },
    { path: sitePrefix + '/tenant/image-settings', component: ImageSettings },
    { path: sitePrefix + '/:scope(platform|tenant)/refund-contact', component: RefundContact },
    { path: sitePrefix + '/:scope(platform|tenant)/:module(channels|roles|menus|departments|posts|dicts|configs|notices|operation-logs|login-logs|online-users|jobs|codegen|monitor)', component: SystemPage, props: route => ({ scope: route.params.scope, module: route.params.module }) },
    { path: '/:pathMatch(.*)*', component: { render: () => null } },
  ],
})

createApp(App).use(router).mount('#app')
