<script setup>
import { onMounted, ref } from 'vue'
import { ElButton, ElInput } from 'element-plus'
import { management } from '../admin'
const props = defineProps({ scope: String })
const summary = ref(null); const message = ref(''); const busy = ref(false)
const tenantId = ref(''); const amount = ref(''); const points = ref(''); const proof = ref('')
const codePoints = ref('100'); const codeCount = ref('10'); const codes = ref([])
async function load(){ try{ summary.value = await management('commerce' + (props.scope==='platform' && tenantId.value ? '?tenant_id='+tenantId.value : '')) }catch(e){ message.value=e.message } }
async function run(fn){ busy.value=true; message.value=''; try{ await fn(); message.value='操作成功'; await load() }catch(e){ message.value=e.message } finally{ busy.value=false } }
const supply=()=>run(()=>management(`tenants/${tenantId.value}/supply-purchases`,'POST',{amount_minor:Number(amount.value),points:points.value,proof_ref:proof.value,currency:'CNY'}))
const annual=()=>run(()=>management(`tenants/${tenantId.value}/annual-fees`,'POST',{amount_minor:Number(amount.value),years:1,proof_ref:proof.value,currency:'CNY'}))
const makeCodes=()=>run(async()=>{ const r=await management('redemption-batches','POST',{tenant_id:Number(tenantId.value)||0,points:codePoints.value,count:Number(codeCount.value),name:'batch'}); codes.value=r.codes||[] })
onMounted(load)
</script>
<template>
 <section class="panel">
  <h2>商业运营</h2>
  <p v-if="summary">供货积分 {{ summary.supply_points }} · 充值订单 {{ summary.recharge_orders }} · 待审提现 {{ summary.pending_withdrawals }}</p>
  <div class="form-grid">
   <label v-if="scope==='platform'">租户 ID<ElInput v-model="tenantId" /></label>
   <label>金额（分）<ElInput v-model="amount" /></label>
   <label>供货积分<ElInput v-model="points" /></label>
   <label>对公凭证<ElInput v-model="proof" /></label>
  </div>
  <div class="actions">
   <ElButton v-if="scope==='platform'" type="primary" :loading="busy" @click="supply">手动上供货积分</ElButton>
   <ElButton v-if="scope==='platform'" :loading="busy" @click="annual">登记一年期平台费</ElButton>
   <ElButton @click="load">刷新</ElButton>
  </div>
  <h3>兑换码</h3>
  <div class="form-grid"><label>面额积分<ElInput v-model="codePoints" /></label><label>数量<ElInput v-model="codeCount" /></label></div>
  <ElButton type="primary" :loading="busy" @click="makeCodes">生成兑换码</ElButton>
  <pre v-if="codes.length">{{ codes.join('\n') }}</pre>
  <p v-if="message" role="status">{{ message }}</p>
 </section>
</template>
<style scoped>.form-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(180px,1fr));gap:12px;margin:16px 0}.actions{display:flex;gap:10px;flex-wrap:wrap}pre{white-space:pre-wrap}</style>
