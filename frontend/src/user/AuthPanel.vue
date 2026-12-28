<script setup>
import { ref } from 'vue'
import { request, setToken } from './api'
import PasswordInput from './PasswordInput.vue'

const props = defineProps({ siteName: { type: String, default: '' } })
const emit = defineEmits(['logged-in'])

const mode = ref('login')
const account = ref('')
const password = ref('')
const confirm = ref('')
const inviteCode = ref(new URLSearchParams(location.search).get('invite') || new URLSearchParams(location.search).get('invite_code') || '')
const busy = ref(false)
const error = ref('')
const notice = ref('')

function switchMode(next) {
  mode.value = next
  error.value = ''
  notice.value = ''
}

async function login() {
  const data = await request('/v1/login', {
    method: 'POST', auth: false,
    body: { account: account.value.trim(), password: password.value },
  })
  if (!data?.token) throw new Error('登录接口未返回令牌，请联系站点客服。')
  setToken(data.token)
  password.value = ''
  confirm.value = ''
  emit('logged-in')
}

async function submit() {
  error.value = ''
  notice.value = ''
  const acct = account.value.trim()
  if (!(/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(acct) || /^\+?[0-9]{7,15}$/.test(acct))) {
    error.value = '账号需为邮箱或手机号，如 name@example.com 或 13800138000，不能用纯字母账号。'
    return
  }
  if (password.value.length < 8 || password.value.length > 72) {
    error.value = '密码长度需为 8–72 位。'
    return
  }
  if (mode.value === 'register' && password.value !== confirm.value) {
    error.value = '两次输入的密码不一致。'
    return
  }
  busy.value = true
  try {
    if (mode.value === 'register') {
      const body = { account: account.value.trim(), password: password.value }
      if (inviteCode.value.trim()) body.invite_code = inviteCode.value.trim()
      await request('/v1/register', { method: 'POST', auth: false, body })
      try {
        await login()
      } catch (e) {
        notice.value = '注册成功，但自动登录失败，请切换到登录重试。'
        error.value = e.message
        mode.value = 'login'
      }
    } else {
      await login()
    }
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="u-card" aria-label="登录注册">
    <div class="u-tabs" role="tablist">
      <button type="button" :class="{ active: mode === 'login' }" @click="switchMode('login')">登录</button>
      <button type="button" :class="{ active: mode === 'register' }" @click="switchMode('register')">注册</button>
    </div>
    <form class="u-form" @submit.prevent="submit">
      <label for="u-account">邮箱 / 手机号</label>
      <input id="u-account" v-model="account" class="u-input" required maxlength="100"
        autocomplete="username" placeholder="如 name@example.com 或 13800138000" />
      <label for="u-password">密码</label>
      <PasswordInput id="u-password" v-model="password" required minlength="8" maxlength="72"
        :autocomplete="mode === 'register' ? 'new-password' : 'current-password'" placeholder="8–72 位" />
      <template v-if="mode === 'register'">
        <label for="u-confirm">确认密码</label>
        <PasswordInput id="u-confirm" v-model="confirm" required minlength="8" maxlength="72" autocomplete="new-password" placeholder="再次输入密码" />
        <label for="u-invite">邀请码（选填）</label>
        <input id="u-invite" v-model="inviteCode" class="u-input" maxlength="64" placeholder="没有可留空" />
      </template>
      <p v-if="notice" class="u-notice" role="status">{{ notice }}</p>
      <p v-if="error" class="u-error" role="alert">{{ error }}</p>
      <button class="u-btn primary" type="submit" :disabled="busy">
        {{ busy ? '处理中…' : mode === 'register' ? `注册${props.siteName ? ' ' + props.siteName : ''}` : '登录' }}
      </button>
    </form>
  </section>
</template>
