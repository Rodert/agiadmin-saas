<script setup>
import HelpTip from '../components/HelpTip.vue'
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElDialog, ElInput } from 'element-plus'
import { asList, can, loadPrices, management, savePrice } from '../admin'
import CrudTable from '../components/CrudTable.vue'

// 价格管理: platform sets one price per model (supply/retail defaults +
// billing mode, shared by all channels) and syncs upstream prices.
// Tenant sets only its own retail override for image models.
const props = defineProps({ scope: String })
const platform = computed(() => props.scope === 'platform')
const canWrite = computed(() => can('pricing-write'))
const rows = ref([])
const channels = ref([])
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const notice = ref('')

const apps = { chat: '对话', image: '生图' }
const billingModesByApp = {
  chat: [{ value: 'per_request', label: '按每次' }, { value: 'usage', label: '按 token' }],
  image: [{ value: 'per_image', label: '按每张' }, { value: 'usage', label: '按 token' }],
}
const billingModesFor = (appCode) => billingModesByApp[appCode] || billingModesByApp.chat
const modeLabel = (row) => billingModesFor(row.app_code).find(m => m.value === row.billing_mode)?.label || row.billing_mode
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
const flatLabel = (appCode, mode, kind) => mode === 'usage'
  ? `${kind}默认单价（积分/千Token）`
  : `${kind}价（积分/${appCode === 'image' ? '张' : '次'}）`
function supplyText(row) {
  if (row.billing_mode !== 'usage') return String(row.default_supply ?? '0')
  const p = parsePrices(row.supply_price_json)
  return `入${p.input} 出${p.output} 缓${p.cache}`
}
function retailText(row) {
  if (row.billing_mode !== 'usage') return String(row.default_retail ?? '0')
  const p = parsePrices(row.price_json)
  return `入${p.input} 出${p.output} 缓${p.cache}`
}

async function reload() {
  loading.value = true
  error.value = ''
  try {
    if (platform.value) {
      const page = await management('pricing')
      rows.value = asList(page)
      channels.value = page?.channels || []
    } else {
      rows.value = await loadPrices()
    }
  } catch (e) { error.value = e.message }
  finally { loading.value = false }
}
onMounted(reload)

