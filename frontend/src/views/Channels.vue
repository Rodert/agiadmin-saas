<script setup>
import HelpTip from '../components/HelpTip.vue'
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
const apps = [{ value: 'chat', label: '对话' }, { value: 'image', label: '生图' }, { value: 'video', label: '视频' }]
const protocolOf = (channel) => channel.vendor || channel.provider_type || ''
const protocolLabel = (channel) => protocolOf(channel) === 'demo' ? '演示渠道' : protocols.find(p => p.value === protocolOf(channel))?.label || protocolOf(channel) || '—'
const appLabel = (value) => apps.find(a => a.value === value)?.label || value || '—'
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
const defaults = ref({ app_code: 'chat', priority: 100, weight: 1 })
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
        // Pre-fill from the backend's inferred type (chat/image); the
        // admin can still change each row or batch-apply the default.
        app_code: ['chat', 'image', 'video'].includes(item?.app_code) ? item.app_code : defaults.value.app_code,
        supported: item?.supported !== false,
        priority: defaults.value.priority, weight: defaults.value.weight,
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
    priority: defaults.value.priority, weight: defaults.value.weight,
  })
}
const setAllVisible = (value) => visibleFetched.value.forEach(row => {
  if (!importedKeys.value.has(row.upstream_model)) row.selected = value
})
const invertVisible = () => visibleFetched.value.forEach(row => {
  if (!importedKeys.value.has(row.upstream_model)) row.selected = !row.selected
})

