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
import UserApp from './views/UserApp.vue'
import Commerce from './views/Commerce.vue'
import Domains from './views/Domains.vue'
import Alerts from './views/Alerts.vue'
import TenantStorage from './views/TenantStorage.vue'
import Channels from './views/Channels.vue'
import CallLogs from './views/CallLogs.vue'
import RedemptionCodes from './views/RedemptionCodes.vue'
import Moderation from './views/Moderation.vue'
import SystemUpdate from './views/SystemUpdate.vue'
import ModelCatalog from './views/ModelCatalog.vue'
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
    { path: sitePrefix + '/app', component: UserApp },
    { path: sitePrefix + '/:scope(platform|tenant)/commerce', component: Commerce, props: route => ({ scope: route.params.scope }) },
    { path: sitePrefix + '/:scope(platform|tenant)/overview', component: Overview },
    { path: sitePrefix + '/platform/tenants', component: Directory, props: { kind: 'tenants' } },
    { path: sitePrefix + '/platform/domains', component: Domains },
    { path: sitePrefix + '/platform/alerts', component: Alerts },
    { path: sitePrefix + '/:scope(platform|tenant)/tenant-storage', component: TenantStorage, props: route => ({ scope: route.params.scope }) },
    { path: sitePrefix + '/tenant/storage-config', component: TenantStorage, props: { scope: 'tenant' } },
    { path: sitePrefix + '/platform/channels', component: Channels },
    { path: sitePrefix + '/platform/model-catalog', component: ModelCatalog },
    { path: sitePrefix + '/:scope(platform|tenant)/redemption-codes', component: RedemptionCodes, props: route => ({ scope: route.params.scope }) },
    { path: sitePrefix + '/:scope(platform|tenant)/call-logs', component: CallLogs, props: route => ({ scope: route.params.scope }) },
    { path: sitePrefix + '/platform/moderation', component: Moderation },
    { path: sitePrefix + '/platform/system-update', component: SystemUpdate },
    { path: sitePrefix + '/tenant/users', component: Directory, props: { kind: 'users' } },
    { path: sitePrefix + '/:scope(platform|tenant)/admins', component: Directory, props: { kind: 'admins' } },
    { path: sitePrefix + '/tenant/site-settings', component: SiteSettings },
    { path: sitePrefix + '/:scope(platform|tenant)/security', component: Security },
    { path: sitePrefix + '/:scope(platform|tenant)/pricing', component: PriceList },
    { path: sitePrefix + '/tenant/image-settings', component: ImageSettings },
    { path: sitePrefix + '/:scope(platform|tenant)/refund-contact', component: RefundContact },
    { path: sitePrefix + '/:scope(platform|tenant)/:module(roles|menus|operation-logs|login-logs|online-users|monitor)', component: SystemPage, props: route => ({ scope: route.params.scope, module: route.params.module }) },
    { path: '/:pathMatch(.*)*', component: { render: () => null } },
  ],
})

createApp(App).use(router).mount('#app')
