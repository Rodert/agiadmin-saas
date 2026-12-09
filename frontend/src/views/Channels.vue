<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElDialog, ElInput } from 'element-plus'
import { asList, can, management } from '../admin'

// Model channel aggregation: one channel = one upstream account
// (protocol + endpoint + API key). Models are fetched from the upstream,
// mapped (对外模型名可改 / 上游模型名保留原名) and imported as specs.
// The same model may live on several channels: each spec is one route
// with priority / weight / health, switched automatically by the backend
// scheduling module. No account pool.
const channels = ref([])
const selectedId = ref('')
const specs = ref([])
const loading = ref(true)
const specsLoading = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const testResults = ref({})
const canWrite = computed(() => can('channels-write'))
const selected = computed(() => channels.value.find(c => String(c.id) === String(selectedId.value)) || null)

const protocols = [
  { value: 'openai', label: 'OpenAI', endpoint: 'https://api.openai.com/v1' },
  { value: 'claude', label: 'Claude', endpoint: 'https://api.anthropic.com/v1' },
  { value: 'grok', label: 'Grok', endpoint: 'https://api.x.ai/v1' },
  { value: 'deepseek', label: 'DeepSeek', endpoint: 'https://api.deepseek.com' },
]
const apps = [{ value: 'chat', label: '对话' }, { value: 'image', label: '生图' }]
// Billing modes never cross between chat and image: chat is per-request
// or per-token, image is per-image or per-token. Only the selected app's
// modes and price fields are shown or submitted. Meter unit is derived
// from the mode on the backend, never configured separately.
const billingModesByApp = {
  chat: [{ value: 'per_request', label: '按每次' }, { value: 'usage', label: '按 token' }],
  image: [{ value: 'per_image', label: '按每张' }, { value: 'usage', label: '按 token' }],
}
const billingModesFor = (appCode) => billingModesByApp[appCode] || billingModesByApp.chat
const defaultBillingMode = (appCode) => billingModesFor(appCode)[0].value
// Keep a row's mode valid for its app when the app switches.
function fixBillingMode(row) {
  if (!billingModesFor(row.app_code).some(m => m.value === row.billing_mode)) {
    row.billing_mode = defaultBillingMode(row.app_code)
  }
}
const flatPriceLabel = (appCode, mode, kind) => mode === 'usage'
  ? `${kind}默认单价（积分/千Token）`
  : `${kind}价（积分/${appCode === 'image' ? '张' : '次'}）`
const usageKeys = [
  { value: 'input', label: '输入' }, { value: 'output', label: '输出' },
  { value: 'cache', label: '缓存' }, { value: 'thinking', label: '思考' }, { value: 'tool', label: '工具' },
]
const emptyUsagePrices = () => Object.fromEntries(usageKeys.map(k => [k.value, '0']))
function parsePrices(raw) {
  const prices = emptyUsagePrices()
  try {
    const data = typeof raw === 'string' ? JSON.parse(raw || '{}') : (raw || {})
    for (const key of Object.keys(prices)) if (data[key] != null) prices[key] = String(data[key])
  } catch { /* keep zeros */ }
  return prices
}
const numericPrices = (prices) => Object.fromEntries(usageKeys.map(k => [k.value, Number(prices?.[k.value]) || 0]))
const billingLabel = (spec) => (spec.app_code || spec.capability) === 'image' ? '按张'
  : spec.billing_mode === 'per_request' ? '按次' : '按用量'
const protocolOf = (channel) => channel.vendor || channel.provider_type || ''
const protocolLabel = (channel) => protocolOf(channel) === 'demo' ? '演示渠道' : protocols.find(p => p.value === protocolOf(channel))?.label || protocolOf(channel) || '—'
const appLabel = (value) => apps.find(a => a.value === value)?.label || value || '—'
const meterLabel = (spec) => spec.billing_mode === 'usage' ? '每千 Token' : spec.billing_mode === 'per_image' ? '每张' : '每次'
const keyMasked = (channel) => channel.api_key_masked || channel.key_masked || channel.masked_key
  || channel.secret_masked || channel.key_hint || (channel.secret_configured ? '••••••••（已配置）' : '未配置')
const statusLabel = (status) => status === 'active' ? '启用' : '已停用'

