<script setup>
import HelpTip from '../components/HelpTip.vue'
import { ref } from 'vue'
import { ElButton, ElInput } from 'element-plus'
import { management, session, signOut } from '../admin'
defineProps({scope: String})
const current = ref('')
const password = ref('')
const confirm = ref('')
const busy = ref(false)
const error = ref('')
async function save() {
  error.value = ''
  if (password.value !== confirm.value) { error.value = '两次填写的密码不一致。'; return }
  busy.value = true
  try {
    await management('security', 'PUT', {current_password: current.value, password: password.value})
    signOut()
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}
</script>
<template><section class="panel form-panel">
  <p>当前账号 <strong>{{ session.account }}</strong> · {{ session.role === 'owner' ? '负责人' : '看板查看员' }}</p>
  <form @submit.prevent="save">
    <label for="current-pass">当前密码<HelpTip text-key="security.current" /></label><ElInput id="current-pass" v-model="current" type="password" show-password required autocomplete="current-password" />
    <label for="next-pass">新密码<HelpTip text-key="security.new" /></label><ElInput id="next-pass" v-model="password" type="password" show-password minlength="8" maxlength="72" required autocomplete="new-password" />
    <label for="confirm-pass">确认新密码<HelpTip text-key="security.confirm" /><HelpTip text-key="security.new" /></label><ElInput id="confirm-pass" v-model="confirm" type="password" show-password required autocomplete="new-password" />
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <div class="actions"><ElButton type="primary" native-type="submit" :loading="busy">保存并重新登录</ElButton></div>
  </form>
</section></template>
