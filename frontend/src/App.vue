<script setup>
import HelpTip from './components/HelpTip.vue'
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElButton, ElInput } from 'element-plus'
import { base, changeInitialPassword, entry, loadEntry, management, pendingChange, restoreSession, restoringSession, session, signIn, signOut } from './admin'
import AdminLayout from './layout/AdminLayout.vue'
import UserApp from './views/UserApp.vue'

const route = useRoute()
const router = useRouter()
const site = ref(null)
const account = ref('')
const password = ref('')
const tenantId = ref('')
const busy = ref(false)
const nextPassword = ref('')
const confirmPassword = ref('')
const error = ref('')
const bootError = ref('')
const appVersion = ref('')
const supported = ['platform', 'tenant'].includes(entry)
const areaName = entry === 'platform' ? '平台后台' : '租户后台'
const menuItems = computed(() => session.value?.items || [])
const flatItems = computed(() => menuItems.value.flatMap(item => item.children?.length ? item.children : [item]))
const selected = computed(() => flatItems.value.find(item => route.path === base + '/' + item.key))

watch([session, () => route.path], () => {
  if (session.value && [base, base + '/'].includes(route.path)) {
    const first = flatItems.value[0]
    if (first) router.replace(base + '/' + first.key)
  }
})
watch(session, async value => {
  // Both backends show the running version; only the platform backend
  // has the system-update page.
  if (value && !appVersion.value) {
    try { appVersion.value = (await management('version')).version } catch { /* version is informational */ }
  }
})
watch([site, selected], () => {
  document.title = [selected.value?.label, site.value?.name || areaName, 'AGI Admin'].filter(Boolean).join(' · ')
})

async function identify() {
  site.value = await loadEntry()
}
// Boot: identify the site and restore any persisted session. A transient
// failure (api still starting, network, 5xx) or a 403 keeps the stored
// session and shows a retry state; only a real 401 lands on the login
// form, still on the current route so login returns to this page.
async function boot() {
  bootError.value = ''
  const results = await Promise.allSettled([identify(), restoreSession()])
  const failed = results.find(r => r.status === 'rejected')
  if (failed && !session.value) bootError.value = failed.reason?.message || '服务暂时不可用，请稍后重试。'
}
onMounted(() => { if (supported) boot() })

async function login() {
  busy.value = true
  error.value = ''
  try {
    await signIn(account.value.trim(), password.value)
    password.value = ''
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

async function changePassword() {
  error.value = ''
  if (nextPassword.value !== confirmPassword.value) { error.value = '两次填写的密码不一致。'; return }
  busy.value = true
  try {
    await changeInitialPassword(nextPassword.value)
    nextPassword.value = ''
    confirmPassword.value = ''
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

function enterTenant() {
  if (/^[1-9]\d*$/.test(tenantId.value)) location.assign('/t/' + tenantId.value + '/tenant')
}
</script>

<template>
  <UserApp v-if="route.path.endsWith('/app')" />
  <AdminLayout v-else-if="session" :name="site?.name || areaName" :area="areaName" :account="session.account"
    :items="menuItems" :base="base" :version="appVersion" :title="selected?.label || '页面不可用'" @logout="signOut">
    <RouterView v-if="selected" :key="selected.key" :scope="entry" @brand-updated="name => { if (site) site.name = name }" />
    <div v-else class="panel">请从菜单选择当前账号可访问的页面。</div>
  </AdminLayout>

  <main v-else class="entry-page">
    <section class="entry-card">
      <div class="brand"><span class="mark" aria-hidden="true"></span> AGI Admin</div>
      <template v-if="!supported">
        <h1>管理后台</h1>
        <div class="choices"><a href="/platform">平台入口</a><a href="/tenant">租户入口</a></div>
      </template>
      <template v-else-if="bootError">
        <h1>{{ areaName }}</h1>
        <p role="alert" class="error">{{ bootError }}</p>
        <p class="muted">若已登录，登录状态已保留，服务恢复后重试即可，不必重新登录。</p>
        <ElButton type="primary" @click="boot">重试</ElButton>
        <ElButton @click="signOut(); bootError = ''">退出登录</ElButton>
      </template>
      <template v-else-if="!site">
        <h1>{{ areaName }}</h1>
        <p role="status">正在读取站点…</p>
      </template>
      <template v-else-if="site.scope !== entry">
        <h1>{{ areaName }}</h1>
        <form v-if="entry === 'tenant'" @submit.prevent="enterTenant">
          <label for="tenant-id">租户 ID<HelpTip text-key="app.tenantId" /></label>
          <ElInput id="tenant-id" v-model="tenantId" required pattern="[1-9][0-9]*" inputmode="numeric" />
          <ElButton native-type="submit" type="primary">进入租户后台</ElButton>
        </form>
        <p v-else>当前站点为 {{ site.name }}。<a :href="base.replace(/platform$/, 'tenant')">进入租户后台</a></p>
      </template>
      <template v-else-if="restoringSession">
        <h1>{{ areaName }}</h1>
        <p role="status">正在恢复登录状态…</p>
      </template>
      <template v-else-if="pendingChange">
        <h1>首次登录，请修改初始密码</h1>
        <p class="muted">账号 {{ pendingChange.account }} 使用的是初始化密码，修改后才能进入后台。新密码不能与初始密码相同。</p>
        <form @submit.prevent="changePassword">
          <label for="next-password">新密码<HelpTip text-key="app.newPassword" /></label>
          <ElInput id="next-password" v-model="nextPassword" required type="password" show-password minlength="8" maxlength="72" autocomplete="new-password" />
          <label for="confirm-password">确认新密码<HelpTip text-key="app.confirmPassword" /></label>
          <ElInput id="confirm-password" v-model="confirmPassword" required type="password" show-password autocomplete="new-password" />
          <p v-if="error" role="alert" class="error">{{ error }}</p>
          <ElButton native-type="submit" type="primary" :loading="busy">修改密码并进入后台</ElButton>
          <ElButton @click="signOut">退出登录</ElButton>
        </form>
      </template>
      <template v-else>
        <h1>{{ entry === 'tenant' ? site.name : '平台后台' }}</h1>
        <p class="muted">{{ entry === 'tenant' ? '租户管理员登录' : '平台管理员登录' }}</p>
        <form @submit.prevent="login">
          <label for="account">管理员账号<HelpTip text-key="app.account" /></label>
          <ElInput id="account" v-model="account" required maxlength="100" autocomplete="username" />
          <label for="password">密码<HelpTip text-key="app.password" /></label>
          <ElInput id="password" v-model="password" required type="password" show-password autocomplete="current-password" />
          <p v-if="error" role="alert" class="error">{{ error }}</p>
          <ElButton native-type="submit" type="primary" :loading="busy">登录</ElButton>
        </form>
      </template>
    </section>
  </main>
</template>
