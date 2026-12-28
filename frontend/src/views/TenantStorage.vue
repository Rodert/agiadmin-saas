<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElInput, ElSwitch } from 'element-plus'
import { management } from '../admin'
import CrudTable from '../components/CrudTable.vue'
import HelpTip from '../components/HelpTip.vue'
import PageSizeSelect from '../components/PageSizeSelect.vue'

// 对象存储配置：同一页面双作用域。
// - 租户后台（scope=tenant）：可编辑本站存储配置。图片不进数据库、
//   存租户自己的对象存储（Cloudflare R2 默认，兼容阿里云 OSS/通用 S3）；
//   未配置时后端禁用生图（403 storage_not_configured）。
//   GET/PUT /v1/admin/tenant-storage/config，POST /v1/admin/tenant-storage/test
//   secret 不回显：GET 只给 secret_configured，PUT 时 secret_access_key
//   留空表示不修改已存密钥。
// - 平台后台（scope=platform）：只读跨租户列表，密钥只显示掩码/已配置，
//   查看记审计。GET /v1/admin/tenant-storage?q=&page=&page_size=
const props = defineProps({ scope: { type: String, default: 'platform' } })
const isTenant = computed(() => props.scope === 'tenant')

const gib = (bytes) => bytes == null ? '—' : (bytes / 1073741824).toFixed(2) + ' GiB'

// ---------- 租户侧：存储配置表单 ----------
const providers = [
  { value: 'r2', label: 'Cloudflare R2（默认）' },
  { value: 'oss', label: '阿里云 OSS' },
  { value: 's3', label: '通用 S3' },
]
// 后端 provider 取值做宽容归一（cloudflare_r2/aliyun_oss 等写法都能显示），
// 保存时统一回写 r2/oss/s3。
const normalizeProvider = (value) => {
  const v = String(value || '').toLowerCase()
  if (v.includes('r2')) return 'r2'
  if (v.includes('oss')) return 'oss'
  if (v.includes('s3')) return 's3'
  return 'r2'
}
const templates = {
  r2: { endpoint: '', endpointPlaceholder: 'https://<account_id>.r2.cloudflarestorage.com', region: 'auto', pathStyle: true,
    hint: 'R2：在 Cloudflare 控制台 R2 里建桶并创建 API 令牌，endpoint 把 <account_id> 换成你的账户 ID（不要带桶名），region 填 auto，路径风格保持打开，公开访问域名必填（桶的自定义域名或 r2.dev 地址）。' },
  oss: { endpoint: '', endpointPlaceholder: 'https://oss-cn-hangzhou.aliyuncs.com', region: 'cn-hangzhou', pathStyle: false,
    hint: '阿里云 OSS：endpoint 形如 https://oss-cn-hangzhou.aliyuncs.com（换成桶所在地域），region 填 cn-hangzhou 这类地域代码。' },
  s3: { endpoint: '', endpointPlaceholder: 'https://s3.<region>.amazonaws.com', region: '', pathStyle: false,
    hint: '通用 S3：填服务商给的 S3 兼容 endpoint 与 region；自建 MinIO 等通常需要打开路径风格。' },
}

const form = ref(null)
const secret = ref('')
const secretConfigured = ref(false)
const configured = ref(false)
const usedBytes = ref(null)
const quotaGiB = ref('')
const configLoading = ref(true)
const saving = ref(false)
const testing = ref(false)
const configError = ref('')
const configNotice = ref('')
const testResult = ref(null)

const template = computed(() => templates[form.value?.provider] || templates.r2)
const retentionOptions = computed(() => {
  const base = [7, 30, 90, 365]
  const current = Number(form.value?.retention_days)
  return current && !base.includes(current) ? [...base, current].sort((a, b) => a - b) : base
})

function applyTemplate(provider, { onlyEmpty = true } = {}) {
  const t = templates[provider]
  if (!t || !form.value) return
  if (!onlyEmpty || !form.value.region) form.value.region = t.region
  if (!onlyEmpty) form.value.path_style = t.pathStyle
}
function onProviderChange() {
  // 切服务商时套用该服务商的 region/路径风格模板；endpoint 已填的不动，
  // 没填时靠占位符提示该服务商的写法。
  applyTemplate(form.value.provider, { onlyEmpty: false })
  configNotice.value = ''
  testResult.value = null
}

