<script setup>
import { computed, onMounted, ref } from 'vue'
import { asList, isHttpUrl, pick, request } from './api'

const emit = defineEmits(['points-changed', 'membership-changed'])

const plans = ref([])
const methods = ref([])
const paymentKey = ref('')
const apps = ref([])
const loading = ref(false)
const orderingId = ref('')
const order = ref(null)
const error = ref('')
const notice = ref('')

const fmtMinor = (v) => (isNaN(Number(v)) ? '—' : (Number(v) / 100).toFixed(2))
const planPrice = (p) => (!p.sale_price_minor ? '免费' : `¥${fmtMinor(p.sale_price_minor)}`)
const orderState = computed(() => pick(order.value, ['state', 'status'], ''))
const payUrl = computed(() => {
  const url = pick(order.value, ['checkout_url', 'pay_url', 'payment_url'])
  return isHttpUrl(url) ? url : ''
})
const qrUrl = computed(() => {
  const url = pick(order.value, ['qr_code_url', 'qr_url', 'qrcode_url'])
  return isHttpUrl(url) ? url : ''
})

async function load() {
  loading.value = true
  error.value = ''
  const results = await Promise.allSettled([
    request('/v1/membership/plans'),
    request('/v1/payment/methods'),
    request('/v1/me'),
  ])
  const failures = []
  if (results[0].status === 'fulfilled') plans.value = asList(results[0].value)
  else failures.push(`会员套餐：${results[0].reason.message}`)
  if (results[1].status === 'fulfilled') {
    methods.value = asList(results[1].value)
    if (methods.value.length && !methods.value.some(m => m.payment_key === paymentKey.value)) {
      paymentKey.value = methods.value[0].payment_key
    }
  } else failures.push(`支付方式：${results[1].reason.message}`)
  if (results[2].status === 'fulfilled') apps.value = results[2].value?.apps || []
  else failures.push(`当前权益：${results[2].reason.message}`)
  if (failures.length) error.value = failures.join('；')
  loading.value = false
}
onMounted(load)

async function buy(plan) {
  error.value = ''
  notice.value = ''
  order.value = null
  orderingId.value = String(plan.id)
  try {
    const body = { plan_id: Number(plan.id) }
    if (paymentKey.value) {
      body.payment_key = paymentKey.value
      body.currency = methods.value.find(m => m.payment_key === paymentKey.value)?.currency || 'CNY'
    }
    const result = await request('/v1/membership/orders', { method: 'POST', body })
    order.value = result
    if (orderState.value === 'paid') {
      await load()
      notice.value = '开通成功，权益已刷新（以“当前可用功能”为准）。'
      emit('membership-changed')
      emit('points-changed')
    } else if (payUrl.value || qrUrl.value) {
      notice.value = '订单已创建，请完成支付后点击“刷新权益”确认开通。'
    } else {
      error.value = `订单已创建（${result?.order_no || '无订单号'}），但未返回支付链接：本站可能尚未配置支付方式，请联系站点客服。`
    }
  } catch (e) {
    error.value = `开通失败：${e.message}`
  } finally {
    orderingId.value = ''
  }
}

async function refreshAfterPay() {
  await load()
  if (!error.value) {
    notice.value = '权益已刷新，请以“当前可用功能”为准；如已付款未开通，请稍后再刷新或联系客服。'
    emit('membership-changed')
    emit('points-changed')
  }
}
</script>

<template>
  <section class="u-card">
    <h2>我的会员权益</h2>
    <p v-if="loading" class="u-muted" role="status">正在加载会员信息…</p>
    <p v-else class="u-muted" style="margin: 0">
      当前可用功能：{{ apps.length ? apps.join('、') : '接口未返回（可能尚未开通任何功能）' }}
    </p>
    <p v-if="error" class="u-error" role="alert">{{ error }}
      <button class="u-link-btn" type="button" @click="load">重试</button></p>
    <p v-if="notice" class="u-notice" role="status">{{ notice }}</p>
    <div v-if="order && (payUrl || qrUrl)" style="display: grid; gap: 12px; justify-items: start; margin-top: 12px">
      <img v-if="qrUrl" class="u-qr" :src="qrUrl" alt="支付二维码" />
      <div class="u-row">
        <a v-if="payUrl" class="u-btn primary" :href="payUrl" target="_blank" rel="noopener"
          style="text-decoration: none; display: inline-flex; align-items: center">前往支付</a>
        <button class="u-btn" type="button" :disabled="loading" @click="refreshAfterPay">刷新权益</button>
      </div>
    </div>
  </section>

  <section class="u-card">
    <h2>会员套餐</h2>
    <p class="u-sub">会员决定可用功能（如生图）；积分另行充值，互不替代。</p>
    <div v-if="plans.length" class="u-choices">
      <article v-for="plan in plans" :key="plan.id" class="u-choice">
        <strong>{{ plan.name || plan.plan_code }}</strong>
        <span v-if="plan.duration_days">{{ plan.duration_days }} 天</span>
        <span v-else>长期有效</span>
        <span v-if="plan.is_default">注册默认套餐</span>
        <span class="u-price">{{ planPrice(plan) }}</span>
        <button class="u-btn primary small" type="button"
          :disabled="orderingId === String(plan.id)" @click="buy(plan)">
          {{ orderingId === String(plan.id) ? '处理中…' : '开通 / 续费' }}
        </button>
      </article>
    </div>
    <p v-else-if="!loading && !error" class="u-empty">暂无可购买的会员套餐。</p>
    <div class="u-form" style="margin-top: 16px; max-width: 320px">
      <label for="u-member-method">支付方式</label>
      <select id="u-member-method" v-model="paymentKey" class="u-select" :disabled="!methods.length">
        <option v-if="!methods.length" value="">本站尚未配置支付方式（免费套餐可直接开通）</option>
        <option v-for="m in methods" :key="m.payment_key" :value="m.payment_key">
          {{ m.display_name || m.channel || m.payment_key }}<template v-if="m.currency">（{{ m.currency }}）</template>
        </option>
      </select>
    </div>
  </section>
</template>
