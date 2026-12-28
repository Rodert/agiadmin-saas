<script setup>
import { onMounted, ref } from 'vue'
import { ElButton, ElSwitch } from 'element-plus'
import { can, management } from '../admin'
import HelpTip from '../components/HelpTip.vue'

const settings = ref(null)
const busy = ref(false)
const saving = ref('')
const error = ref('')
const notice = ref('')

async function load() {
  busy.value = true
  error.value = ''
  try { settings.value = await management('image-settings') }
  catch (e) { error.value = e.message }
  finally { busy.value = false }
}

async function save(key, value) {
  const previous = settings.value[key]
  settings.value[key] = value
  saving.value = key
  error.value = notice.value = ''
  const path = key === 'enabled' ? 'application' : 'default-membership'
  try {
    await management('image-settings/' + path, 'PUT', { enabled: value })
    notice.value = '设置已保存。'
  } catch (e) {
    settings.value[key] = previous
    error.value = e.message
  } finally { saving.value = '' }
}

onMounted(load)
</script>

<template>
  <section class="panel settings-panel">
    <p v-if="error" role="alert" class="error">{{ error }} <ElButton link @click="load">重试</ElButton></p>
    <p v-else-if="busy" role="status">正在读取设置…</p>
    <template v-else-if="settings">
      <div class="setting-row">
        <div><strong>本站生图营业<HelpTip text-key="image.enabled" /></strong><p>关闭后本站用户无法提交新的生图任务。</p></div>
        <ElSwitch :model-value="settings.enabled" :disabled="!can('image-settings-write') || !!saving" aria-label="本站生图营业" @change="value => save('enabled', value)" />
      </div>
      <div class="setting-row">
        <div><strong>默认免费会员使用生图<HelpTip text-key="image.defaultMember" /></strong><p>关闭后默认免费会员不可使用生图，可在其他会员方案中单独分配。</p></div>
        <ElSwitch :model-value="settings.default_member_enabled" :disabled="!can('image-settings-write') || !!saving || !settings.granted" aria-label="默认免费会员使用生图" @change="value => save('default_member_enabled', value)" />
      </div>
      <p v-if="notice" role="status" class="success">{{ notice }}</p>
    </template>
  </section>
</template>

<style scoped>
.setting-row { display: flex; align-items: center; justify-content: space-between; gap: 24px; padding: 18px 0; border-bottom: 1px solid #dce4df; }
.setting-row strong { font-weight: 600; }
.setting-row p { margin: 6px 0 0; color: #60736a; font-size: 14px; }
</style>