// ---- platform: edit one model's price ----
const editDialog = ref(false)
const draft = ref({})
function openEdit(row) {
  draft.value = {
    ...row,
    retail_prices: parsePrices(row.price_json),
    supply_prices: parsePrices(row.supply_price_json),
  }
  editDialog.value = true
  error.value = ''
}
async function saveEdit() {
  busy.value = true
  error.value = ''
  try {
    await management(`pricing/${draft.value.id}`, 'PUT', {
      billing_mode: draft.value.billing_mode,
      default_supply: String(draft.value.default_supply ?? '0'),
      default_retail: String(draft.value.default_retail ?? '0'),
      max_quantity: Number(draft.value.max_quantity) || 1,
      price_json: draft.value.billing_mode === 'usage' ? numericPrices(draft.value.retail_prices) : {},
      supply_price_json: draft.value.billing_mode === 'usage' ? numericPrices(draft.value.supply_prices) : {},
    })
    editDialog.value = false
    notice.value = `模型 ${draft.value.public_model} 价格已保存，多渠道共用。`
    await reload()
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

// ---- platform: sync upstream pricing (New API style /api/pricing) ----
const syncChannelId = ref('')
const syncDialog = ref(false)
const syncRows = ref([])
const syncMeta = ref({})
const syncChosen = computed(() => syncRows.value.filter(r => r.selected))
function formatSupply(map, mode) {
  if (!map) return '—'
  if (map.flat != null) return `${map.flat} 积分/${mode === 'per_image' ? '张' : '次'}`
  const parts = []
  if (map.input != null) parts.push(`输入 ${map.input}`)
  if (map.output != null) parts.push(`输出 ${map.output}`)
  if (map.cache != null) parts.push(`缓存 ${map.cache}`)
  return parts.join(' · ') + ' 积分/百万Token'
}
async function openSync() {
  if (!syncChannelId.value) { error.value = '请先选择要同步价格的渠道。'; return }
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    const preview = await management(`channels/${syncChannelId.value}/sync-pricing/preview`, 'POST', {})
    syncMeta.value = preview || {}
    syncRows.value = asList(preview).map(row => ({
      ...row, selected: Boolean(row.selectable && row.changed),
    }))
    syncDialog.value = true
    if (!syncRows.value.length) {
      notice.value = '上游有价格，但与本渠道已导入模型没有匹配项。'
    }
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}
async function applySync() {
  if (!syncChosen.value.length) return
  busy.value = true
  error.value = ''
  try {
    const result = await management(`channels/${syncChannelId.value}/sync-pricing/apply`, 'POST', {
      spec_ids: syncChosen.value.map(r => String(r.spec_id)),
    })
    syncDialog.value = false
    notice.value = `已同步 ${result?.applied ?? syncChosen.value.length} 个模型的供货价。`
    await reload()
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

// ---- tenant: own retail override (image models) ----
const tenantColumns = [{ prop: 'model', label: '模型', width: 160 }, { prop: 'retail_points', label: '本站零售积分', width: 140 }]
const tenantDraft = ref({})
const tenantOpen = ref(false)
const pattern = '[0-9]{1,16}([.][0-9]{1,4})?'
async function saveTenant() {
  busy.value = true
  error.value = ''
  try {
    await savePrice(tenantDraft.value.spec_id, { retail_points: tenantDraft.value.retail_points })
    tenantOpen.value = false
    notice.value = '价格已保存。'
    await reload()
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}
</script>
<template>
  <section class="panel">
    <div class="panel-head">
      <p v-if="platform">一模型一份价，多渠道共用：供货价、零售默认价与计费模式在这里设置。渠道与模型关系在「模型渠道」管理。供货价或零售价未设置（为 0）的模型标记「未定价」，用户端不可见、不可调用，补价后自动生效。</p>
      <p v-else>设置本站生图模型的零售积分（每张），不影响其他租户。</p>
      <span class="head-actions">
        <template v-if="platform && canWrite">
          <select v-model="syncChannelId" class="field-select" aria-label="选择同步渠道">
            <option value="">选择渠道同步上游价格</option>
            <option v-for="channel in channels" :key="channel.id" :value="String(channel.id)">
              {{ channel.name || channel.code }}（{{ channel.code }}）
            </option>
          </select>
          <ElButton :loading="busy" :disabled="!syncChannelId" @click="openSync">同步上游价格</ElButton>
        </template>
        <ElButton :loading="loading" @click="reload">刷新</ElButton>
      </span>
    </div>
    <p v-if="notice" role="status" class="success">{{ notice }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-if="loading" role="status">正在加载价格…</p>

    <table v-else-if="platform" class="simple-table">
      <thead><tr><th>模型</th><th>应用</th><th>计费模式</th><th>供货价</th><th>零售默认价</th><th>渠道</th><th class="right">操作</th></tr></thead>
      <tbody>
        <tr v-for="row in rows" :key="row.id">
          <td>{{ row.public_model }} <span v-if="!row.priced" class="tag tag-danger">未定价 · 用户不可见</span></td>
          <td>{{ apps[row.app_code] || row.app_code }}</td>
          <td>{{ modeLabel(row) }}</td>
          <td>{{ supplyText(row) }}</td>
          <td>{{ retailText(row) }}</td>
          <td>{{ row.channels || '—' }}<span v-if="row.channel_count" class="muted"> · {{ row.channel_count }} 个渠道</span></td>
          <td class="right"><ElButton v-if="canWrite" link type="primary" @click="openEdit(row)">编辑价格</ElButton></td>
        </tr>
        <tr v-if="!rows.length"><td colspan="7" class="muted">暂无模型，先到「模型渠道」获取并导入模型。</td></tr>
      </tbody>
    </table>

    <CrudTable v-else :rows="rows" :columns="tenantColumns" row-key="spec_id" empty-text="暂无启用的生图模型">
      <template #actions="{ row }">
        <ElButton v-if="can('image-prices-write')" link type="primary"
          @click="tenantDraft = { ...row }; tenantOpen = true">编辑</ElButton>
      </template>
    </CrudTable>
  </section>

  <ElDialog v-model="editDialog" :title="'编辑价格 · ' + (draft.public_model || '')" width="min(560px, 92vw)"
    :close-on-click-modal="!busy" :show-close="!busy">
    <form class="dialog-form" @submit.prevent="saveEdit">
      <label>计费模式<HelpTip text-key="pricing.mode" />
        <select v-model="draft.billing_mode" class="field-select">
          <option v-for="mode in billingModesFor(draft.app_code)" :key="mode.value" :value="mode.value">{{ mode.label }}</option>
        </select>
      </label>
      <div class="two">
        <label>{{ flatLabel(draft.app_code, draft.billing_mode, '供货') }}<HelpTip text-key="pricing.supplyFlat" /><ElInput v-model="draft.default_supply" required inputmode="decimal" /></label>
        <label>{{ flatLabel(draft.app_code, draft.billing_mode, '零售') }}<HelpTip text-key="pricing.retailFlat" /><ElInput v-model="draft.default_retail" required inputmode="decimal" /></label>
        <label v-if="draft.app_code === 'image'">单次最大张数<HelpTip text-key="pricing.maxQuantity" /><ElInput v-model.number="draft.max_quantity" type="number" min="1" /></label>
      </div>
      <template v-if="draft.billing_mode === 'usage'">
        <p class="muted small">下方为每千 Token 单价；上方供货 / 零售为未填分项时的默认单价。</p>
        <div class="usage-prices">
          <span v-for="key in usageKeys" :key="key.value" class="usage-price">
            <label>{{ key.label }}零售（/千Token）<HelpTip text-key="pricing.usageRetail" /><ElInput v-model="draft.retail_prices[key.value]" inputmode="decimal" /></label>
            <label>{{ key.label }}供货（/千Token）<HelpTip text-key="pricing.usageSupply" /><ElInput v-model="draft.supply_prices[key.value]" inputmode="decimal" /></label>
          </span>
        </div>
      </template>
      <p v-else class="muted small">{{ draft.app_code === 'image' ? '按实际交付张数计费，上方为每张积分。' : '上方为每次请求的固定积分。' }}</p>
      <p v-if="error" role="alert" class="error">{{ error }}</p>
      <div class="actions"><ElButton :disabled="busy" @click="editDialog = false">取消</ElButton>
        <ElButton type="primary" native-type="submit" :loading="busy">保存价格</ElButton></div>
    </form>
  </ElDialog>

  <ElDialog v-model="syncDialog" title="同步上游价格" width="min(980px, 96vw)"
    :close-on-click-modal="!busy" :show-close="!busy">
    <p class="muted">上游价格换算为供货积分：倍率 1 = 200 积分/百万输入 Token，输出与缓存按倍率折算，按次为美元 × 100。勾选后确认才写入，零售价不变。
      <span v-if="syncMeta.unmatched_upstream">上游另有 {{ syncMeta.unmatched_upstream }} 个模型未在本渠道导入，不同步。</span></p>
    <div class="import-list">
      <table class="simple-table">
        <thead><tr><th></th><th>模型</th><th>计费模式</th><th>当前供货价</th><th>上游供货价</th><th>状态</th></tr></thead>
        <tbody>
          <tr v-for="row in syncRows" :key="row.spec_id">
            <td><input v-model="row.selected" type="checkbox" :disabled="!row.selectable" :aria-label="'同步 ' + row.public_model" /></td>
            <td>{{ row.public_model }}<div v-if="row.upstream_model !== row.public_model" class="muted small">上游名 {{ row.upstream_model }}</div></td>
            <td>{{ modeLabel(row) }}</td>
            <td>{{ formatSupply(row.current_supply, row.billing_mode) }}</td>
            <td>{{ formatSupply(row.upstream_supply, row.billing_mode) }}</td>
            <td>
              <span v-if="!row.selectable" class="error small">{{ row.reason }}</span>
              <span v-else-if="row.changed" class="tag tag-pending">有变化</span>
              <span v-else class="tag tag-unbound">无变化</span>
            </td>
          </tr>
          <tr v-if="!syncRows.length"><td colspan="6" class="muted">没有可同步的模型。</td></tr>
        </tbody>
      </table>
    </div>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <div class="actions">
      <ElButton :disabled="busy" @click="syncDialog = false">取消</ElButton>
      <ElButton type="primary" :loading="busy" :disabled="!syncChosen.length" @click="applySync">同步 {{ syncChosen.length }} 个模型</ElButton>
    </div>
  </ElDialog>

  <ElDialog v-model="tenantOpen" title="编辑零售价" width="min(440px, 92vw)" :close-on-click-modal="!busy" :show-close="!busy">
    <p>{{ tenantDraft.model }}</p>
    <form class="dialog-form" @submit.prevent="saveTenant">
      <label>本站零售积分（每张）<HelpTip text-key="pricing.tenantRetail" /><ElInput v-model="tenantDraft.retail_points" required :pattern="pattern" inputmode="decimal" /></label>
      <p v-if="error" role="alert" class="error">{{ error }}</p>
      <div class="actions"><ElButton :disabled="busy" @click="tenantOpen = false">取消</ElButton>
        <ElButton type="primary" native-type="submit" :loading="busy">保存价格</ElButton></div>
    </form>
  </ElDialog>
</template>
<style scoped>
.head-actions { display: flex; gap: 10px; flex-wrap: wrap; align-items: center; }
.muted { color: #586b65; }
.small { font-size: 12px; }
.simple-table { width: 100%; border-collapse: collapse; margin: 12px 0 20px; font-size: 14px; }
.simple-table th, .simple-table td { text-align: left; padding: 10px 8px; border-bottom: 1px solid #e3eae6; vertical-align: top; }
.simple-table .right { text-align: right; white-space: nowrap; }
.dialog-form { display: grid; gap: 12px; }
.dialog-form label { display: grid; gap: 6px; font-size: 14px; font-weight: 600; }
.two { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
.import-list { max-height: 52vh; overflow: auto; }
.usage-prices { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 10px; margin: 12px 0; }
.usage-price { display: grid; gap: 8px; }
.usage-price label { display: grid; gap: 6px; font-size: 13px; font-weight: 600; }
</style>
