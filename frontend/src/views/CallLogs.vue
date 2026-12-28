<script setup>
import HelpTip from '../components/HelpTip.vue'
import { computed, onMounted, ref } from 'vue'
import { ElButton } from 'element-plus'
import { asList, loadAllTenants, management } from '../admin'
import SearchSelect from '../components/SearchSelect.vue'
import PageSizeSelect from '../components/PageSizeSelect.vue'

// 调用明细: every model call (chat/image/API) with tenant, user, key,
// model route, billing mode, usage and both point amounts.
// Filters are searchable dropdowns (name/account/key hint, never typed IDs)
// fed by GET /v1/admin/call-logs/options -> { users, tenants, api_keys, models,
// channels }; the list takes tenant_id/user_id/key_id/model/channel_id plus
// status/from/to/page. Platform sees all tenants; tenant scope is own site.
const props = defineProps({ scope: String })
const platform = computed(() => props.scope === 'platform')
const rows = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const loading = ref(true)
const error = ref('')
const filters = ref({ tenantId: '', userId: '', keyId: '', model: '', channelId: '', status: '', from: '', to: '' })
const options = ref({ users: [], tenants: [], keys: [], models: [], channels: [] })
const filtersError = ref('')

const statuses = [
  { value: '', label: '全部状态' },
  { value: 'succeeded', label: '成功' },
  { value: 'failed', label: '失败' },
  { value: 'running', label: '进行中' },
  { value: 'queued', label: '排队中' },
  { value: 'dead', label: '死信' },
  { value: 'unknown', label: '待核对' },
]
const statusLabel = (status) => statuses.find(s => s.value === status)?.label
  || ({ success: '成功', error: '失败', pending: '进行中' })[status] || status || '—'
const billingLabel = (row) => ({ usage: '按 token', per_request: '按每次', per_image: '按每张', image: '按每张' })[row.billing_mode]
  || (row.app_code === 'image' ? '按每张' : row.billing_mode || '—')
const tenantLabel = (row) => row.tenant_name ? `${row.tenant_name}${row.tenant_sn ? '（' + row.tenant_sn + '）' : ''}` : (row.tenant_sn || row.tenant_id || '—')
const userLabel = (row) => row.user_account || row.user_name || row.user || row.user_id || '—'
const keyLabel = (row) => row.api_key_name || row.key_name || row.key_hint || row.api_key_hint || '—'
const modelLabel = (row) => row.public_model || row.model || '—'
const channelLabel = (row) => row.channel_name || row.channel_code || row.channel || '—'
const timeLabel = (row) => {
  const raw = row.created_at || row.time || row.started_at
  return raw ? new Date(raw).toLocaleString() : '—'
}
function usageLabel(row) {
  let usage = row.usage
  if (typeof usage === 'string') { try { usage = JSON.parse(usage) } catch { return usage } }
  const source = usage && typeof usage === 'object' ? usage : row
  const parts = [
    ['输入', source.input_tokens ?? source.input], ['输出', source.output_tokens ?? source.output],
    ['缓存', source.cache_tokens ?? source.cached_tokens ?? source.cache],
    ['思考', source.thinking_tokens ?? source.reasoning_tokens ?? source.thinking],
    ['工具', source.tool_tokens ?? source.tool],
  ].filter(([, value]) => value != null && value !== '')
  if (parts.length) return parts.map(([label, value]) => `${label} ${value}`).join(' · ')
  if (row.quantity != null) return row.quantity + ' 张'
  if (row.total_tokens != null) return '共 ' + row.total_tokens + ' Token'
  return '—'
}
const durationLabel = (row) => {
  const ms = row.duration_ms ?? row.latency_ms
  return ms == null ? '—' : ms >= 1000 ? (ms / 1000).toFixed(2) + 's' : ms + 'ms'
}

