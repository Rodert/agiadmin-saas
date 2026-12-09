<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElInput } from 'element-plus'
import { management } from '../admin'
import TenantSelect from '../components/TenantSelect.vue'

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
  load()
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
    await load()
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

onMounted(load)
</script>
<template>
  <section class="panel">
    <h2>商业运营</h2>
    <p v-if="summary">供货积分 {{ summary.supply_points }} · 充值订单 {{ summary.recharge_orders }} · 待审提现 {{ summary.pending_withdrawals }}</p>
    <div class="form-grid">
      <label v-if="platform">租户（上分 / 年费共用，必选）
        <TenantSelect v-model="tenantId" placeholder="请选择租户（必选）" @change="onTenantChange" />
      </label>
      <label>金额（分）<ElInput v-model="amount" inputmode="numeric" /></label>
      <label>供货积分<ElInput v-model="points" inputmode="decimal" /></label>
      <label>对公凭证<ElInput v-model="proof" /></label>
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
        <label>套餐编码<ElInput v-model="pkg.code" /></label>
        <label>价格（分）<ElInput v-model="pkg.price" inputmode="numeric" /></label>
        <label>赠送积分<ElInput v-model="pkg.points" inputmode="decimal" /></label>
      </div>
      <div class="actions"><ElButton type="primary" :loading="busy" @click="savePackage">保存充值套餐</ElButton></div>
      <h3>收款商户</h3>
      <div class="form-grid">
        <label>渠道（epay/alipay/wechat）<ElInput v-model="merchant.channel" /></label>
        <label>商户号<ElInput v-model="merchant.merchantNo" /></label>
        <label>商户名称<ElInput v-model="merchant.name" /></label>
        <label>网关地址<ElInput v-model="merchant.gateway" /></label>
        <label>AppID<ElInput v-model="merchant.appId" /></label>
        <label>商户密钥<ElInput v-model="merchant.credential" type="password" show-password /></label>
        <label>支付标识 payment_key<ElInput v-model="merchant.paymentKey" /></label>
      </div>
      <div class="actions"><ElButton type="primary" :loading="busy" @click="saveMerchant">保存收款商户</ElButton></div>
      <h3>会员计划</h3>
      <div class="form-grid">
        <label>计划编码<ElInput v-model="plan.code" /></label>
        <label>计划名称<ElInput v-model="plan.name" /></label>
        <label>售价（分）<ElInput v-model="plan.price" inputmode="numeric" /></label>
        <label>时长天数（空=长期）<ElInput v-model="plan.days" inputmode="numeric" /></label>
        <label>包含应用（chat,image）<ElInput v-model="plan.apps" /></label>
      </div>
      <div class="actions"><ElButton type="primary" :loading="busy" @click="savePlan">保存会员计划</ElButton></div>
    </template>
    <p v-if="message" role="status" :class="{ error: failed }">{{ message }}</p>
  </section>
</template>
<style scoped>
.form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; margin: 16px 0; }
.form-grid label { display: grid; gap: 6px; font-size: 14px; font-weight: 600; }
.actions { display: flex; gap: 10px; flex-wrap: wrap; margin: 12px 0; }
.muted { color: #586b65; }
pre { white-space: pre-wrap; }
</style>