async function importModels() {
  if (!chosen.value.length) { error.value = '请至少勾选一个模型。'; return }
  for (const row of chosen.value) {
    if (!row.model.trim()) { error.value = `上游模型 ${row.upstream_model} 的对外模型名不能为空。`; return }
  }
  // 视频应用尚未接通：选视频的行明确拦截，不静默改成对话。
  const videoRows = chosen.value.filter(row => row.app_code === 'video')
  if (videoRows.length) {
    error.value = `视频应用暂不支持，以下模型类型选了视频，不能导入：${videoRows.map(row => row.upstream_model).join('、')}。请改成对话或生图，或取消勾选后再导入。`
    return
  }
  busy.value = true
  error.value = ''
  try {
    const result = await management(`channels/${selectedId.value}/import-models`, 'POST', {
      models: chosen.value.map(row => ({
        model: row.model.trim(), public_model: row.model.trim(), upstream_model: row.upstream_model,
        app_code: row.app_code,
        priority: Number.isFinite(Number(row.priority)) ? Number(row.priority) : 100, weight: Number(row.weight) || 1,
        status: 'active',
      })),
    })
    importDialog.value = false
    const count = result?.imported ?? result?.created ?? result?.count ?? chosen.value.length
    notice.value = `已导入 ${count} 个模型路由到渠道 ${selected.value?.code || ''}。定价在「价格管理」中设置；同名模型可继续导入到其他渠道自动切换。`
    await loadSpecs()
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

// ---- per-model route: mapping / capability / priority / weight / on-off (pricing lives in 价格管理) ----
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
    status: merged.status,
    priority: Number.isFinite(Number(merged.priority)) ? Number(merged.priority) : 100, weight: Number(merged.weight) || 1,
  }
}
function openSpec(spec) {
  specDraft.value = {
    ...spec, app_code: spec.app_code || spec.capability || 'chat',
    model: spec.public_model || spec.model, public_model: spec.public_model || spec.model,
    upstream_model: spec.upstream_model || spec.public_model || spec.model,
    priority: priorityOf(spec), weight: weightOf(spec),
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
      <p class="muted">对外模型名是本站展示与调用名，上游模型名是渠道实际模型名。优先级越小越优先，同优先级按权重分流，异常路由自动切换到其他渠道。价格在「价格管理」中按模型设置。</p>
      <p v-if="specsLoading" role="status">正在加载模型…</p>
      <table v-else class="simple-table">
        <thead><tr><th>对外模型名</th><th>上游模型名</th><th>能力</th><th>优先级</th><th>权重</th><th>健康状态</th><th>状态</th><th class="right">操作</th></tr></thead>
        <tbody>
          <tr v-for="spec in specs" :key="spec.id">
            <td>{{ spec.public_model || spec.model }}</td>
            <td class="key">{{ spec.upstream_model || spec.public_model || spec.model }}</td>
            <td>{{ appLabel(spec.app_code || spec.capability) }}</td>
            <td>{{ priorityOf(spec) }}</td>
            <td>{{ weightOf(spec) }}</td>
            <td><span class="tag" :class="healthOf(spec).cls">{{ healthOf(spec).label }}</span>
              <div v-if="spec.consecutive_failures" class="error small">连续失败 {{ spec.consecutive_failures }} 次</div>
              <div v-if="spec.cooldown_until" class="muted small">冷却至 {{ new Date(spec.cooldown_until).toLocaleString() }}</div></td>
            <td><span class="tag" :class="{ 'tag-disabled': spec.status !== 'active' }">{{ statusLabel(spec.status) }}</span></td>
            <td class="right">
              <ElButton v-if="canWrite" link type="primary" @click="openSpec(spec)">路由设置</ElButton>
              <ElButton v-if="canWrite" link :loading="busy" @click="toggleSpec(spec)">{{ spec.status === 'active' ? '停用' : '启用' }}</ElButton>
            </td>
          </tr>
          <tr v-if="!specs.length"><td colspan="8" class="muted">该渠道暂无模型，点击「获取模型」从上游导入。</td></tr>
        </tbody>
      </table>
    </template>
  </section>

  <ElDialog v-model="channelDialog" :title="channelDraft.id ? '编辑渠道' : '新建渠道'" width="min(560px, 92vw)"
    :close-on-click-modal="!busy" :show-close="!busy">
    <form class="dialog-form" @submit.prevent="saveChannel">
      <label>渠道编码<HelpTip text-key="channels.code" /><ElInput v-model="channelDraft.code" required maxlength="64" placeholder="如 openai-official、relay-a" /></label>
      <label>渠道名称<HelpTip text-key="channels.name" /><ElInput v-model="channelDraft.name" maxlength="120" placeholder="如 OpenAI 官方、中转 A" /></label>
      <label>协议<HelpTip text-key="channels.protocol" />
        <select v-model="channelDraft.provider_type" class="field-select">
          <option v-for="protocol in protocols" :key="protocol.value" :value="protocol.value">{{ protocol.label }}（{{ protocol.value }}）</option>
        </select>
      </label>
      <label>接口地址<HelpTip text-key="channels.endpoint" /><ElInput v-model="channelDraft.endpoint" required maxlength="512"
        :placeholder="protocols.find(p => p.value === channelDraft.provider_type)?.endpoint || 'https://…/v1'" /></label>
      <label>API Key<HelpTip text-key="channels.apiKey" /><ElInput v-model="channelDraft.api_key" type="password" show-password autocomplete="new-password"
        :placeholder="channelDraft.id ? '留空保持不变，列表只显示掩码' : '上游 API Key，列表只显示掩码'" /></label>
      <label>备注<HelpTip text-key="channels.remark" /><ElInput v-model="channelDraft.remark" maxlength="255" placeholder="手工填写，如官方直连、中转 A" /></label>
      <label>状态<HelpTip text-key="channels.status" />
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
      <label>默认应用<HelpTip text-key="channels.defaultApp" /><select v-model="defaults.app_code" class="field-select" >
        <option v-for="app in apps" :key="app.value" :value="app.value">{{ app.label }}</option></select></label>
      <label>优先级<ElInput v-model.number="defaults.priority" type="number" /></label>
      <label>权重<HelpTip text-key="channels.weight" /><ElInput v-model.number="defaults.weight" type="number" min="1" /></label>
      <ElButton @click="applyDefaults">应用到已选</ElButton>
    </div>
    <p class="muted small">应用类型已按上游元数据/模型名自动识别为初始值，可逐行手动修改（对话/生图/视频），以你的选择为准导入；视频应用暂未接通，类型选视频的行会被拦截并提示，不能导入。导入只建立渠道与模型关系；供货价、零售价与计费模式在「价格管理」中按模型设置（一模型一份价）。</p>
    <div class="import-list">
      <table class="simple-table">
        <thead><tr><th></th><th>对外模型名（可改）</th><th>上游模型名（原名）</th><th>应用</th><th>优先级</th><th>权重</th></tr></thead>
        <tbody>
          <tr v-for="row in visibleFetched" :key="row.upstream_model">
            <td><input v-model="row.selected" type="checkbox" :disabled="importedKeys.has(row.upstream_model)" :aria-label="'导入 ' + row.upstream_model" /></td>
            <td><ElInput v-model="row.model" :disabled="!row.selected" /></td>
            <td class="key">{{ row.upstream_model }}
              <span v-if="importedKeys.has(row.upstream_model)" class="tag tag-unbound">本渠道已导入</span>
              <span v-if="!row.supported" class="tag tag-unbound">自动识别暂不支持类型</span></td>
            <td><select v-model="row.app_code" class="field-select" >
              <option v-for="app in apps" :key="app.value" :value="app.value">{{ app.label }}</option></select></td>
            <td><ElInput v-model.number="row.priority" type="number" :disabled="!row.selected" /></td>
            <td><ElInput v-model.number="row.weight" type="number" min="1" :disabled="!row.selected" /></td>
          </tr>
          <tr v-if="!visibleFetched.length"><td colspan="6" class="muted">没有匹配的模型。</td></tr>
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
      <label>对外模型名<HelpTip text-key="channels.publicModel" /><ElInput v-model="specDraft.public_model" required maxlength="160" /></label>
      <label>上游模型名<HelpTip text-key="channels.upstreamModel" /><ElInput v-model="specDraft.upstream_model" required maxlength="160" /></label>
      <label>能力 / 应用<HelpTip text-key="channels.app" />
        <select v-model="specDraft.app_code" class="field-select" >
          <option v-for="app in apps" :key="app.value" :value="app.value">{{ app.label }}（{{ app.value }}）</option>
        </select>
      </label>
      <div class="two">
        <label>优先级（越小越优先）<HelpTip text-key="channels.priority" /><ElInput v-model.number="specDraft.priority" type="number" /></label>
        <label>权重<HelpTip text-key="channels.weight" /><ElInput v-model.number="specDraft.weight" type="number" min="1" /></label>
      </div>
      <label>状态<HelpTip text-key="channels.status" />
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