// Contract options are { id, label } (label = name/account/key hint);
// richer fields, when present (fallback list endpoints), fill sublabel.
const optionOf = {
  users: (u) => ({ value: u.id ?? u.user_id, label: u.label || u.account || u.name || u.email || u.phone || String(u.id ?? u.user_id),
    sublabel: u.label ? '' : [u.tenant_name && `${u.tenant_name}${u.tenant_sn ? '（' + u.tenant_sn + '）' : ''}`, u.email, u.phone].filter(Boolean).join(' · ') }),
  tenants: (t) => ({ value: t.id ?? t.tenant_id,
    label: t.label || (t.name || t.sn ? `${t.name || t.sn}${t.sn && t.name ? '（' + t.sn + '）' : ''}` : String(t.id ?? t.tenant_id)) }),
  keys: (k) => ({ value: k.id ?? k.key_id, label: k.label || k.name || k.key_name || 'API 密钥',
    sublabel: k.label ? '' : [k.key_hint || k.hint, k.user_account, k.tenant_name].filter(Boolean).join(' · ') }),
  models: (m) => typeof m === 'string' ? { value: m, label: m }
    : { value: m.id ?? m.model ?? m.public_model ?? m.name, label: m.label || m.public_model || m.model || m.name || String(m.id), sublabel: m.label ? '' : (m.app_code || '') },
  channels: (c) => ({ value: c.id ?? c.channel_id, label: c.label || c.name || c.code || String(c.id ?? c.channel_id),
    sublabel: c.label ? '' : [c.code, c.provider_type].filter(Boolean).join(' · ') }),
}

async function loadFilters() {
  filtersError.value = ''
  try {
    const query = platform.value && filters.value.tenantId ? '?tenant_id=' + filters.value.tenantId : ''
    const data = await management('call-logs/options' + query)
    for (const kind of Object.keys(options.value)) {
      const seen = new Set()
      options.value[kind] = asList(data?.[kind]).map(optionOf[kind])
        .filter(o => o.value != null && o.value !== '' && !seen.has(String(o.value)) && seen.add(String(o.value)))
    }
  } catch (e) {
    // Fallback until the filters endpoint lands: tenants/channels from
    // their list endpoints (platform), the rest stay empty.
    filtersError.value = '筛选选项加载失败：' + e.message
    if (platform.value) {
      try { options.value.tenants = (await loadAllTenants()).map(optionOf.tenants) } catch { /* keep empty */ }
      try { options.value.channels = asList(await management('channels')).map(optionOf.channels) } catch { /* keep empty */ }
    }
  }
}

async function onTenantChange() {
  filters.value.userId = ''
  filters.value.keyId = ''
  await loadFilters()
}