async function loadConfig() {
  configLoading.value = true
  configError.value = ''
  try {
    const data = await management('tenant-storage/config')
    configured.value = !!data.configured
    secretConfigured.value = !!data.secret_configured
    usedBytes.value = data.used_bytes ?? null
    quotaGiB.value = data.quota_bytes ? String(+(data.quota_bytes / 1073741824).toFixed(2)) : ''
    form.value = {
      provider: normalizeProvider(data.provider),
      endpoint: data.endpoint || '',
      bucket: data.bucket || '',
      access_key_id: data.access_key_id || '',
      public_base_url: data.public_base_url || '',
      region: data.region || '',
      path_style: !!data.path_style,
      retention_days: data.retention_days || 30,
    }
    // 未配置过：按 R2 默认模板预填（region=auto、路径风格开）。
    if (!configured.value) applyTemplate(form.value.provider, { onlyEmpty: false })
    secret.value = ''
  } catch (e) { configError.value = e.message }
  finally { configLoading.value = false }
}

function payload() {
  const quota = parseFloat(quotaGiB.value)
  return {
    provider: form.value.provider,
    endpoint: form.value.endpoint.trim(),
    bucket: form.value.bucket.trim(),
    access_key_id: form.value.access_key_id.trim(),
    // 留空 = 不修改已存密钥；首次配置必须填。
    secret_access_key: secret.value,
    public_base_url: form.value.public_base_url.trim(),
    region: form.value.region.trim(),
    path_style: !!form.value.path_style,
    quota_bytes: Number.isFinite(quota) && quota > 0 ? Math.round(quota * 1073741824) : 0,
    retention_days: Number(form.value.retention_days) || 30,
  }
}
function validate() {
  if (!form.value.endpoint.trim()) return '请填写 Endpoint。'
  if (!form.value.bucket.trim()) return '请填写存储桶（Bucket）名称。'
  if (!form.value.access_key_id.trim()) return '请填写 Access Key ID。'
  if (!secretConfigured.value && !secret.value) return '首次配置请填写 Secret Access Key。'
  if (form.value.provider === 'r2' && !form.value.public_base_url.trim()) return 'R2 必须填写公开访问域名（桶的自定义域名或 r2.dev 地址），否则生成的图片打不开。'
  return ''
}

async function saveConfig() {
  configError.value = configNotice.value = ''
  const problem = validate()
  if (problem) { configError.value = problem; return }
  saving.value = true
  try {
    await management('tenant-storage/config', 'PUT', payload())
    configNotice.value = '存储配置已保存。建议再点「测试连接」确认能连通。'
    await loadConfig()
  } catch (e) { configError.value = e.message }
  finally { saving.value = false }
}

async function testConfig() {
  configError.value = configNotice.value = ''
  testResult.value = null
  const problem = validate()
  if (problem) { configError.value = problem; return }
  testing.value = true
  try {
    // 带上当前表单一起测（未保存的填写也能测；secret 留空用已存密钥）。
    const data = await management('tenant-storage/test', 'POST', payload())
    const ok = data?.ok !== false && data?.success !== false
    testResult.value = {
      ok,
      message: data?.message || (ok ? '连接成功，存储桶可正常读写。' : '连接失败，请检查 Endpoint、桶名与密钥。'),
    }
  } catch (e) {
    testResult.value = { ok: false, message: '连接失败：' + e.message }
  } finally { testing.value = false }
}

// ---------- 平台侧：只读列表（掩码） ----------
const rows = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const search = ref('')
const loading = ref(true)
const error = ref('')

const providerLabel = (value) => providers.find(p => p.value === normalizeProvider(value))?.label.replace('（默认）', '') || '—'
const displayRows = computed(() => rows.value.map(r => ({
  ...r,
  tenantLabel: `${r.tenant_name}（${r.tenant_sn}）`,
  configLabel: (r.config_status === 'configured' || r.configured || r.oss?.configured) ? '已配置' : '未配置（生图禁用）',
  providerLabel: r.provider || r.oss?.provider ? providerLabel(r.provider || r.oss?.provider) : '—',
  bucketLabel: r.bucket || r.oss?.bucket || '—',
  usageLabel: `${gib(r.used_bytes)} / ${gib(r.quota_bytes)}` +
    (r.usage_percent == null ? '' : `（${r.usage_percent.toFixed(1)}%）`),
  retentionLabel: r.retention_days + ' 天' + (r.cleanup_enabled ? '' : '（清理未运行）'),
  assetsLabel: `共 ${r.assets_total}，待转存 ${r.assets_pending_transfer}，失败 ${r.assets_failed_transfer}`,
  secretLabel: (r.secret_configured ?? r.oss?.secret_configured)
    ? (r.access_key_masked || r.oss?.access_key_masked || '已配置（掩码）') : '未配置',
})))
const pages = computed(() => Math.max(1, Math.ceil(total.value / pageSize.value)))

