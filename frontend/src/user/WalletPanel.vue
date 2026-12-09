<script setup>
import { onMounted, ref } from 'vue'
import { asList, fmtPoints, isHttpUrl, pick, request } from './api'

const emit = defineEmits(['points-changed'])

const packages = ref([])
const packageId = ref('')
const methods = ref([])
const paymentKey = ref('')
const loading = ref(false)
const ordering = ref(false)
const order = ref(null)
const checking = ref(false)
const redeemCode = ref('')
const redeeming = ref(false)
const error = ref('')
const notice = ref('')

const fmtMinor = (v) => (v === undefined || v === null || v === '' || isNaN(Number(v))
  ? '—' : (Number(v) / 100).toFixed(2))
const packageName = (p) => pick(p, ['name', 'package_code'], `套餐 ${p.id}`)
const orderNo = (o) => pick(o, ['order_no', 'no', 'id'])
const orderState = (o) => pick(o, ['state', 'status'], 'pending')
const payUrl = (o) => { const url = pick(o, ['checkout_url', 'pay_url', 'payment_url']); return isHttpUrl(url) ? url : '' }
const qrUrl = (o) => { const url = pick(o, ['qr_code_url', 'qr_url', 'qrcode_url']); return isHttpUrl(url) ? url : '' }
const isPaid = (o) => ['paid', 'succeeded', 'success', 'completed', 'fulfilled'].includes(String(orderState(o)).toLowerCase())
const selectedMethod = () => methods.value.find(m => m.payment_key === paymentKey.value)

async function load() {
  loading.value = true
  error.value = ''
  const results = await Promise.allSettled([
    request('/v1/recharge/packages'),
    request('/v1/payment/methods'),
  ])
  const failures = []
  if (results[0].status === 'fulfilled') {
    packages.value = asList(results[0].value)
    if (packages.value.length && !packages.value.some(p => String(p.id) === String(packageId.value))) {
      packageId.value = packages.value[0].id
    }
  } else failures.push(`充值套餐：${results[0].reason.message}`)
  if (results[1].status === 'fulfilled') {
    methods.value = asList(results[1].value)
    if (methods.value.length && !methods.value.some(m => m.payment_key === paymentKey.value)) {
      paymentKey.value = methods.value[0].payment_key
    }
  } else failures.push(`支付方式：${results[1].reason.message}`)
  if (failures.length) error.value = failures.join('；')
  loading.value = false
}
onMounted(load)

async function createOrder() {
  error.value = ''
  notice.value = ''
  if (!packageId.value) { error.value = '尚未选择充值套餐。'; return }
  ordering.value = true
  order.value = null
  try {
    const body = { package_id: Number(packageId.value) }
    if (paymentKey.value) {
      body.payment_key = paymentKey.value
      body.currency = selectedMethod()?.currency || 'CNY'
    }
    const result = await request('/v1/recharge/orders', { method: 'POST', body })
    order.value = result
    if (isPaid(result)) {
      notice.value = '订单已支付，积分已到账（以积分记录为准）。'
      emit('points-changed')
    } else if (payUrl(result) || qrUrl(result)) {
      notice.value = '订单已创建，请完成支付后点击“查询支付结果”。'
    } else {
      error.value = `订单已创建（${orderNo(result) || '无订单号'}），但未返回支付链接：本站可能尚未配置支付方式，请联系站点客服。`
    }
  } catch (e) {
    error.value = e.message
  } finally {
    ordering.value = false
  }
}

async function checkOrder() {
  const no = orderNo(order.value)
  if (!no) return
  checking.value = true
  error.value = ''
  try {
    const orders = asList(await request('/v1/orders'))
    const found = orders.find(o => String(o.order_no) === String(no))
    if (!found) {
      error.value = '订单列表中未找到该订单，请稍后再查询或联系客服并提供订单号。'
      return
    }
    order.value = { ...order.value, ...found }
    if (isPaid(found)) {
      notice.value = '支付成功，积分已到账（以积分记录为准）。'
      emit('points-changed')
    } else {
      notice.value = `订单状态：${orderState(found)}，尚未确认到账。如已付款请稍后再查询。`
    }
  } catch (e) {
    error.value = `查询支付结果失败：${e.message}`
  } finally {
    checking.value = false
  }
}