// Route health, as reported by the scheduling module.
function healthOf(spec) {
  const raw = spec.health_status || spec.health || (spec.healthy === true ? 'healthy' : spec.healthy === false ? 'unhealthy' : '')
  if (['healthy', 'ok', 'active', 'up'].includes(raw)) return { label: '健康', cls: '' }
  if (['unhealthy', 'down', 'failed', 'error'].includes(raw)) return { label: '异常', cls: 'tag-danger' }
  if (['degraded', 'warning', 'cooldown'].includes(raw)) return { label: raw === 'cooldown' ? '冷却中' : '降级', cls: 'tag-pending' }
  return { label: raw || '未知', cls: 'tag-unbound' }
}
const priorityOf = (spec) => spec.priority ?? 100
const weightOf = (spec) => spec.weight ?? 1

async function loadChannels(keepSelection = true) {
  loading.value = true
  error.value = ''
  try {
    channels.value = asList(await management('channels'))
    if (!keepSelection || !channels.value.some(c => String(c.id) === String(selectedId.value))) {
      selectedId.value = channels.value[0] ? String(channels.value[0].id) : ''
    }
    await loadSpecs()
  } catch (e) { error.value = e.message }
  finally { loading.value = false }
}

async function loadSpecs() {
  if (!selectedId.value) { specs.value = []; return }
  specsLoading.value = true
  try { specs.value = asList(await management(`channels/${selectedId.value}/specs`)) }
  catch (e) { error.value = e.message }
  finally { specsLoading.value = false }
}

async function selectChannel(channel) {
  selectedId.value = String(channel.id)
  notice.value = ''
  await loadSpecs()
}

