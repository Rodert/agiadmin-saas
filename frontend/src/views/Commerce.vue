<script setup>
import HelpTip from '../components/HelpTip.vue'
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElInput } from 'element-plus'
import { management } from '../admin'
import TenantSelect from '../components/TenantSelect.vue'
import CrudTable from '../components/CrudTable.vue'
import PageSizeSelect from '../components/PageSizeSelect.vue'

const props = defineProps({ scope: String })
const platform = computed(() => props.scope === 'platform')
// One shared tenant selection drives 上分 / 年费 on the platform side.
// 兑换码生成与管理在独立的兑换码管理页。
const tenantId = ref('')
const tenant = ref(null)
const summary = ref(null)
const message = ref('')
const failed = ref(false)
const busy = ref(false)
const amount = ref('')
const points = ref('')
const proof = ref('')

async function load() {
  try {
    summary.value = await management('commerce' + (platform.value && tenantId.value ? '?tenant_id=' + tenantId.value : ''))
  } catch (e) { message.value = e.message; failed.value = true }
}

function onTenantChange(selected) {
  tenant.value = selected
  supplyPage.value = 1; feePage.value = 1
  load(); loadRecords()
}

async function run(action) {
  if (platform.value && !tenantId.value) {
    message.value = '请先选择租户。'
    failed.value = true
    return
  }
  busy.value = true
  message.value = ''
  failed.value = false
  try {
    await action()
    message.value = '操作成功。'
    await load(); await loadRecords()
  } catch (e) { message.value = e.message; failed.value = true }
  finally { busy.value = false }
}

const supply = () => run(() => management(`tenants/${tenantId.value}/supply-purchases`, 'POST',
  { amount_minor: Number(amount.value), points: points.value, proof_ref: proof.value, currency: 'CNY' }))
const annual = () => run(() => management(`tenants/${tenantId.value}/annual-fees`, 'POST',
  { amount_minor: Number(amount.value), years: 1, proof_ref: proof.value, currency: 'CNY' }))

// Tenant-side commercial config: recharge packages, payment merchant and
// membership plans (previously API-only, tenants could not configure them).
const pkg = ref({ code: '', price: '', points: '' })
const merchant = ref({ channel: 'epay', merchantNo: '', name: '', gateway: '', appId: '', credential: '', paymentKey: '' })
const plan = ref({ code: '', name: '', price: '', days: '', apps: 'chat,image' })
const savePackage = () => run(() => management('recharge-packages', 'POST',
  { package_code: pkg.value.code, price_minor: Number(pkg.value.price), grant_points: pkg.value.points }))
const saveMerchant = () => run(() => management('payment-merchants', 'POST',
  { channel: merchant.value.channel, merchant_no: merchant.value.merchantNo, name: merchant.value.name,
    gateway_url: merchant.value.gateway, app_id: merchant.value.appId,
    credential_ref: merchant.value.credential, payment_key: merchant.value.paymentKey, currency: 'CNY' }))
const savePlan = () => run(() => management('membership-plans', 'POST',
  { plan_code: plan.value.code, name: plan.value.name, sale_price_minor: Number(plan.value.price),
    duration_days: plan.value.days ? Number(plan.value.days) : null,
    apps: plan.value.apps.split(',').map(s => s.trim()).filter(Boolean) }))

