<script setup>
import HelpTip from '../components/HelpTip.vue'
import { onMounted, ref } from 'vue'
import { ElButton, ElInput } from 'element-plus'
import { can, management } from '../admin'
defineProps({scope: String})
const emit = defineEmits(['brand-updated'])
const form = ref(null)
const busy = ref(false)
const error = ref('')
const notice = ref('')
async function load() {
  error.value = ''
  try { form.value = await management('site-settings') } catch (e) { error.value = e.message }
}
async function save() {
  error.value = notice.value = ''
  busy.value = true
  try {
    await management('site-settings', 'PUT', form.value)
    form.value.name = form.value.name.trim()
    emit('brand-updated', form.value.name)
    notice.value = '站点资料已保存。'
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}
onMounted(load)
</script>
<template><section class="panel form-panel">
  <p v-if="error" role="alert" class="error">{{ error }}</p>
  <form v-if="form" @submit.prevent="save" @input="notice = ''">
    <label for="brand-name">站点名称<HelpTip text-key="site.name" /></label><ElInput :readonly="!can('site-settings-write')" id="brand-name" v-model="form.name" maxlength="120" required />
    <label for="brand-contact">站点联系方式<HelpTip text-key="site.contact" /></label><ElInput :readonly="!can('site-settings-write')" id="brand-contact" v-model="form.contact" maxlength="160" />
    <p v-if="notice" role="status" class="success">{{ notice }}</p>
    <div v-if="can('site-settings-write')" class="actions"><ElButton type="primary" native-type="submit" :loading="busy">保存站点资料</ElButton></div>
  </form>
  <ElButton v-else-if="error" @click="load">重试</ElButton><p v-else>正在加载…</p>
</section></template>