async function load() {
  loading.value = true
  error.value = ''
  const params = new URLSearchParams({ page: String(page.value), page_size: String(pageSize.value) })
  if (search.value.trim()) params.set('q', search.value.trim())
  try {
    const data = await management('tenant-storage?' + params)
    rows.value = data.items || []
    total.value = data.total || 0
  } catch (e) { error.value = e.message }
  finally { loading.value = false }
}
function searchNow() { page.value = 1; load() }
function turn(delta) {
  page.value = Math.min(pages.value, Math.max(1, page.value + delta))
  load()
}

onMounted(() => { isTenant.value ? loadConfig() : load() })
</script>
<template>
  <!-- 租户后台：本站对象存储配置（可编辑） -->
  <section v-if="isTenant" class="panel form-panel">
    <div class="panel-head">
      <p>生成图片不存数据库，存到本站自己的对象存储。配置保存后长期生效，刷新页面会回显已存配置，随时可以修改再保存；Secret 不回显，留空表示保留已存密钥，填新值则更换。未配置存储时本站不能生图。</p>
      <ElButton :loading="configLoading" @click="loadConfig">刷新</ElButton>
    </div>
    <p v-if="configError" role="alert" class="error">{{ configError }}</p>
    <p v-else-if="configLoading && !form" role="status">正在读取存储配置…</p>
    <template v-else-if="form">
      <p v-if="!configured" role="alert" class="storage-warn">
        本站尚未配置对象存储，生图功能当前禁用。填好下面配置并保存、测试连接通过后即可生图。
      </p>
      <p v-else class="success" role="status">
        已配置对象存储，当前占用 {{ gib(usedBytes) }}<template v-if="quotaGiB"> / 配额 {{ quotaGiB }} GiB</template>。
      </p>
      <form @submit.prevent="saveConfig" @input="configNotice = ''">
        <label for="storage-provider">存储服务商<HelpTip text-key="storage.provider" /></label>
        <select id="storage-provider" v-model="form.provider" class="field-select" @change="onProviderChange">
          <option v-for="p in providers" :key="p.value" :value="p.value">{{ p.label }}</option>
        </select>
        <p class="storage-hint">{{ template.hint }}</p>

        <label for="storage-endpoint">Endpoint<HelpTip text-key="storage.endpoint" /></label>
        <ElInput id="storage-endpoint" v-model="form.endpoint" :placeholder="template.endpointPlaceholder" maxlength="255" />
        <label for="storage-bucket">存储桶 Bucket<HelpTip text-key="storage.bucket" /></label>
        <ElInput id="storage-bucket" v-model="form.bucket" placeholder="例：my-site-images" maxlength="128" />
        <label for="storage-access-key">Access Key ID<HelpTip text-key="storage.accessKeyId" /></label>
        <ElInput id="storage-access-key" v-model="form.access_key_id" placeholder="服务商控制台创建的访问密钥 ID" maxlength="255" autocomplete="off" />
        <label for="storage-secret">Secret Access Key<HelpTip text-key="storage.secretAccessKey" /></label>
        <ElInput id="storage-secret" v-model="secret" type="password" show-password autocomplete="new-password"
          :placeholder="secretConfigured ? '已配置（不回显），留空表示不修改' : '首次配置必填，保存后不回显'" maxlength="512" />
        <label for="storage-region">Region<HelpTip text-key="storage.region" /></label>
        <ElInput id="storage-region" v-model="form.region" :placeholder="form.provider === 'r2' ? 'auto' : form.provider === 'oss' ? 'cn-hangzhou' : '服务商给的 region'" maxlength="64" />
        <label for="storage-public-url">公开访问域名{{ form.provider === 'r2' ? '（R2 必填）' : '（选填）' }}<HelpTip text-key="storage.publicBaseUrl" /></label>
        <ElInput id="storage-public-url" v-model="form.public_base_url" :placeholder="form.provider === 'r2' ? '例：https://pub-xxxx.r2.dev 或绑定桶的自定义域名' : '例：https://img.example.com，留空则按 endpoint 推导'" maxlength="255" />

        <div class="setting-row">
          <div><strong>路径风格 Path Style<HelpTip text-key="storage.pathStyle" /></strong>
            <p>R2 保持打开；OSS 保持关闭；自建 MinIO 等 S3 兼容存储通常需要打开。</p></div>
          <ElSwitch v-model="form.path_style" aria-label="路径风格" />
        </div>

        <label for="storage-quota">存储配额（GiB，选填）<HelpTip text-key="storage.quota" /></label>
        <ElInput id="storage-quota" v-model="quotaGiB" type="number" min="0" step="0.1" placeholder="例：10，留空或 0 表示不限制" />
        <label for="storage-retention">图片保留天数<HelpTip text-key="storage.retention" /></label>
        <select id="storage-retention" v-model.number="form.retention_days" class="field-select">
          <option v-for="d in retentionOptions" :key="d" :value="d">{{ d }} 天</option>
        </select>

        <p v-if="testResult" role="status" :class="testResult.ok ? 'success' : 'error'">{{ testResult.message }}</p>
        <p v-if="configNotice" role="status" class="success">{{ configNotice }}</p>
        <div class="actions">
          <ElButton type="primary" native-type="submit" :loading="saving" :disabled="testing">保存配置</ElButton>
          <ElButton :loading="testing" :disabled="saving" @click="testConfig">测试连接</ElButton>
        </div>
      </form>
    </template>
  </section>

  <!-- 平台后台：跨租户只读查看（密钥掩码） -->
  <section v-else class="panel">
    <div class="panel-head">
      <p>各租户对象存储配置状态、配额与占用（只读）。图片存租户自己的对象存储（R2 默认，兼容 OSS/S3），密钥不回显明文；查看记录审计日志。未配置的租户生图禁用。</p>
      <ElButton :loading="loading" @click="load">刷新</ElButton>
    </div>
    <form class="search-row" @submit.prevent="searchNow">
      <ElInput v-model="search" placeholder="搜索租户名称或编码" clearable />
      <ElButton native-type="submit" type="primary" :loading="loading">搜索</ElButton>
    </form>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-else-if="loading && !rows.length" role="status">正在读取租户存储…</p>
    <CrudTable v-else :rows="displayRows" row-key="tenant_id" empty-text="暂无租户"
      :columns="[
        { prop: 'tenantLabel', label: '租户' }, { prop: 'tenant_status', label: '状态' },
        { prop: 'configLabel', label: '配置状态' }, { prop: 'providerLabel', label: '服务商' },
        { prop: 'bucketLabel', label: '存储桶' }, { prop: 'usageLabel', label: '占用 / 配额' },
        { prop: 'retentionLabel', label: '保留期' }, { prop: 'assetsLabel', label: '资产' },
        { prop: 'secretLabel', label: '密钥' },
      ]" />
    <div class="pagination">
      <span>共 {{ total }} 个租户，第 {{ page }} / {{ pages }} 页</span>
      <PageSizeSelect v-model="pageSize" :disabled="loading" @change="page = 1; load()" />
      <ElButton :disabled="page <= 1 || loading" @click="turn(-1)">上一页</ElButton>
      <ElButton :disabled="page >= pages || loading" @click="turn(1)">下一页</ElButton>
    </div>
  </section>
</template>
<style scoped>
.search-row { display: flex; gap: 10px; margin-bottom: 16px; }
.search-row .el-input { max-width: 320px; }
.storage-warn { padding: 12px 14px; border: 1px solid #e5c07b; border-radius: 8px; background: #fdf3e0; color: #7a5205; }
.storage-hint { margin: 0; color: #60736a; font-size: 13px; line-height: 1.6; }
.setting-row { display: flex; align-items: center; justify-content: space-between; gap: 24px; padding: 14px 0 4px; }
.setting-row strong { font-weight: 600; font-size: 14px; }
.setting-row p { margin: 6px 0 0; color: #60736a; font-size: 14px; }
</style>
