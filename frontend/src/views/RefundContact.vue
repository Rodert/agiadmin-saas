<script setup>
import { onMounted, ref } from 'vue'
import { ElButton, ElInput } from 'element-plus'
import { can, loadContact, saveContact } from '../admin'
defineProps({ scope: String })
const card = ref(null)
const busy = ref(false)
const error = ref('')
const notice = ref('')

async function load() {
  error.value = ''
  try { card.value = await loadContact() }
  catch (e) { error.value = e.message }
}
onMounted(load)

async function save() {
  busy.value = true
  error.value = notice.value = ''
  try {
    await saveContact(card.value)
    notice.value = '联系方式已保存。'
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}
</script>
<template>
  <section class="panel form-panel">
    <p>{{ scope === 'platform' ? '平台' : '本站' }}用户联系人工退款时展示以下资料，留空的项目将隐藏。</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <form v-if="card" @submit.prevent="save" @input="notice = ''">
      <label for="wechat">微信号</label>
      <ElInput :readonly="!can('refund-contact-write')" id="wechat" v-model="card.wechat" maxlength="128" />
      <label for="qr-image">二维码图片地址</label>
      <ElInput :readonly="!can('refund-contact-write')" id="qr-image" v-model="card.qr_image" maxlength="512" placeholder="HTTPS 地址或本站绝对路径" />
      <p v-if="notice" role="status" class="success">{{ notice }}</p>
      <div v-if="can('refund-contact-write')" class="actions"><ElButton type="primary" native-type="submit" :loading="busy">保存联系方式</ElButton></div>
    </form>
    <ElButton v-else-if="error" @click="load">重试</ElButton>
    <p v-else role="status">正在加载联系方式…</p>
  </section>
</template>
