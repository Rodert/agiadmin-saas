<script setup>
// PC/H5 user app for a tenant-branded site. Self-contained: it is not wired
// into main.js yet (routing is registered separately); mount it on the
// tenant entry route. All data comes from relative /v1/* endpoints.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import '../user/user.css'
import { clearToken, fmtPoints, getToken, isHttpUrl, pick, request } from '../user/api'
import AuthPanel from '../user/AuthPanel.vue'
import ChatPanel from '../user/ChatPanel.vue'
import ImagePanel from '../user/ImagePanel.vue'
import WalletPanel from '../user/WalletPanel.vue'
import RecordsPanel from '../user/RecordsPanel.vue'
import ApiKeysPanel from '../user/ApiKeysPanel.vue'
import InvitePanel from '../user/InvitePanel.vue'
import MembershipPanel from '../user/MembershipPanel.vue'

const tabs = [
  { key: 'chat', label: 'AI 对话' },
  { key: 'image', label: 'AI 生图' },
  { key: 'wallet', label: '充值兑换' },
  { key: 'records', label: '积分记录' },
  { key: 'keys', label: 'API Key' },
  { key: 'invite', label: '邀请佣金' },
  { key: 'membership', label: '会员' },
]

const site = ref(null)
const siteError = ref('')
const me = ref(null)
const points = ref(null)
const booting = ref(true)
const banner = ref('')
const showPassword = ref(false)
const currentPassword = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const passwordBusy = ref(false)
const active = ref(tabs.some(t => t.key === location.hash.slice(1)) ? location.hash.slice(1) : 'chat')

const siteName = computed(() => site.value?.name || 'AI 助手')
const logoUrl = computed(() => {
  const url = pick(site.value, ['logo_url', 'logo'])
  return isHttpUrl(url) ? url : ''
})
const contact = computed(() => pick(site.value, ['contact']))
const account = computed(() => me.value?.user?.account || '')
const brandStyle = computed(() => {
  const color = pick(site.value, ['theme_color', 'brand_color'])
  return /^#[0-9a-fA-F]{6}$/.test(color) ? { '--u-brand': color } : {}
})

watch(active, (key) => { history.replaceState(null, '', `#${key}`) })
watch(siteName, (name) => { document.title = name }, { immediate: true })

async function loadSite() {
  siteError.value = ''
  try {
    site.value = await request('/v1/site', { auth: false })
  } catch (e) {
    siteError.value = `站点信息加载失败：${e.message}`
  }
}

async function loadMe() {
  me.value = await request('/v1/me')
}

async function refreshPoints() {
  if (!me.value) return
  try {
    points.value = await request('/v1/points')
  } catch (e) {
    banner.value = `积分余额刷新失败：${e.message}`
  }
}

async function afterLogin() {
  banner.value = ''
  try {
    await loadMe()
    await refreshPoints()
  } catch (e) {
    me.value = null
    banner.value = `登录状态读取失败：${e.message}`
  }
}

function onUnauthorized() {
  if (me.value) banner.value = '登录已过期，请重新登录。'
  me.value = null
  points.value = null
}

async function logout() {
  banner.value = ''
  try {
    await request('/v1/logout', { method: 'POST' })
  } catch (e) {
    banner.value = `服务端退出失败（${e.message}），已清除本机登录状态。`
  }
  clearToken()
  me.value = null
  points.value = null
}

async function changePassword() {
  if (newPassword.value !== confirmPassword.value) { banner.value = '两次输入的新密码不一致。'; return }
  passwordBusy.value = true
  try {
    await request('/v1/change-password', { method: 'POST', body: { current_password: currentPassword.value, password: newPassword.value } })
    // Server revoked every session; clear locally and ask to log in again.
    clearToken(); me.value = null; points.value = null; showPassword.value = false
    currentPassword.value = ''; newPassword.value = ''; confirmPassword.value = ''
    banner.value = '密码已修改，请用新密码重新登录。'
  } catch (e) { banner.value = e.message } finally { passwordBusy.value = false }
}
function onSessionChanged() {
  // Another tab signed out or in: mirror it here.
  if (!getToken()) { me.value = null; points.value = null; return }
  afterLogin()
}
let validateTimer = null
async function validateSession() {
  if (!me.value || document.hidden) return
  try { await loadMe() } catch { /* 401 already handled via event */ }
}
onMounted(async () => {
  window.addEventListener('agi-user-unauthorized', onUnauthorized)
  window.addEventListener('agi-user-session-changed', onSessionChanged)
  window.addEventListener('focus', validateSession)
  document.addEventListener('visibilitychange', validateSession)
  validateTimer = setInterval(validateSession, 60000)
  await loadSite()
  if (getToken()) {
    try {
      await loadMe()
      await refreshPoints()
    } catch {
      // 401 already cleared the token via the unauthorized event; other
      // failures keep the token so a retry can restore the session.
      if (getToken()) banner.value = '登录状态读取失败，请刷新页面重试。'
    }
  }
  booting.value = false
})
onBeforeUnmount(() => {
  window.removeEventListener('agi-user-unauthorized', onUnauthorized)
  window.removeEventListener('agi-user-session-changed', onSessionChanged)
  window.removeEventListener('focus', validateSession)
  document.removeEventListener('visibilitychange', validateSession)
  clearInterval(validateTimer)
})
</script>

