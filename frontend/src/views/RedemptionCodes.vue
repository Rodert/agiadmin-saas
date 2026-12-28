<script setup>
import HelpTip from '../components/HelpTip.vue'
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElInput } from 'element-plus'
import { asList, management } from '../admin'
import TenantSelect from '../components/TenantSelect.vue'
import PageSizeSelect from '../components/PageSizeSelect.vue'

// 兑换码单独管理: platform console sees every tenant's codes and who
// redeemed them; tenant scope sees only its own. Unused codes show the
// full code for copying; redeemed/void codes show only the masked hint.
const props = defineProps({ scope: String })
const platform = computed(() => props.scope === 'platform')
const rows = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const loading = ref(true)
const error = ref('')
const message = ref('')
const busy = ref(false)
const filters = ref({ tenantId: '', status: '', issuerType: '', code: '', from: '', to: '' })
const codePoints = ref('100')
const codeCount = ref('10')
const codes = ref([])

const statuses = [
  { value: '', label: '全部状态' },
  { value: 'unused', label: '未用' },
  { value: 'redeemed', label: '已用' },
  { value: 'void', label: '作废' },
]
const statusLabel = (s) => statuses.find(x => x.value === s)?.label || s || '—'
const tenantLabel = (row) => row.tenant_name ? `${row.tenant_name}（${row.tenant_sn}）` : (row.tenant_sn || row.tenant_id || '—')
const issuerLabel = (row) => (row.issuer_type === 'platform' ? '平台' : '租户') + (row.issuer_account ? ' · ' + row.issuer_account : '')
const timeLabel = (raw) => raw ? new Date(raw).toLocaleString() : '—'

async function load() {
  loading.value = true
  error.value = ''
  const params = new URLSearchParams({ page: String(page.value), page_size: String(pageSize.value) })
  if (platform.value && filters.value.tenantId) params.set('tenant_id', filters.value.tenantId)
  if (filters.value.status) params.set('status', filters.value.status)
  if (filters.value.issuerType) params.set('issuer_type', filters.value.issuerType)
  if (filters.value.code.trim()) params.set('code', filters.value.code.trim())
  if (filters.value.from) params.set('from', new Date(filters.value.from).toISOString())
  if (filters.value.to) params.set('to', new Date(filters.value.to).toISOString())
  try {
    const data = await management('redemption-codes?' + params)
    rows.value = asList(data)
    total.value = data?.total ?? rows.value.length
  } catch (e) { error.value = e.message }
  finally { loading.value = false }
}
function search() { page.value = 1; load() }
function reset() {
  filters.value = { tenantId: '', status: '', issuerType: '', code: '', from: '', to: '' }
  search()
}