// 上分/年费记录：平台可按所选租户筛选（未选看全部），租户只看本站。
const supplyRows = ref([]); const feeRows = ref([])
const supplyTotal = ref(0); const feeTotal = ref(0)
const supplyPage = ref(1); const feePage = ref(1)
const supplySize = ref(20); const feeSize = ref(20)
const yuan = (minor) => (Number(minor || 0) / 100).toFixed(2) + ' 元'
const when = (v) => v ? new Date(v).toLocaleString() : '—'
async function loadRecords() {
  const q = (page, size) => '?page=' + page + '&page_size=' + size + (platform.value && tenantId.value ? '&tenant_id=' + tenantId.value : '')
  try {
    const a = await management('supply-purchases' + q(supplyPage.value, supplySize.value))
    supplyRows.value = (a.items || []).map(r => ({ ...r, tenantLabel: r.tenant_name + '（' + r.tenant_sn + '）', amountLabel: yuan(r.amount_minor), operatorLabel: r.operator_account || ('#' + r.operator_id), timeLabel: when(r.created_at) }))
    supplyTotal.value = a.total || 0
    const b = await management('annual-fees' + q(feePage.value, feeSize.value))
    feeRows.value = (b.items || []).map(r => ({ ...r, tenantLabel: r.tenant_name + '（' + r.tenant_sn + '）', amountLabel: yuan(r.amount_minor), rangeLabel: when(r.starts_at) + ' ~ ' + when(r.expires_at), operatorLabel: r.operator_account || ('#' + r.operator_id), timeLabel: when(r.created_at) }))
    feeTotal.value = b.total || 0
  } catch (e) { message.value = e.message; failed.value = true }
}
const supplyPages = computed(() => Math.max(1, Math.ceil(supplyTotal.value / supplySize.value)))
const feePages = computed(() => Math.max(1, Math.ceil(feeTotal.value / feeSize.value)))
onMounted(() => { load(); loadRecords() })
</script>
<template>
  <section class="panel">
    <h2>商业运营</h2>
    <p v-if="summary">供货积分 {{ summary.supply_points }} · 充值订单 {{ summary.recharge_orders }} · 待审提现 {{ summary.pending_withdrawals }}</p>
    <div class="form-grid">
      <label v-if="platform">租户（上分 / 年费共用，必选）<HelpTip text-key="commerce.tenant" />
        <TenantSelect v-model="tenantId" placeholder="请选择租户（必选）" @change="onTenantChange" />
      </label>
      <label>金额（分）<HelpTip text-key="commerce.amount" /><ElInput v-model="amount" inputmode="numeric" /></label>
      <label>供货积分<HelpTip text-key="commerce.points" /><ElInput v-model="points" inputmode="decimal" /></label>
      <label>对公凭证<HelpTip text-key="commerce.proof" /><ElInput v-model="proof" /></label>
    </div>
    <p v-if="platform && tenant" class="muted">当前租户：{{ tenant.name }}（{{ tenant.sn }}）</p>
    <div class="actions">
      <ElButton v-if="platform" type="primary" :loading="busy" :disabled="!tenantId" @click="supply">手动上供货积分</ElButton>
      <ElButton v-if="platform" :loading="busy" :disabled="!tenantId" @click="annual">登记一年期平台费</ElButton>
      <ElButton @click="load">刷新</ElButton>
    </div>
    <template v-if="!platform">
      <h3>充值套餐</h3>
      <div class="form-grid">
        <label>套餐编码<HelpTip text-key="commerce.pkgCode" /><ElInput v-model="pkg.code" /></label>
        <label>价格（分）<HelpTip text-key="commerce.pkgPrice" /><ElInput v-model="pkg.price" inputmode="numeric" /></label>
        <label>赠送积分<HelpTip text-key="commerce.pkgPoints" /><ElInput v-model="pkg.points" inputmode="decimal" /></label>
      </div>
      <div class="actions"><ElButton type="primary" :loading="busy" @click="savePackage">保存充值套餐</ElButton></div>
      <h3>收款商户</h3>
      <div class="form-grid">
        <label>渠道（epay/alipay/wechat）<HelpTip text-key="commerce.channel" /><ElInput v-model="merchant.channel" /></label>
        <label>商户号<HelpTip text-key="commerce.merchantNo" /><ElInput v-model="merchant.merchantNo" /></label>
        <label>商户名称<HelpTip text-key="commerce.merchantName" /><ElInput v-model="merchant.name" /></label>
        <label>网关地址<HelpTip text-key="commerce.gateway" /><ElInput v-model="merchant.gateway" /></label>
        <label>AppID<HelpTip text-key="commerce.appId" /><ElInput v-model="merchant.appId" /></label>
        <label>商户密钥<HelpTip text-key="commerce.credential" /><ElInput v-model="merchant.credential" type="password" show-password /></label>
        <label>支付标识 payment_key<HelpTip text-key="commerce.paymentKey" /><ElInput v-model="merchant.paymentKey" /></label>
      </div>
      <div class="actions"><ElButton type="primary" :loading="busy" @click="saveMerchant">保存收款商户</ElButton></div>
      <h3>会员计划</h3>
      <div class="form-grid">
        <label>计划编码<HelpTip text-key="commerce.planCode" /><ElInput v-model="plan.code" /></label>
        <label>计划名称<HelpTip text-key="commerce.planName" /><ElInput v-model="plan.name" /></label>
        <label>售价（分）<HelpTip text-key="commerce.planPrice" /><ElInput v-model="plan.price" inputmode="numeric" /></label>
        <label>时长天数（空=长期）<HelpTip text-key="commerce.planDays" /><ElInput v-model="plan.days" inputmode="numeric" /></label>
        <label>包含应用（chat,image）<HelpTip text-key="commerce.planApps" /><ElInput v-model="plan.apps" /></label>
      </div>
      <div class="actions"><ElButton type="primary" :loading="busy" @click="savePlan">保存会员计划</ElButton></div>
    </template>

  </section>
  <section class="panel record-panel">
    <h2>上分记录</h2>
    <CrudTable :rows="supplyRows" row-key="id" empty-text="暂无上分记录" :columns="[
      { prop: 'purchase_no', label: '单号' }, { prop: 'tenantLabel', label: '租户' },
      { prop: 'amountLabel', label: '金额' }, { prop: 'points', label: '供货积分' },
      { prop: 'proof_ref', label: '对公凭证' }, { prop: 'operatorLabel', label: '操作人' },
      { prop: 'timeLabel', label: '时间' }]" />
    <div class="pagination"><span>共 {{ supplyTotal }} 条 · 第 {{ supplyPage }} / {{ supplyPages }} 页</span>
      <PageSizeSelect v-model="supplySize" @change="supplyPage = 1; loadRecords()" />
      <ElButton :disabled="supplyPage <= 1" @click="supplyPage--; loadRecords()">上一页</ElButton>
      <ElButton :disabled="supplyPage >= supplyPages" @click="supplyPage++; loadRecords()">下一页</ElButton></div>
  </section>
  <section class="panel record-panel">
    <h2>年费记录</h2>
    <CrudTable :rows="feeRows" row-key="id" empty-text="暂无年费记录" :columns="[
      { prop: 'tenantLabel', label: '租户' }, { prop: 'amountLabel', label: '金额' },
      { prop: 'rangeLabel', label: '起止时间' }, { prop: 'status', label: '状态' },
      { prop: 'proof_ref', label: '对公凭证' }, { prop: 'operatorLabel', label: '操作人' },
      { prop: 'timeLabel', label: '登记时间' }]" />
    <div class="pagination"><span>共 {{ feeTotal }} 条 · 第 {{ feePage }} / {{ feePages }} 页</span>
      <PageSizeSelect v-model="feeSize" @change="feePage = 1; loadRecords()" />
      <ElButton :disabled="feePage <= 1" @click="feePage--; loadRecords()">上一页</ElButton>
      <ElButton :disabled="feePage >= feePages" @click="feePage++; loadRecords()">下一页</ElButton></div>
    <p v-if="message" role="status" :class="{ error: failed }">{{ message }}</p>
  </section>
</template>
<style scoped>
.form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; margin: 16px 0; }
.form-grid label { display: grid; gap: 6px; font-size: 14px; font-weight: 600; }
.actions { display: flex; gap: 10px; flex-wrap: wrap; margin: 12px 0; }
.muted { color: #586b65; }
.record-panel { margin-top: 16px; }
pre { white-space: pre-wrap; }
</style>