async function load() {
  loading.value = true
  error.value = ''
  const params = new URLSearchParams({ page: String(page.value), page_size: String(pageSize.value) })
  if (platform.value && filters.value.tenantId) params.set('tenant_id', filters.value.tenantId)
  if (filters.value.userId) params.set('user_id', filters.value.userId)
  if (filters.value.keyId) params.set('key_id', filters.value.keyId)
  if (filters.value.model) params.set('model', filters.value.model)
  if (filters.value.channelId) params.set('channel_id', filters.value.channelId)
  if (filters.value.status) params.set('status', filters.value.status)
  if (filters.value.from) params.set('from', new Date(filters.value.from).toISOString())
  if (filters.value.to) params.set('to', new Date(filters.value.to).toISOString())
  try {
    const data = await management('call-logs?' + params)
    rows.value = asList(data)
    total.value = data?.total ?? rows.value.length
  } catch (e) { error.value = e.message }
  finally { loading.value = false }
}
function search() { page.value = 1; load() }
async function reset() {
  filters.value = { tenantId: '', userId: '', keyId: '', model: '', channelId: '', status: '', from: '', to: '' }
  await loadFilters()
  search()
}
onMounted(async () => { await loadFilters(); await load() })
</script>
<template>
  <section class="panel">
    <form class="filters" @submit.prevent="search">
      <label>开始时间<HelpTip text-key="calllogs.start" /><input v-model="filters.from" type="datetime-local" class="field-select" /></label>
      <label>结束时间<HelpTip text-key="calllogs.end" /><input v-model="filters.to" type="datetime-local" class="field-select" /></label>
      <label v-if="platform">租户<HelpTip text-key="calllogs.tenant" />
        <SearchSelect v-model="filters.tenantId" :options="options.tenants" placeholder="搜索租户名称 / 编码" empty-label="全部租户" @change="onTenantChange" /></label>
      <label>用户<HelpTip text-key="calllogs.user" />
        <SearchSelect v-model="filters.userId" :options="options.users" placeholder="搜索用户账号" empty-label="全部用户" /></label>
      <label>API 密钥<HelpTip text-key="calllogs.key" />
        <SearchSelect v-model="filters.keyId" :options="options.keys" placeholder="搜索密钥名称 / 标识" empty-label="全部密钥" /></label>
      <label>模型<HelpTip text-key="calllogs.model" />
        <SearchSelect v-model="filters.model" :options="options.models" placeholder="搜索模型名" empty-label="全部模型" /></label>
      <label>渠道账户<HelpTip text-key="calllogs.channel" />
        <SearchSelect v-model="filters.channelId" :options="options.channels" placeholder="搜索渠道名称 / 编码" empty-label="全部渠道" /></label>
      <label>状态<HelpTip text-key="calllogs.status" />
        <select v-model="filters.status" class="field-select">
          <option v-for="status in statuses" :key="status.value" :value="status.value">{{ status.label }}</option>
        </select>
      </label>
      <span class="filter-actions">
        <ElButton type="primary" native-type="submit" :loading="loading">查询</ElButton>
        <ElButton @click="reset">重置</ElButton>
      </span>
    </form>
    <p v-if="filtersError" role="alert" class="error">{{ filtersError }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-else-if="loading" role="status">正在加载调用明细…</p>
    <div v-else class="table-wrap">
      <table class="simple-table">
        <thead><tr>
          <th>时间</th><th v-if="platform">租户</th><th>用户</th><th>API Key</th><th>模型</th><th>渠道</th>
          <th>计费模式</th><th>用量</th><th>供货积分</th><th>零售积分</th><th>状态</th><th>耗时</th><th>请求 ID</th>
        </tr></thead>
        <tbody>
          <tr v-for="row in rows" :key="row.id || row.request_id">
            <td class="nowrap">{{ timeLabel(row) }}</td>
            <td v-if="platform">{{ tenantLabel(row) }}</td>
            <td>{{ userLabel(row) }}</td>
            <td>{{ keyLabel(row) }}</td>
            <td>{{ modelLabel(row) }}<div v-if="row.upstream_model && row.upstream_model !== modelLabel(row)" class="muted small">上游 {{ row.upstream_model }}</div></td>
            <td>{{ channelLabel(row) }}</td>
            <td>{{ billingLabel(row) }}</td>
            <td>{{ usageLabel(row) }}</td>
            <td>{{ row.supply_points ?? row.supply ?? '—' }}</td>
            <td>{{ row.retail_points ?? row.retail ?? '—' }}</td>
            <td><span class="tag" :class="{ 'tag-danger': ['failed', 'dead'].includes(row.status), 'tag-pending': ['running', 'queued', 'unknown'].includes(row.status) }">{{ statusLabel(row.status) }}</span>
              <div v-if="row.error" class="error small">{{ row.error }}</div></td>
            <td class="nowrap">{{ durationLabel(row) }}</td>
            <td class="key">{{ row.request_id || '—' }}</td>
          </tr>
          <tr v-if="!rows.length"><td :colspan="platform ? 13 : 12" class="muted">暂无调用明细。</td></tr>
        </tbody>
      </table>
    </div>
    <div class="pagination">
      <span>共 {{ total }} 条 · 第 {{ page }} 页</span>
      <PageSizeSelect v-model="pageSize" :disabled="loading" @change="page = 1; load()" />
      <ElButton :disabled="loading || page <= 1" @click="page--; load()">上一页</ElButton>
      <ElButton :disabled="loading || page * pageSize >= total" @click="page++; load()">下一页</ElButton>
    </div>
  </section>
</template>
<style scoped>
.filters { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; align-items: end; margin-bottom: 16px; }
.filters label { display: grid; gap: 6px; font-size: 14px; font-weight: 600; }
.filter-actions { display: flex; gap: 10px; }
.table-wrap { overflow-x: auto; }
.simple-table { width: 100%; border-collapse: collapse; font-size: 14px; }
.simple-table th, .simple-table td { text-align: left; padding: 10px 8px; border-bottom: 1px solid #e3eae6; vertical-align: top; }
.nowrap { white-space: nowrap; }
.key { overflow-wrap: anywhere; }
.muted { color: #586b65; }
.small { font-size: 12px; }
</style>