<template>
  <div class="uapp" :style="brandStyle">
    <header class="u-topbar">
      <div class="u-brand">
        <img v-if="logoUrl" :src="logoUrl" alt="" />
        <span v-else class="u-mark" aria-hidden="true"></span>
        <span>{{ siteName }}</span>
      </div>
      <div class="u-spacer"></div>
      <template v-if="me">
        <button class="u-points-chip" type="button" title="查看积分记录" @click="active = 'records'">
          积分 <strong>{{ fmtPoints(points?.available_points) }}</strong>
        </button>
        <span class="u-account" :title="account">{{ account }}</span>
        <button class="u-btn small" type="button" @click="showPassword = !showPassword">修改密码</button>
        <button class="u-btn small" type="button" @click="logout">退出</button>
      </template>
    </header>

    <form v-if="me && showPassword" class="u-banner" style="margin: 16px clamp(16px, 4vw, 40px) 0" @submit.prevent="changePassword">
      <input v-model="currentPassword" class="u-input" type="password" required autocomplete="current-password" placeholder="当前密码" />
      <input v-model="newPassword" class="u-input" type="password" required minlength="8" maxlength="72" autocomplete="new-password" placeholder="新密码（8–72 位）" />
      <input v-model="confirmPassword" class="u-input" type="password" required autocomplete="new-password" placeholder="确认新密码" />
      <button class="u-btn small primary" type="submit" :disabled="passwordBusy">保存并重新登录</button>
    </form>
    <p v-if="siteError" class="u-banner" role="alert" style="margin: 16px clamp(16px, 4vw, 40px) 0">
      <span>{{ siteError }}</span>
      <button class="u-btn small" type="button" @click="loadSite">重试</button>
    </p>
    <p v-if="banner" class="u-banner" role="alert" style="margin: 16px clamp(16px, 4vw, 40px) 0">
      <span>{{ banner }}</span>
      <button class="u-btn small" type="button" @click="banner = ''">关闭</button>
    </p>

    <main v-if="booting" class="u-auth-wrap">
      <p class="u-muted" role="status">正在加载 {{ siteName }}…</p>
    </main>

    <main v-else-if="!me" class="u-auth-wrap">
      <section class="u-hero">
        <h1>{{ siteName }}</h1>
        <p>AI 对话与 AI 生图，一个账号通用积分；也可创建 API Key 在自己的程序里调用。</p>
        <ul>
          <li>多模型对话，流式回复</li>
          <li>AI 生图，按实际交付张数扣积分</li>
          <li>充值 / 兑换码到账，记录可查</li>
          <li>邀请好友得佣金，可申请提现</li>
        </ul>
        <p v-if="contact" class="u-muted">客服联系方式：{{ contact }}</p>
      </section>
      <AuthPanel :site-name="siteName" @logged-in="afterLogin" />
    </main>

    <div v-else class="u-shell">
      <nav class="u-nav" aria-label="用户功能">
        <button v-for="tab in tabs" :key="tab.key" type="button"
          :class="{ active: active === tab.key }" @click="active = tab.key">
          {{ tab.label }}
        </button>
      </nav>
      <main class="u-main">
        <ChatPanel v-if="active === 'chat'" @points-changed="refreshPoints" />
        <ImagePanel v-else-if="active === 'image'" @points-changed="refreshPoints" />
        <WalletPanel v-else-if="active === 'wallet'" @points-changed="refreshPoints" />
        <RecordsPanel v-else-if="active === 'records'" />
        <ApiKeysPanel v-else-if="active === 'keys'" />
        <InvitePanel v-else-if="active === 'invite'" :site-name="siteName" />
        <MembershipPanel v-else-if="active === 'membership'"
          @points-changed="refreshPoints" @membership-changed="afterLogin" />
      </main>
    </div>

    <footer class="u-footer">
      {{ siteName }}<template v-if="contact"> · 客服：{{ contact }}</template>
    </footer>
  </div>
</template>