// ---- channel create / edit ----
const channelDialog = ref(false)
const channelDraft = ref({})
function openChannel(channel = null) {
  channelDraft.value = channel ? {
    id: channel.id, code: channel.code, name: channel.name || '',
    provider_type: protocolOf(channel) || 'openai', remark: channel.remark || '',
    endpoint: channel.endpoint || '', api_key: '', status: channel.status || 'active',
  } : { id: null, code: '', name: '', provider_type: 'openai', remark: '', endpoint: '', api_key: '', status: 'active' }
  channelDialog.value = true
  error.value = ''
}
async function saveChannel() {
  busy.value = true
  error.value = ''
  const draft = channelDraft.value
  const payload = {
    code: draft.code.trim(), name: draft.name.trim(),
    provider_type: draft.provider_type, remark: draft.remark.trim(),
    endpoint: draft.endpoint.trim(), status: draft.status,
  }
  // Key is write-only: blank on edit keeps the stored key. The list only
  // ever shows it masked.
  if (draft.api_key.trim()) payload.secret_ref = draft.api_key.trim()
  else if (!draft.id) payload.secret_ref = ''
  try {
    const saved = await management(draft.id ? `channels/${draft.id}` : 'channels', draft.id ? 'PUT' : 'POST', payload)
    channelDialog.value = false
    notice.value = draft.id ? '渠道已保存。' : '渠道已创建，可获取模型列表导入。'
    await loadChannels(false)
    if (saved?.id) { selectedId.value = String(saved.id); await loadSpecs() }
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

// ---- one-click test dialog: per-model live test, batches of 3 ----
const testDialog = ref(false)
const testChannelRow = ref(null)
const testRows = ref([])
const testingAll = ref(false)
async function openTestDialog(channel) {
  await selectChannel(channel)
  testChannelRow.value = channel
  testRows.value = specs.value.map(spec => ({
    spec, state: 'idle', latency: null, text: '未测试',
  }))
  testDialog.value = true
}
async function testOne(row) {
  if (row.state === 'running') return
  row.state = 'running'; row.text = '测试中…'; row.latency = null
  const start = performance.now()
  try {
    const result = await management(`channels/${testChannelRow.value.id}/test-model`, 'POST', { spec_id: String(row.spec.id) })
    row.latency = result?.latency_ms ?? Math.round(performance.now() - start)
    row.state = result?.ok ? 'ok' : 'fail'
    row.text = result?.ok ? (result.message || '正常')
      : ({ channel_secret_missing: '未配置 API Key', upstream_unreachable: '上游不可达', upstream_error: '上游返回错误' + (result.status ? '（' + result.status + '）' : '') })[result?.error] || result?.message || result?.error || '测试失败'
  } catch (e) {
    row.latency = Math.round(performance.now() - start)
    row.state = 'fail'; row.text = '测试失败：' + e.message
  }
}
async function testAll() {
  if (testingAll.value) return
  testingAll.value = true
  try {
    for (let i = 0; i < testRows.value.length; i += 3) {
      await Promise.all(testRows.value.slice(i, i + 3).map(testOne))
    }
    const ok = testRows.value.filter(r => r.state === 'ok').length
    testResults.value = { ...testResults.value, [testChannelRow.value.id]: {
      ok: ok === testRows.value.length, text: `模型测试 ${ok}/${testRows.value.length} 正常` } }
    await loadSpecs()
  } finally { testingAll.value = false }
}

// ---- fetch upstream models + mapping import ----
const importDialog = ref(false)
const fetched = ref([])
const fetchQuery = ref('')
const defaults = ref({
  app_code: 'chat', supply: '2', retail: '3', priority: 100, weight: 1,
  billing_mode: 'per_request', retail_prices: emptyUsagePrices(), supply_prices: emptyUsagePrices(),
})
const importedKeys = computed(() => new Set(specs.value.flatMap(s => [s.upstream_model, s.public_model, s.model].filter(Boolean))))
const visibleFetched = computed(() => fetched.value.filter(row =>
  !fetchQuery.value || row.upstream_model.includes(fetchQuery.value) || row.model.includes(fetchQuery.value)))
const chosen = computed(() => fetched.value.filter(row => row.selected))

async function fetchModels(channel) {
  await selectChannel(channel)
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    const data = await management(`channels/${channel.id}/fetch-models`, 'POST', {})
    fetched.value = asList(data).map(item => {
      const upstream = typeof item === 'string' ? item : (item.upstream_model || item.id || item.model || item.name || '')
      const display = typeof item === 'string' ? item : (item.model && item.model !== upstream ? item.model : upstream)
      return {
        upstream_model: upstream, model: display,
        // Fetching only lists models; nothing is pre-selected or imported
        // until the user checks rows and confirms the import.
        selected: false,
        app_code: defaults.value.app_code,
        supply: defaults.value.supply, retail: defaults.value.retail,
        priority: defaults.value.priority, weight: defaults.value.weight,
        billing_mode: defaults.value.billing_mode,
        retail_prices: { ...defaults.value.retail_prices }, supply_prices: { ...defaults.value.supply_prices },
      }
    }).filter(row => row.upstream_model)
    fetchQuery.value = ''
    importDialog.value = true
    if (!fetched.value.length) notice.value = '上游未返回模型，请检查渠道地址、协议与 API Key。'
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

function applyDefaults() {
  for (const row of chosen.value) Object.assign(row, {
    app_code: defaults.value.app_code,
    supply: defaults.value.supply, retail: defaults.value.retail,
    priority: defaults.value.priority, weight: defaults.value.weight,
    billing_mode: defaults.value.billing_mode,
    retail_prices: { ...defaults.value.retail_prices }, supply_prices: { ...defaults.value.supply_prices },
  })
}
const setAllVisible = (value) => visibleFetched.value.forEach(row => {
  if (!importedKeys.value.has(row.upstream_model)) row.selected = value
})
const invertVisible = () => visibleFetched.value.forEach(row => {
  if (!importedKeys.value.has(row.upstream_model)) row.selected = !row.selected
})

const pricePattern = /^[0-9]{1,16}([.][0-9]{1,4})?$/
async function importModels() {
  if (!chosen.value.length) { error.value = '请至少勾选一个模型。'; return }
  for (const row of chosen.value) {
    if (!row.model.trim()) { error.value = `上游模型 ${row.upstream_model} 的对外模型名不能为空。`; return }
    if (!pricePattern.test(row.supply) || !pricePattern.test(row.retail)) {
      error.value = `模型 ${row.model} 的供货价 / 零售价请填写非负积分（最多四位小数）。`; return
    }
  }
  busy.value = true
  error.value = ''
  try {
    const result = await management(`channels/${selectedId.value}/import-models`, 'POST', {
      models: chosen.value.map(row => ({
        model: row.model.trim(), public_model: row.model.trim(), upstream_model: row.upstream_model,
        app_code: row.app_code,
        default_supply: row.supply, default_retail: row.retail,
        priority: Number.isFinite(Number(row.priority)) ? Number(row.priority) : 100, weight: Number(row.weight) || 1,
        billing_mode: row.billing_mode,
        price_json: row.billing_mode === 'usage' ? numericPrices(row.retail_prices) : {},
        supply_price_json: row.billing_mode === 'usage' ? numericPrices(row.supply_prices) : {},
        status: 'active',
      })),
    })
    importDialog.value = false
    const count = result?.imported ?? result?.created ?? result?.count ?? chosen.value.length
    notice.value = `已导入 ${count} 个模型路由到渠道 ${selected.value?.code || ''}。同名模型可继续导入到其他渠道自动切换。`
    await loadSpecs()
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

// ---- per-model route: pricing / capability / priority / weight / on-off ----
const specDialog = ref(false)
const specDraft = ref({})
function specPayload(spec, overrides = {}) {
  const merged = { ...spec, ...overrides }
  const appCode = merged.app_code || merged.capability || 'chat'
  const publicModel = merged.public_model || merged.model
  return {
    spec_code: merged.spec_code, model: publicModel, public_model: publicModel,
    upstream_model: merged.upstream_model || publicModel,
    app_code: appCode,
    cost: String(merged.cost ?? '0'), cost_unit: merged.cost_unit || 'points',
    default_supply: String(merged.default_supply ?? merged.supply_points ?? '0'),
    default_retail: String(merged.default_retail ?? merged.retail_points ?? '0'),
    max_quantity: Number(merged.max_quantity) || 1, status: merged.status,
    priority: Number.isFinite(Number(merged.priority)) ? Number(merged.priority) : 100, weight: Number(merged.weight) || 1,
    billing_mode: billingModesFor(appCode).some(m => m.value === merged.billing_mode)
      ? merged.billing_mode : defaultBillingMode(appCode),
    price_json: merged.billing_mode === 'usage' ? numericPrices(merged.retail_prices || parsePrices(merged.price_json)) : {},
    supply_price_json: merged.billing_mode === 'usage' ? numericPrices(merged.supply_prices || parsePrices(merged.supply_price_json)) : {},
  }
}
function openSpec(spec) {
  specDraft.value = {
    ...spec, app_code: spec.app_code || spec.capability || 'chat',
    model: spec.public_model || spec.model, public_model: spec.public_model || spec.model,
    upstream_model: spec.upstream_model || spec.public_model || spec.model,
    priority: priorityOf(spec), weight: weightOf(spec),
    billing_mode: billingModesFor(spec.app_code || spec.capability || 'chat').some(m => m.value === spec.billing_mode) ? spec.billing_mode : defaultBillingMode(spec.app_code || spec.capability || 'chat'),
    retail_prices: parsePrices(spec.price_json), supply_prices: parsePrices(spec.supply_price_json),
  }
  specDialog.value = true
  error.value = ''
}
async function saveSpec() {
  busy.value = true
  error.value = ''
  try {
    await management(`channels/${selectedId.value}/specs/${specDraft.value.id}`, 'PUT', specPayload(specDraft.value))
    specDialog.value = false
    notice.value = '模型路由已保存。'
    await loadSpecs()
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}
async function toggleSpec(spec) {
  busy.value = true
  error.value = ''
  try {
    await management(`channels/${selectedId.value}/specs/${spec.id}`, 'PUT',
      specPayload(spec, { status: spec.status === 'active' ? 'disabled' : 'active' }))
    notice.value = `模型 ${spec.public_model || spec.model} 已${spec.status === 'active' ? '停用' : '启用'}。`
    await loadSpecs()
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

onMounted(() => loadChannels(false))
</script>
<template>
  <section class="panel">
    <div class="panel-head">
      <p>渠道是上游账号（协议 + 地址 + Key）。获取模型后勾选导入，可改对外模型名、上游名保留原名；同一模型可挂多个渠道，按优先级（越小越优先）与权重自动切换。</p>
      <span class="head-actions">
        <ElButton :loading="loading" @click="loadChannels()">刷新</ElButton>
        <ElButton v-if="canWrite" type="primary" @click="openChannel()">新建渠道</ElButton>
      </span>
    </div>
    <p v-if="notice" role="status" class="success">{{ notice }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-if="loading" role="status">正在加载渠道…</p>
    <table v-else class="simple-table">
      <thead><tr><th>渠道</th><th>协议</th><th>备注</th><th>地址</th><th>API Key</th><th>状态</th><th class="right">操作</th></tr></thead>
      <tbody>
        <tr v-for="channel in channels" :key="channel.id" :class="{ current: String(channel.id) === String(selectedId) }">
          <td>{{ channel.name || channel.code }}<div class="muted small">{{ channel.code }}<span v-if="channel.model_count != null"> · {{ channel.model_count }} 个模型</span></div></td>
          <td>{{ protocolLabel(channel) }}</td>
          <td>{{ channel.remark || '—' }}</td>
          <td class="endpoint">{{ channel.endpoint }}</td>
          <td class="key">{{ keyMasked(channel) }}</td>
          <td><span class="tag" :class="{ 'tag-disabled': channel.status !== 'active' }">{{ statusLabel(channel.status) }}</span>
            <div v-if="testResults[channel.id]" :class="testResults[channel.id].ok ? 'success' : 'error'">{{ testResults[channel.id].text }}</div></td>
          <td class="right">
            <ElButton link type="primary" @click="selectChannel(channel)">模型</ElButton>
            <ElButton v-if="canWrite" link :loading="busy" @click="fetchModels(channel)">获取模型</ElButton>
            <ElButton link :loading="busy" @click="openTestDialog(channel)">一键测试</ElButton>
            <ElButton v-if="canWrite" link @click="openChannel(channel)">编辑</ElButton>
          </td>
        </tr>
        <tr v-if="!channels.length"><td colspan="7" class="muted">暂无渠道，请先新建渠道。</td></tr>
      </tbody>
    </table>

    <template v-if="selected">
      <h3>模型路由 · {{ selected.code }}（{{ protocolLabel(selected) }}）</h3>
      <p class="muted">对外模型名是本站展示与调用名，上游模型名是渠道实际模型名。优先级越小越优先，同优先级按权重分流，异常路由自动切换到其他渠道。</p>
      <p v-if="specsLoading" role="status">正在加载模型…</p>
      <table v-else class="simple-table">
        <thead><tr><th>对外模型名</th><th>上游模型名</th><th>能力</th><th>计费模式</th><th>计费单位</th><th>供货价</th><th>零售价</th><th>优先级</th><th>权重</th><th>健康状态</th><th>状态</th><th class="right">操作</th></tr></thead>
        <tbody>
          <tr v-for="spec in specs" :key="spec.id">
            <td>{{ spec.public_model || spec.model }}</td>
            <td class="key">{{ spec.upstream_model || spec.public_model || spec.model }}</td>
            <td>{{ appLabel(spec.app_code || spec.capability) }}</td>
            <td>{{ billingLabel(spec) }}</td>
            <td>{{ meterLabel(spec) }}</td>
            <td>{{ spec.default_supply ?? spec.supply_points }}</td>
            <td>{{ spec.default_retail ?? spec.retail_points }}</td>
            <td>{{ priorityOf(spec) }}</td>
            <td>{{ weightOf(spec) }}</td>
            <td><span class="tag" :class="healthOf(spec).cls">{{ healthOf(spec).label }}</span>
              <div v-if="spec.consecutive_failures" class="error small">连续失败 {{ spec.consecutive_failures }} 次</div>
              <div v-if="spec.cooldown_until" class="muted small">冷却至 {{ new Date(spec.cooldown_until).toLocaleString() }}</div></td>
            <td><span class="tag" :class="{ 'tag-disabled': spec.status !== 'active' }">{{ statusLabel(spec.status) }}</span></td>
            <td class="right">
              <ElButton v-if="canWrite" link type="primary" @click="openSpec(spec)">定价 / 路由</ElButton>
              <ElButton v-if="canWrite" link :loading="busy" @click="toggleSpec(spec)">{{ spec.status === 'active' ? '停用' : '启用' }}</ElButton>
            </td>
          </tr>
          <tr v-if="!specs.length"><td colspan="12" class="muted">该渠道暂无模型，点击「获取模型」从上游导入。</td></tr>
        </tbody>
      </table>
    </template>
  </section>

  <ElDialog v-model="channelDialog" :title="channelDraft.id ? '编辑渠道' : '新建渠道'" width="min(560px, 92vw)"
    :close-on-click-modal="!busy" :show-close="!busy">
    <form class="dialog-form" @submit.prevent="saveChannel">
      <label>渠道编码<ElInput v-model="channelDraft.code" required maxlength="64" placeholder="如 openai-official、relay-a" /></label>
      <label>渠道名称<ElInput v-model="channelDraft.name" maxlength="120" placeholder="如 OpenAI 官方、中转 A" /></label>
      <label>协议
        <select v-model="channelDraft.provider_type" class="field-select">
          <option v-for="protocol in protocols" :key="protocol.value" :value="protocol.value">{{ protocol.label }}（{{ protocol.value }}）</option>
        </select>
      </label>
      <label>接口地址<ElInput v-model="channelDraft.endpoint" required maxlength="512"
        :placeholder="protocols.find(p => p.value === channelDraft.provider_type)?.endpoint || 'https://…/v1'" /></label>
      <label>API Key<ElInput v-model="channelDraft.api_key" type="password" autocomplete="new-password"
        :placeholder="channelDraft.id ? '留空保持不变，列表只显示掩码' : '上游 API Key，列表只显示掩码'" /></label>
      <label>备注<ElInput v-model="channelDraft.remark" maxlength="255" placeholder="手工填写，如官方直连、中转 A" /></label>
      <label>状态
        <select v-model="channelDraft.status" class="field-select">
          <option value="active">启用</option><option value="disabled">停用</option>
        </select>
      </label>
      <p v-if="error" role="alert" class="error">{{ error }}</p>
      <div class="actions"><ElButton :disabled="busy" @click="channelDialog = false">取消</ElButton>
        <ElButton type="primary" native-type="submit" :loading="busy">保存渠道</ElButton></div>
    </form>
  </ElDialog>

  <ElDialog v-model="testDialog" :title="'一键测试 · ' + (testChannelRow?.code || '')" width="min(860px, 96vw)">
    <div class="import-tools">
      <ElButton type="primary" :loading="testingAll" :disabled="!testRows.length" @click="testAll">全部测试（每批 3 个）</ElButton>
      <span class="muted">共 {{ testRows.length }} 个模型，逐个显示状态与耗时，不刷新页面</span>
    </div>
    <div class="import-list">
      <table class="simple-table">
        <thead><tr><th>模型</th><th>上游模型名</th><th>能力</th><th>状态</th><th>耗时</th><th>结果</th><th class="right">操作</th></tr></thead>
        <tbody>
          <tr v-for="row in testRows" :key="row.spec.id">
            <td>{{ row.spec.public_model || row.spec.model }}</td>
            <td class="key">{{ row.spec.upstream_model || row.spec.public_model || row.spec.model }}</td>
            <td>{{ appLabel(row.spec.app_code || row.spec.capability) }}</td>
            <td><span class="tag" :class="{ 'tag-danger': row.state === 'fail', 'tag-pending': row.state === 'running', 'tag-unbound': row.state === 'idle' }">{{ { idle: '未测试', running: '测试中', ok: '正常', fail: '异常' }[row.state] }}</span></td>
            <td>{{ row.latency != null ? row.latency + 'ms' : '—' }}</td>
            <td :class="row.state === 'ok' ? 'success' : row.state === 'fail' ? 'error' : 'muted'">{{ row.text }}</td>
            <td class="right"><ElButton link type="primary" :loading="row.state === 'running'" :disabled="testingAll" @click="testOne(row)">测试</ElButton></td>
          </tr>
          <tr v-if="!testRows.length"><td colspan="7" class="muted">该渠道暂无已导入模型，先点「获取模型」勾选添加。</td></tr>
        </tbody>
      </table>
    </div>
    <div class="actions"><ElButton @click="testDialog = false">关闭</ElButton></div>
  </ElDialog>

  <ElDialog v-model="importDialog" :title="'获取模型 · ' + (selected?.code || '')" width="min(980px, 96vw)"
    :close-on-click-modal="!busy" :show-close="!busy">
    <div class="import-tools">
      <ElInput v-model="fetchQuery" placeholder="搜索模型名" clearable aria-label="搜索模型名" />
      <ElButton @click="setAllVisible(true)">全选当前</ElButton>
      <ElButton @click="invertVisible">反选当前</ElButton>
      <ElButton @click="setAllVisible(false)">取消全选</ElButton>
      <span class="muted">已选 {{ chosen.length }} / {{ fetched.length }}，勾选后点确认导入才会写入模型路由</span>
    </div>
    <div class="defaults">
      <label>默认应用<select v-model="defaults.app_code" class="field-select" @change="fixBillingMode(defaults)">
        <option v-for="app in apps" :key="app.value" :value="app.value">{{ app.label }}</option></select></label>
      <label>计费模式<select v-model="defaults.billing_mode" class="field-select">
        <option v-for="mode in billingModesFor(defaults.app_code)" :key="mode.value" :value="mode.value">{{ mode.label }}</option></select></label>
      <label>{{ flatPriceLabel(defaults.app_code, defaults.billing_mode, '供货') }}<ElInput v-model="defaults.supply" inputmode="decimal" /></label>
      <label>{{ flatPriceLabel(defaults.app_code, defaults.billing_mode, '零售') }}<ElInput v-model="defaults.retail" inputmode="decimal" /></label>
      <label>优先级<ElInput v-model.number="defaults.priority" type="number" /></label>
      <label>权重<ElInput v-model.number="defaults.weight" type="number" min="1" /></label>
      <ElButton @click="applyDefaults">应用到已选</ElButton>
    </div>
    <p class="muted small">{{ defaults.billing_mode === 'usage' ? '按 token：下方填每千 Token 单价（供货/零售），上方为未填分项时的默认单价。' : defaults.app_code === 'image' ? '按每张：上方供货价/零售价即每张交付图片的积分。' : '按每次：上方供货价/零售价即每次请求的积分。' }}导入后可在模型路由设置中逐个修改。</p>
    <div v-if="defaults.billing_mode === 'usage'" class="usage-prices">
      <span v-for="key in usageKeys" :key="key.value" class="usage-price">
        <label>{{ key.label }}零售（/千Token）<ElInput v-model="defaults.retail_prices[key.value]" inputmode="decimal" /></label>
        <label>{{ key.label }}供货（/千Token）<ElInput v-model="defaults.supply_prices[key.value]" inputmode="decimal" /></label>
      </span>
    </div>
    <div class="import-list">
      <table class="simple-table">
        <thead><tr><th></th><th>对外模型名（可改）</th><th>上游模型名（原名）</th><th>应用</th><th>计费模式</th><th>供货价</th><th>零售价</th><th>优先级</th><th>权重</th></tr></thead>
        <tbody>
          <tr v-for="row in visibleFetched" :key="row.upstream_model">
            <td><input v-model="row.selected" type="checkbox" :disabled="importedKeys.has(row.upstream_model)" :aria-label="'导入 ' + row.upstream_model" /></td>
            <td><ElInput v-model="row.model" :disabled="!row.selected" /></td>
            <td class="key">{{ row.upstream_model }}
              <span v-if="importedKeys.has(row.upstream_model)" class="tag tag-unbound">本渠道已导入</span></td>
            <td><select v-model="row.app_code" class="field-select" :disabled="!row.selected" @change="fixBillingMode(row)">
              <option v-for="app in apps" :key="app.value" :value="app.value">{{ app.label }}</option></select></td>
            <td><select v-model="row.billing_mode" class="field-select" :disabled="!row.selected">
              <option v-for="mode in billingModesFor(row.app_code)" :key="mode.value" :value="mode.value">{{ mode.label }}</option></select></td>
            <td><ElInput v-model="row.supply" inputmode="decimal" :disabled="!row.selected" /></td>
            <td><ElInput v-model="row.retail" inputmode="decimal" :disabled="!row.selected" /></td>
            <td><ElInput v-model.number="row.priority" type="number" :disabled="!row.selected" /></td>
            <td><ElInput v-model.number="row.weight" type="number" min="1" :disabled="!row.selected" /></td>
          </tr>
          <tr v-if="!visibleFetched.length"><td colspan="9" class="muted">没有匹配的模型。</td></tr>
        </tbody>
      </table>
    </div>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <div class="actions">
      <ElButton :disabled="busy" @click="importDialog = false">取消</ElButton>
      <ElButton type="primary" :loading="busy" :disabled="!chosen.length" @click="importModels">添加 {{ chosen.length }} 个模型</ElButton>
    </div>
  </ElDialog>

  <ElDialog v-model="specDialog" title="模型路由设置" width="min(560px, 92vw)" :close-on-click-modal="!busy" :show-close="!busy">
    <form class="dialog-form" @submit.prevent="saveSpec">
      <label>对外模型名<ElInput v-model="specDraft.public_model" required maxlength="160" /></label>
      <label>上游模型名<ElInput v-model="specDraft.upstream_model" required maxlength="160" /></label>
      <label>能力 / 应用
        <select v-model="specDraft.app_code" class="field-select" @change="fixBillingMode(specDraft)">
          <option v-for="app in apps" :key="app.value" :value="app.value">{{ app.label }}（{{ app.value }}）</option>
        </select>
      </label>
      <label>计费模式
        <select v-model="specDraft.billing_mode" class="field-select">
          <option v-for="mode in billingModesFor(specDraft.app_code)" :key="mode.value" :value="mode.value">{{ mode.label }}</option>
        </select>
      </label>
      <div class="two">
        <label>{{ flatPriceLabel(specDraft.app_code, specDraft.billing_mode, '供货') }}<ElInput v-model="specDraft.default_supply" required inputmode="decimal" /></label>
        <label>{{ flatPriceLabel(specDraft.app_code, specDraft.billing_mode, '零售') }}<ElInput v-model="specDraft.default_retail" required inputmode="decimal" /></label>
        <label>优先级（越小越优先）<ElInput v-model.number="specDraft.priority" type="number" /></label>
        <label>权重<ElInput v-model.number="specDraft.weight" type="number" min="1" /></label>
      </div>
      <template v-if="specDraft.billing_mode === 'usage'">
        <p class="muted small">下方为每千 Token 单价；上方供货 / 零售为未填分项时的默认单价。</p>
        <div class="usage-prices">
          <span v-for="key in usageKeys" :key="key.value" class="usage-price">
            <label>{{ key.label }}零售（/千Token）<ElInput v-model="specDraft.retail_prices[key.value]" inputmode="decimal" /></label>
            <label>{{ key.label }}供货（/千Token）<ElInput v-model="specDraft.supply_prices[key.value]" inputmode="decimal" /></label>
          </span>
        </div>
      </template>
      <p v-else class="muted small">{{ specDraft.app_code === 'image' ? '按实际交付张数计费，上方供货价 / 零售价为每张积分。' : '上方供货价 / 零售价即每次请求的固定积分。' }}</p>
      <label>状态
        <select v-model="specDraft.status" class="field-select">
          <option value="active">启用</option><option value="disabled">停用</option>
        </select>
      </label>
      <p v-if="error" role="alert" class="error">{{ error }}</p>
      <div class="actions"><ElButton :disabled="busy" @click="specDialog = false">取消</ElButton>
        <ElButton type="primary" native-type="submit" :loading="busy">保存</ElButton></div>
    </form>
  </ElDialog>
</template>
<style scoped>
.head-actions { display: flex; gap: 10px; flex-wrap: wrap; }
.muted { color: #586b65; }
.small { font-size: 12px; }
.simple-table { width: 100%; border-collapse: collapse; margin: 12px 0 20px; font-size: 14px; }
.simple-table th, .simple-table td { text-align: left; padding: 10px 8px; border-bottom: 1px solid #e3eae6; vertical-align: top; }
.simple-table .right { text-align: right; white-space: nowrap; }
.simple-table tr.current td { background: #eef6f2; }
.endpoint, .key { overflow-wrap: anywhere; }
.dialog-form { display: grid; gap: 12px; }
.dialog-form label, .defaults label { display: grid; gap: 6px; font-size: 14px; font-weight: 600; }
.two { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.import-tools { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; margin-bottom: 12px; }
.import-tools .el-input { max-width: 280px; }
.defaults { display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); gap: 10px; align-items: end; margin-bottom: 12px; }
.import-list { max-height: 46vh; overflow: auto; }
.import-list .el-input, .import-list .field-select { min-width: 92px; height: 34px; }
.usage-prices { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 10px; margin: 12px 0; }
.usage-price { display: grid; gap: 8px; }
.usage-price label { display: grid; gap: 6px; font-size: 13px; font-weight: 600; }
</style>