// 兑换码只由租户自己生成管理；平台后台只查询/作废总控。
async function makeCodes() {
  busy.value = true
  message.value = ''
  try {
    const result = await management('redemption-batches', 'POST',
      { points: codePoints.value, count: Number(codeCount.value), name: 'batch' })
    codes.value = result.codes || []
    message.value = '兑换码已生成，可在下方列表点击复制未用码。'
    search()
  } catch (e) { message.value = e.message }
  finally { busy.value = false }
}
async function copyCode(row) {
  if (row.status !== 'unused' || !row.code || row.code === row.code_hint) {
    message.value = '已用或作废的兑换码只显示掩码，不能复制完整码。'
    return
  }
  try { await navigator.clipboard.writeText(row.code); message.value = '兑换码已复制。' }
  catch { message.value = '复制失败，请手动选中兑换码复制。' }
}
async function copyCodes() {
  try { await navigator.clipboard.writeText(codes.value.join('\n')); message.value = '兑换码已复制。' }
  catch { message.value = '复制失败，请手动选中兑换码复制。' }
}
async function voidCode(row) {
  busy.value = true
  message.value = ''
  try {
    await management(`redemption-codes/${row.id}/void`, 'POST')
    message.value = '兑换码已作废。'
    await load()
  } catch (e) { message.value = e.message }
  finally { busy.value = false }
}
onMounted(load)
</script>
<template>
  <section class="panel">
    <h2>兑换码管理</h2>
    <p v-if="platform">兑换码由各租户自己生成管理，平台后台只做查询与作废总控。</p>
    <template v-else>
    <div class="form-grid">
      <label>面额积分<HelpTip text-key="redemption.points" /><ElInput v-model="codePoints" inputmode="decimal" /></label>
      <label>数量<HelpTip text-key="redemption.count" /><ElInput v-model="codeCount" inputmode="numeric" /></label>
    </div>
    <div class="actions">
      <ElButton type="primary" :loading="busy" @click="makeCodes">生成兑换码</ElButton>
      <ElButton v-if="codes.length" @click="copyCodes">复制兑换码</ElButton>
    </div>
    <pre v-if="codes.length">{{ codes.join('\n') }}</pre>
    </template>

    <form class="filters" @submit.prevent="search">
      <label v-if="platform">租户<HelpTip text-key="redemption.tenant" />
        <TenantSelect v-model="filters.tenantId" placeholder="全部租户" /></label>
      <label>状态<HelpTip text-key="redemption.status" />
        <select v-model="filters.status" class="field-select">
          <option v-for="s in statuses" :key="s.value" :value="s.value">{{ s.label }}</option>
        </select></label>
      <label>发放方<HelpTip text-key="redemption.issuer" />
        <select v-model="filters.issuerType" class="field-select">
          <option value="">全部</option><option value="platform">平台</option><option value="tenant">租户<HelpTip text-key="redemption.tenant" /></option>
        </select></label>
      <label>兑换码<HelpTip text-key="redemption.code" /><ElInput v-model="filters.code" placeholder="掩码前缀或完整兑换码" /></label>
      <label>开始时间<HelpTip text-key="redemption.start" /><input v-model="filters.from" type="datetime-local" class="field-select" /></label>
      <label>结束时间<HelpTip text-key="redemption.end" /><input v-model="filters.to" type="datetime-local" class="field-select" /></label>
      <span class="filter-actions">
        <ElButton type="primary" native-type="submit" :loading="loading">查询</ElButton>
        <ElButton @click="reset">重置</ElButton>
      </span>
    </form>
    <p v-if="message" role="status">{{ message }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-else-if="loading" role="status">正在加载兑换码…</p>
    <div v-else class="table-wrap">
      <table class="simple-table">
        <thead><tr>
          <th>兑换码</th><th>面额积分</th><th v-if="platform">所属租户</th><th>发放方</th><th>批次</th>
          <th>状态</th><th>使用用户</th><th>使用时间</th><th>创建时间</th><th>操作</th>
        </tr></thead>
        <tbody>
          <tr v-for="row in rows" :key="row.id">
            <td class="key"><button type="button" class="code-copy" :title="row.status === 'unused' ? '点击复制完整兑换码' : '已用/作废只显示掩码，不能复制完整码'" @click="copyCode(row)">{{ row.code || row.code_hint }}</button></td>
            <td>{{ row.points }}</td>
            <td v-if="platform">{{ tenantLabel(row) }}</td>
            <td>{{ issuerLabel(row) }}</td>
            <td>{{ row.batch_name || row.batch_id }}</td>
            <td><span class="tag" :class="{ 'tag-danger': row.status === 'void' }">{{ statusLabel(row.status) }}</span></td>
            <td>{{ row.redeemed_user_account || '—' }}</td>
            <td class="nowrap">{{ timeLabel(row.redeemed_at) }}</td>
            <td class="nowrap">{{ timeLabel(row.created_at) }}</td>
            <td class="nowrap"><ElButton link :disabled="row.status !== 'unused'" :title="row.status === 'unused' ? '复制完整兑换码' : '已用/作废只显示掩码，不能复制完整码'" @click="copyCode(row)">复制</ElButton><ElButton v-if="row.status === 'unused'" link :loading="busy" @click="voidCode(row)">作废</ElButton></td>
          </tr>
          <tr v-if="!rows.length"><td :colspan="platform ? 10 : 9" class="muted">暂无兑换码。</td></tr>
        </tbody>
      </table>
    </div>
    <p class="muted">未用兑换码可点击或用「复制」按钮复制完整码；已用/作废只显示掩码，不能复制完整码。</p>
    <div class="pagination">
      <span>共 {{ total }} 条 · 第 {{ page }} 页</span>
      <PageSizeSelect v-model="pageSize" :disabled="loading" @change="page = 1; load()" />
      <ElButton :disabled="loading || page <= 1" @click="page--; load()">上一页</ElButton>
      <ElButton :disabled="loading || page * pageSize >= total" @click="page++; load()">下一页</ElButton>
    </div>
  </section>
</template>
<style scoped>
.form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; margin: 16px 0; }
.form-grid label, .filters label { display: grid; gap: 6px; font-size: 14px; font-weight: 600; }
.filters { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; align-items: end; margin: 20px 0 16px; }
.filter-actions, .actions { display: flex; gap: 10px; flex-wrap: wrap; margin: 12px 0; }
.table-wrap { overflow-x: auto; }
.simple-table { width: 100%; border-collapse: collapse; font-size: 14px; }
.simple-table th, .simple-table td { text-align: left; padding: 10px 8px; border-bottom: 1px solid #e3eae6; vertical-align: top; }
.nowrap { white-space: nowrap; }
.key { overflow-wrap: anywhere; }
.muted { color: #586b65; }
pre { white-space: pre-wrap; }
.code-copy { background: none; border: 0; padding: 0; font: inherit; color: inherit; cursor: pointer; }
.code-copy:hover { text-decoration: underline; }
</style>