async function redeem() {
  error.value = ''
  notice.value = ''
  redeeming.value = true
  try {
    await request('/v1/redemption/redeem', { method: 'POST', body: { code: redeemCode.value.trim() } })
    notice.value = '兑换成功，积分已到账（以积分记录为准）。'
    redeemCode.value = ''
    emit('points-changed')
  } catch (e) {
    error.value = `兑换失败：${e.message}`
  } finally {
    redeeming.value = false
  }
}
</script>

<template>
  <section class="u-card">
    <h2>充值积分</h2>
    <p class="u-sub">付款直接进入本站商户账户；1 货币单位 = 100 积分，套餐价格由本站设置。</p>
    <p v-if="loading" class="u-muted" role="status">正在加载充值套餐…</p>
    <div v-else-if="packages.length" class="u-choices" role="radiogroup" aria-label="充值套餐">
      <button v-for="p in packages" :key="p.id" type="button" class="u-choice"
        :class="{ selected: String(packageId) === String(p.id) }"
        role="radio" :aria-checked="String(packageId) === String(p.id)"
        @click="packageId = p.id">
        <strong>{{ packageName(p) }}</strong>
        <span>{{ fmtPoints(p.grant_points) }} 积分</span>
        <span class="u-price">¥{{ fmtMinor(p.price_minor) }}</span>
      </button>
    </div>
    <p v-else class="u-empty">暂无可购买的充值套餐，可使用下方兑换码，或联系站点客服。</p>

    <form class="u-form" style="margin-top: 16px" @submit.prevent="createOrder">
      <label for="u-pay-method">支付方式</label>
      <select id="u-pay-method" v-model="paymentKey" class="u-select" :disabled="!methods.length">
        <option v-if="!methods.length" value="">本站尚未配置支付方式</option>
        <option v-for="m in methods" :key="m.payment_key" :value="m.payment_key">
          {{ m.display_name || m.channel || m.payment_key }}<template v-if="m.currency">（{{ m.currency }}）</template>
        </option>
      </select>
      <div class="u-row">
        <button class="u-btn primary" type="submit" :disabled="ordering || !packages.length">
          {{ ordering ? '创建订单中…' : '创建支付订单' }}
        </button>
        <button class="u-btn small" type="button" :disabled="loading" @click="load">刷新套餐</button>
      </div>
    </form>

    <div v-if="order" style="margin-top: 18px; display: grid; gap: 12px; justify-items: start">
      <p class="u-muted" style="margin: 0">订单号：{{ orderNo(order) || '接口未返回' }} · 状态：{{ orderState(order) }}</p>
      <img v-if="qrUrl(order)" class="u-qr" :src="qrUrl(order)" alt="支付二维码" />
      <div class="u-row">
        <a v-if="payUrl(order)" class="u-btn primary" :href="payUrl(order)" target="_blank" rel="noopener"
          style="text-decoration: none; display: inline-flex; align-items: center">前往支付</a>
        <button v-if="orderNo(order) && !isPaid(order)" class="u-btn" type="button" :disabled="checking" @click="checkOrder">
          {{ checking ? '查询中…' : '查询支付结果' }}
        </button>
      </div>
    </div>
    <p v-if="notice" class="u-notice" role="status">{{ notice }}</p>
    <p v-if="error" class="u-error" role="alert">{{ error }}</p>
  </section>

  <section class="u-card">
    <h2>兑换码</h2>
    <p class="u-sub">兑换码仅限本站使用，兑换后积分立即到账。</p>
    <form class="u-form" @submit.prevent="redeem">
      <label for="u-redeem-code">兑换码</label>
      <div class="u-row">
        <input id="u-redeem-code" v-model="redeemCode" class="u-input u-grow" required maxlength="128"
          placeholder="请输入兑换码" autocomplete="off" />
        <button class="u-btn primary" type="submit" :disabled="redeeming || !redeemCode.trim()">
          {{ redeeming ? '兑换中…' : '立即兑换' }}
        </button>
      </div>
    </form>
  </section>
</template>
