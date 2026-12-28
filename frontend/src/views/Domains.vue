<script setup>
import HelpTip from '../components/HelpTip.vue'
import { computed, ref } from 'vue'
import { useRoute } from 'vue-router'
import { ElButton, ElDialog, ElInput } from 'element-plus'
import { asList, can, domainStatusLabel, management } from '../admin'
import TenantSelect from '../components/TenantSelect.vue'

// Platform domain management. Every tenant must bind a domain
// (platform subdomain or verified custom domain); localhost is exempt.
const route = useRoute()
const tenantId = ref(route.query.tenant ? String(route.query.tenant) : '')
const tenant = ref(null)
const tenantSelect = ref(null)
const domains = ref([])
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const customHost = ref('')
const txtInfo = ref(null) // { host, txt_record, txt_value, status } after adding a custom domain
const removing = ref(null)

const canWrite = computed(() => can('domains'))
const tenantDomainStatus = computed(() => tenant.value?.domain_status || (domains.value.some(d => d.status === 'active') ? 'active' : domains.value.length ? 'pending' : 'unbound'))

const kindLabel = (domain) => domain.kind === 'custom' ? '自有域名' : domain.kind === 'platform_subdomain' ? '平台二级域名' : (domain.kind || '域名')
const hostOf = (domain) => domain.host || domain.domain || domain.hostname || ''
const statusOf = (domain) => domain.status || 'pending'
const statusLabel = (domain) => ({ active: '已绑定', verified: '已绑定', pending: '待绑定', unverified: '待绑定', disabled: '已停用' })[statusOf(domain)] || statusOf(domain)
const isPending = (domain) => !['active', 'verified'].includes(statusOf(domain))

async function loadDomains() {
  if (!tenantId.value) { domains.value = []; return }
  loading.value = true
  error.value = ''
  try { domains.value = asList(await management(`tenants/${tenantId.value}/domains`)) }
  catch (e) { error.value = e.message }
  finally { loading.value = false }
}

function onTenantChange(selected) {
  tenant.value = selected
  txtInfo.value = null
  notice.value = ''
  loadDomains()
}

async function refresh() {
  await loadDomains()
  await tenantSelect.value?.reload() // refresh domain_status / primary_host in the picker
}

