<script setup>
import HelpTip from '../components/HelpTip.vue'
import { onMounted, ref } from 'vue'
import { ElAlert, ElButton, ElInput } from 'element-plus'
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
    <p v-if="scope === 'platform'">这是平台缺省退款联系方式：租户未设置自己的联系方式时，其用户端显示这份，请联系对应平台管理处理退款。留空的项目将隐藏。</p>
    <p v-else>本站用户联系人工退款时展示以下资料。未设置时用户端显示平台缺省联系方式；设置后显示本站自己的。留空的项目将隐藏。</p>
    <ElAlert v-if="scope !== 'platform' && card && !card.wechat && !card.qr_image" type="warning" show-icon :closable="false"
      title="尚未填写退款联系方式，请一定要填！"
      description="不填的话，用户端将默认显示平台缺省说明和联系方式，用户退款时会联系到平台而不是本站。请填写本站自己的微信号或二维码。" />
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <form v-if="card" @submit.prevent="save" @input="notice = ''">
      <label for="wechat">微信号<HelpTip text-key="refund.wechat" /></label>
      <ElInput :readonly="!can('refund-contact-write')" id="wechat" v-model="card.wechat" maxlength="128" />
      <label for="qr-image">二维码图片地址<HelpTip text-key="refund.qr" /></label>
      <ElInput :readonly="!can('refund-contact-write')" id="qr-image" v-model="card.qr_image" maxlength="512" placeholder="HTTPS 地址或本站绝对路径" />
      <p v-if="notice" role="status" class="success">{{ notice }}</p>
      <div v-if="can('refund-contact-write')" class="actions"><ElButton type="primary" native-type="submit" :loading="busy">保存联系方式</ElButton></div>
    </form>
    <ElButton v-else-if="error" @click="load">重试</ElButton>
    <p v-else role="status">正在加载联系方式…</p>
  </section>
</template>
