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