async function run(action, success) {
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    const result = await action()
    notice.value = success
    await refresh()
    return result
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

function requireTenant() {
  if (tenantId.value) return true
  error.value = '请先选择租户。'
  return false
}

const addPlatformSubdomain = () => requireTenant() && run(
  () => management(`tenants/${tenantId.value}/domains`, 'POST', { kind: 'platform_subdomain' }),
  '平台二级域名已开通。')

async function addCustom() {
  if (!requireTenant()) return
  const host = customHost.value.trim().toLowerCase().replace(/^https?:\/\//, '').replace(/\/.*$/, '')
  if (!host) { error.value = '请填写自有域名，例如 shop.example.com。'; return }
  const result = await run(
    () => management(`tenants/${tenantId.value}/domains`, 'POST', { kind: 'custom', host }),
    '自有域名已添加，请按下方 TXT 记录完成验证。')
  if (result) {
    txtInfo.value = {
      host: hostOf(result) || host,
      txt_record: result.txt_record || '',
      txt_value: result.txt_value || '',
      status: result.status || 'pending',
    }
    customHost.value = ''
  }
}

const verify = (domain) => run(
  () => management(`domains/${domain.id}/verify`, 'POST', {}),
  `域名 ${hostOf(domain)} 验证完成。`)

async function remove() {
  const domain = removing.value
  removing.value = null
  await run(() => management(`domains/${domain.id}`, 'DELETE'), `域名 ${hostOf(domain)} 已删除。`)
  if (txtInfo.value?.host === hostOf(domain)) txtInfo.value = null
}

function showTxt(domain) {
  txtInfo.value = { host: hostOf(domain), txt_record: domain.txt_record || '', txt_value: domain.txt_value || '', status: statusOf(domain) }
}

async function copy(text) {
  try { await navigator.clipboard.writeText(text); notice.value = '已复制。' }
  catch { error.value = '复制失败，请手动选中复制。' }
}
</script>
<template>
  <section class="panel">
    <div class="panel-head">
      <p>每个租户必须绑定域名后才能对外提供服务（本地 localhost 调试豁免）。可开通平台二级域名，或添加自有域名并完成 TXT 验证。</p>
      <ElButton :loading="loading" @click="refresh">刷新</ElButton>
    </div>
    <label class="picker">租户<HelpTip text-key="domains.tenant" />
      <TenantSelect ref="tenantSelect" v-model="tenantId" @change="onTenantChange" />
    </label>
    <p v-if="tenant" class="summary">
      {{ tenant.name }}（{{ tenant.sn }}）
      <span class="tag" :class="'tag-' + tenantDomainStatus">{{ domainStatusLabel(tenantDomainStatus) || tenantDomainStatus }}</span>
      <span v-if="tenant.primary_host">主域名：{{ tenant.primary_host }}</span>
      <span v-if="tenantDomainStatus === 'pending'" class="warn">有域名待绑定，请完成验证。</span>
      <span v-else-if="tenantDomainStatus === 'unbound'" class="warn">尚未绑定域名，请在下方开通或添加。</span>
    </p>
    <p v-if="notice" role="status" class="success">{{ notice }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>

    <template v-if="tenantId">
      <p v-if="loading" role="status">正在加载域名…</p>
      <table v-else class="simple-table">
        <thead><tr><th>域名</th><th>类型</th><th>状态</th><th>主域名</th><th class="right">操作</th></tr></thead>
        <tbody>
          <tr v-for="domain in domains" :key="domain.id">
            <td>{{ hostOf(domain) }}</td>
            <td>{{ kindLabel(domain) }}</td>
            <td><span class="tag" :class="{ 'tag-pending': isPending(domain) }">{{ statusLabel(domain) }}</span></td>
            <td>{{ domain.is_primary || domain.primary ? '是' : '—' }}</td>
            <td class="right">
              <ElButton v-if="domain.txt_record || domain.txt_value" link @click="showTxt(domain)">TXT 信息</ElButton>
              <ElButton v-if="canWrite && isPending(domain)" link type="primary" :loading="busy" @click="verify(domain)">验证</ElButton>
              <ElButton v-if="canWrite" link type="danger" :disabled="busy" @click="removing = domain">删除</ElButton>
            </td>
          </tr>
          <tr v-if="!domains.length"><td colspan="5" class="muted">该租户尚未绑定域名（待绑定）。</td></tr>
        </tbody>
      </table>

      <div v-if="txtInfo" class="txt-box">
        <h3>TXT 验证信息 · {{ txtInfo.host }} <span class="tag tag-pending">{{ statusLabel(txtInfo) }}</span></h3>
        <p>在域名 DNS 中添加一条 TXT 记录，生效后点击该域名的「验证」。</p>
        <label>记录名（主机记录）<HelpTip text-key="domains.txtName" />
          <span class="copy-row"><ElInput :model-value="txtInfo.txt_record" readonly /><ElButton @click="copy(txtInfo.txt_record)">复制</ElButton></span>
        </label>
        <label>记录值<HelpTip text-key="domains.txtValue" />
          <span class="copy-row"><ElInput :model-value="txtInfo.txt_value" readonly /><ElButton @click="copy(txtInfo.txt_value)">复制</ElButton></span>
        </label>
      </div>

      <template v-if="canWrite">
        <h3>新增域名</h3>
        <div class="add-row">
          <ElButton type="primary" :loading="busy" @click="addPlatformSubdomain">开通平台二级域名</ElButton>
          <span class="muted">按租户编码自动生成，无需 DNS 验证。</span>
        </div>
        <form class="add-row" @submit.prevent="addCustom">
          <label>自有域名<HelpTip text-key="domains.customHost" /></label><ElInput v-model="customHost" placeholder="自有域名，如 shop.example.com" aria-label="自有域名" />
          <ElButton native-type="submit" :loading="busy">添加自有域名</ElButton>
        </form>
      </template>
    </template>
    <p v-else class="muted">请选择租户查看其域名。</p>
  </section>

  <ElDialog :model-value="!!removing" title="删除域名" width="min(440px, 92vw)" @update:model-value="v => { if (!v) removing = null }">
    <p>确认删除域名「{{ removing && hostOf(removing) }}」？删除后该域名将无法访问此租户站点。</p>
    <div class="actions">
      <ElButton @click="removing = null">取消</ElButton>
      <ElButton type="danger" :loading="busy" @click="remove">确认删除</ElButton>
    </div>
  </ElDialog>
</template>
<style scoped>
.picker { display: grid; gap: 6px; max-width: 560px; font-size: 14px; font-weight: 600; margin-bottom: 12px; }
.summary { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.warn { color: #9a6206; }
.muted { color: #586b65; }
.simple-table { width: 100%; border-collapse: collapse; margin: 12px 0 20px; font-size: 14px; }
.simple-table th, .simple-table td { text-align: left; padding: 10px 8px; border-bottom: 1px solid #e3eae6; }
.simple-table .right { text-align: right; }
.txt-box { border: 1px solid #f0dcb2; background: #fffaf0; border-radius: 10px; padding: 16px; margin: 16px 0; display: grid; gap: 10px; }
.txt-box h3, .txt-box p { margin: 0; }
.txt-box label { display: grid; gap: 6px; font-size: 14px; font-weight: 600; }
.copy-row { display: flex; gap: 10px; }
.add-row { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; margin: 12px 0; }
.add-row .el-input { max-width: 360px; }
</style>
