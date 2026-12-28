<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElButton } from 'element-plus'
import { management } from '../admin'

// 平台后台「系统更新」：检测新版 -> 一键更新（拉取镜像）-> 立即更新并重启
// （5 秒倒计时可取消）-> 备份/迁移/重建/健康检查，失败自动回退。
// 保留最近 3 个版本可手动回退。更新期间页面短暂不可用时自动重连。
const status = ref(null)
const error = ref('')
const confirmAction = ref(null) // {kind:'apply'|'rollback', version}
let timer = null

const phaseLabel = {
  idle: '空闲', checking: '检测中', pulling: '拉取镜像中', pulled: '镜像已拉取',
  countdown: '倒计时', backing_up: '备份数据库中', migrating: '执行迁移中',
  recreating: '重建容器中', health_check: '健康检查中', rolling_back: '自动回退中',
  done: '已完成', failed: '失败',
}
const busy = computed(() => ['checking', 'pulling', 'backing_up', 'migrating', 'recreating', 'health_check', 'rolling_back'].includes(status.value?.phase))
const channelLabel = computed(() => status.value?.channel === 'test' ? '测试通道（test）' : '正式通道')

async function load() {
  try {
    status.value = await management('system-update/status')
    error.value = ''
  } catch (e) {
    // 更新重建期间接口短暂不可用：保留旧状态，继续轮询自动重连。
    error.value = '服务暂时不可用，正在自动重连…'
  }
}
async function act(path, body) {
  error.value = ''
  try { status.value = await management('system-update/' + path, 'POST', body || {}) }
  catch (e) { error.value = e.message }
  load()
}
const check = () => act('check')
const pull = () => act('pull')
const cancel = () => act('cancel')
function confirmApply() { confirmAction.value = { kind: 'apply', version: status.value.target_version } }
function confirmRollback(entry) { confirmAction.value = { kind: 'rollback', version: entry.version } }
function doConfirm() {
  const action = confirmAction.value
  confirmAction.value = null
  if (action.kind === 'apply') act('apply')
  else act('rollback', { version: action.version })
}

onMounted(() => { load(); timer = setInterval(load, 1500) })
onBeforeUnmount(() => clearInterval(timer))
</script>
<template>
  <section class="panel">
    <div class="panel-head">
      <h2>系统更新</h2>
      <span class="muted">{{ channelLabel }}</span>
    </div>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <template v-if="status">
      <p>当前版本：<strong>{{ status.current_version }}</strong>
        <span v-if="status.latest_version">　最新版本：<strong>{{ status.latest_version }}</strong></span>
      </p>
      <p>状态：{{ phaseLabel[status.phase] || status.phase }}
        <span v-if="status.phase === 'countdown'">（{{ status.countdown }} 秒后开始）</span>
      </p>
      <p v-if="status.message" class="muted">{{ status.message }}</p>
      <p v-if="status.last_backup" class="muted">最近数据库备份：{{ status.last_backup }}（保存在备份数据卷）</p>

      <div class="actions">
        <ElButton :loading="status.phase === 'checking'" :disabled="busy" @click="check">检测更新</ElButton>
        <ElButton v-if="status.update_available" type="primary" :loading="status.phase === 'pulling'" :disabled="busy" @click="pull">一键更新（拉取镜像）</ElButton>
        <ElButton v-if="status.phase === 'pulled'" type="primary" @click="confirmApply">立即更新并重启</ElButton>
        <ElButton v-if="status.phase === 'countdown'" type="danger" @click="cancel">取消更新</ElButton>
      </div>

      <div v-if="confirmAction" class="confirm-box" role="alertdialog">
        <p v-if="confirmAction.kind === 'apply'">
          确认更新到 {{ confirmAction.version }}？点击确认后 5 秒倒计时开始，期间可取消。
          更新前会自动备份数据库；健康检查失败会自动回退到当前版本。
          回退只回退程序镜像，不自动回滚数据库（备份文件保留，可人工恢复）。
        </p>
        <p v-else>
          确认回退到 {{ confirmAction.version }}？点击确认后 5 秒倒计时开始，期间可取消。
          回退只回退程序镜像，不自动回滚数据库（备份文件保留，可人工恢复）。
        </p>
        <div class="actions">
          <ElButton type="primary" @click="doConfirm">确认</ElButton>
          <ElButton @click="confirmAction = null">取消</ElButton>
        </div>
      </div>

      <h3>可回退版本（保留最近 3 个）</h3>
      <p v-if="!status.history?.length" class="muted">暂无保留版本，首次更新后会自动保留更新前的版本。</p>
      <ul v-else class="history">
        <li v-for="entry in status.history" :key="entry.version">
          <span>{{ entry.version }}</span>
          <span class="muted">{{ new Date(entry.recorded_at).toLocaleString() }}</span>
          <ElButton size="small" :disabled="busy || status.phase === 'countdown'" @click="confirmRollback(entry)">回退到此版本</ElButton>
        </li>
      </ul>
    </template>
    <p v-else role="status">正在读取更新状态…</p>
  </section>
</template>
<style scoped>
.confirm-box { border: 1px solid #e6c87a; background: #fff8e6; border-radius: 8px; padding: 16px; margin: 16px 0; }
.history { list-style: none; padding: 0; display: grid; gap: 10px; }
.history li { display: flex; align-items: center; gap: 14px; }
</style>
