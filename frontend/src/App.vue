<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElButton, ElInput } from 'element-plus'
import { base, changeInitialPassword, entry, loadEntry, pendingChange, session, signIn, signOut } from './admin'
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
const supported = ['platform', 'tenant'].includes(entry)
const areaName = entry === 'platform' ? '平台后台' : '租户后台'
// Pages owned by the frontend navigation until the backend menu seed
// carries them: 域名管理 in the platform business group, 调用明细 in the
// log group of both scopes. Deduped once the seed includes them.
function withSynthetic(items, { key, label, anchors, permissions }) {
  const flat = items.flatMap(item => item.children?.length ? item.children : [item])
  if (flat.some(item => item.key === key)) return items
  if (!session.value.permissions?.some(p => permissions.includes(p))) return items
  const entryItem = { key, label }
  const group = items.find(item => item.children?.some(child => anchors.includes(child.key)))
  if (group) return items.map(item => item === group ? { ...item, children: [...item.children, entryItem] } : item)
  return [...items, entryItem]
}
const menuItems = computed(() => {
  let items = session.value?.items || []
  if (!session.value) return items
  if (entry === 'platform') {
    items = withSynthetic(items, { key: 'domains', label: '域名管理', anchors: ['tenants', 'commerce'], permissions: ['domains', 'tenants'] })
  }
  items = withSynthetic(items, {
    key: 'call-logs', label: '调用明细',
    anchors: ['operation-logs', 'login-logs', 'online-users', 'monitor'],
    permissions: ['call-logs', 'operation-logs', 'commerce', 'tenants', 'users'],
  })
  return items
})
const flatItems = computed(() => menuItems.value.flatMap(item => item.children?.length ? item.children : [item]))
const selected = computed(() => flatItems.value.find(item => route.path === base + '/' + item.key)
  || (entry === 'platform' && route.path === base + '/domains' ? { key: 'domains', label: '域名管理' } : undefined)
  || (route.path === base + '/call-logs' ? { key: 'call-logs', label: '调用明细' } : undefined))

watch([session, () => route.path], () => {
  if (session.value && [base, base + '/'].includes(route.path)) {
    const first = flatItems.value[0]
    if (first) router.replace(base + '/' + first.key)
  }
})
watch([site, selected], () => {
  document.title = [selected.value?.label, site.value?.name || areaName, 'AGI Admin'].filter(Boolean).join(' · ')
})

async function identify() {
  error.value = ''
  try {
    site.value = await loadEntry()
  } catch (e) { error.value = e.message }
}
onMounted(() => { if (supported) identify() })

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
  <AdminLayout v-else-if="session" :name="site.name" :area="areaName" :account="session.account"
    :items="menuItems" :base="base" :title="selected?.label || '页面不可用'" @logout="signOut">
    <RouterView v-if="selected" :key="selected.key" :scope="entry" @brand-updated="name => site.name = name" />
    <div v-else class="panel">请从菜单选择当前账号可访问的页面。</div>
  </AdminLayout>

  <main v-else class="entry-page">
    <section class="entry-card">
      <div class="brand"><span class="mark" aria-hidden="true"></span> AGI Admin</div>
      <template v-if="!supported">
        <h1>管理后台</h1>
        <div class="choices"><a href="/platform">平台入口</a><a href="/tenant">租户入口</a></div>
      </template>
      <template v-else-if="!site">
        <h1>{{ areaName }}</h1>
        <p role="status">{{ error || '正在读取站点…' }}</p>
        <ElButton v-if="error" @click="identify">重试</ElButton>
      </template>
      <template v-else-if="site.scope !== entry">
        <h1>{{ areaName }}</h1>
        <form v-if="entry === 'tenant'" @submit.prevent="enterTenant">
          <label for="tenant-id">租户 ID</label>
          <ElInput id="tenant-id" v-model="tenantId" required pattern="[1-9][0-9]*" inputmode="numeric" />
          <ElButton native-type="submit" type="primary">进入租户后台</ElButton>
        </form>
        <p v-else>当前站点为 {{ site.name }}。<a :href="base.replace(/platform$/, 'tenant')">进入租户后台</a></p>
      </template>
      <template v-else-if="pendingChange">
        <h1>首次登录，请修改初始密码</h1>
        <p class="muted">账号 {{ pendingChange.account }} 使用的是初始化密码，修改后才能进入后台。新密码不能与初始密码相同。</p>
        <form @submit.prevent="changePassword">
          <label for="next-password">新密码</label>
          <ElInput id="next-password" v-model="nextPassword" required type="password" minlength="8" maxlength="72" autocomplete="new-password" />
          <label for="confirm-password">确认新密码</label>
          <ElInput id="confirm-password" v-model="confirmPassword" required type="password" autocomplete="new-password" />
          <p v-if="error" role="alert" class="error">{{ error }}</p>
          <ElButton native-type="submit" type="primary" :loading="busy">修改密码并进入后台</ElButton>
          <ElButton @click="signOut">退出登录</ElButton>
        </form>
      </template>
      <template v-else>
        <h1>{{ entry === 'tenant' ? site.name : '平台后台' }}</h1>
        <p class="muted">{{ entry === 'tenant' ? '租户管理员登录' : '平台管理员登录' }}</p>
        <form @submit.prevent="login">
          <label for="account">管理员账号</label>
          <ElInput id="account" v-model="account" required maxlength="100" autocomplete="username" />
          <label for="password">密码</label>
          <ElInput id="password" v-model="password" required type="password" autocomplete="current-password" />
          <p v-if="error" role="alert" class="error">{{ error }}</p>
          <ElButton native-type="submit" type="primary" :loading="busy">登录</ElButton>
        </form>
      </template>
    </section>
  </main>
</template>
