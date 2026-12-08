<script setup>
import { computed, onMounted, ref } from 'vue'
import { asList, copyText, pick, request, sitePrefix } from './api'

const props = defineProps({ siteName: { type: String, default: '' } })

const info = ref(null)
const loading = ref(false)
const error = ref('')
const notice = ref('')
const submitted = ref([])
const withdraw = ref({ amount: '', method: 'alipay', account: '' })
const withdrawing = ref(false)

// Commission amounts are minor units (cents) from /v1/distribution.
const fmtMinor = (v) => (v === undefined || v === null || v === '' || isNaN(Number(v))
  ? '—' : (Number(v) / 100).toFixed(2))
const inviteCode = computed(() => pick(info.value, ['invite_code', 'code']))
const inviteUrl = computed(() => {
  const url = pick(info.value, ['invite_url', 'url', 'link'])
  if (url) return url.startsWith('/') ? location.origin + url : url
  if (inviteCode.value) return `${location.origin}${sitePrefix}/?invite=${encodeURIComponent(inviteCode.value)}`
  return ''
})
const posterUrl = computed(() => pick(info.value, ['poster_url', 'poster']))

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await request('/v1/distribution')
    info.value = Array.isArray(data) ? (data[0] || null) : data
    if (!info.value) error.value = '接口未返回邀请/佣金信息，该功能可能尚未开通。'
  } catch (e) {
    error.value = `邀请与佣金信息加载失败：${e.message}`
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function copy(text, label) {
  notice.value = await copyText(text) ? `${label}已复制。` : `复制失败，请手动选中${label}复制。`
}

// Local poster (brand + invite link/code as text). If the backend returns a
// poster_url with a QR code, that image is shown/downloaded instead.
function downloadPoster() {
  const canvas = document.createElement('canvas')
  canvas.width = 720
  canvas.height = 1080
  const ctx = canvas.getContext('2d')
  const brand = getComputedStyle(document.querySelector('.uapp')).getPropertyValue('--u-brand').trim() || '#12644e'
  ctx.fillStyle = brand
  ctx.fillRect(0, 0, 720, 1080)
  ctx.fillStyle = '#fff'
  ctx.textAlign = 'center'
  ctx.font = 'bold 56px sans-serif'
  ctx.fillText(props.siteName || 'AI 助手', 360, 220, 640)
  ctx.font = '34px sans-serif'
  ctx.fillText('AI 对话 · AI 生图', 360, 300)
  ctx.font = '30px sans-serif'
  ctx.fillText('通过我的邀请链接注册', 360, 460)
  if (inviteCode.value) {
    ctx.font = 'bold 44px monospace'
    ctx.fillText(`邀请码 ${inviteCode.value}`, 360, 560, 640)
  }
  ctx.font = '24px monospace'
  const link = inviteUrl.value
  for (let i = 0, y = 660; i < link.length; i += 38, y += 36) {
    ctx.fillText(link.slice(i, i + 38), 360, y, 640)
  }
  canvas.toBlob((blob) => {
    if (!blob) { error.value = '海报生成失败，请改用复制邀请链接分享。'; return }
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = 'invite-poster.png'
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 5000)
    notice.value = '海报已生成并开始下载。'
  }, 'image/png')
}

async function submitWithdraw() {
  error.value = ''
  notice.value = ''
  const amountMinor = Math.round(Number(withdraw.value.amount) * 100)
  if (!amountMinor || amountMinor <= 0) { error.value = '提现金额不合法。'; return }
  withdrawing.value = true
  try {
    const result = await request('/v1/distribution/withdrawals', {
      method: 'POST',
      body: {
        amount_minor: amountMinor,
        method: withdraw.value.method,
        account_ref: withdraw.value.account.trim(),
      },
    })
    submitted.value.unshift({
      withdraw_no: result?.withdraw_no || '接口未返回单号',
      state: result?.state || result?.status || 'pending',
      amount: withdraw.value.amount,
      method: withdraw.value.method,
    })
    notice.value = '提现申请已提交，需人工审核后打款；可提现余额已相应冻结。'
    withdraw.value = { amount: '', method: withdraw.value.method, account: '' }
    load()
  } catch (e) {
    error.value = `提现申请失败：${e.message}`
  } finally {
    withdrawing.value = false
  }
}

const stateLabel = (s) => ({
  pending: '待审核', approved: '已通过', paid: '已打款', rejected: '已驳回',
}[s] || s || '未知')
</script>

<template>
  <p v-if="error" class="u-error" role="alert">{{ error }}
    <button class="u-link-btn" type="button" @click="load">重试</button></p>
  <p v-if="notice" class="u-notice" role="status">{{ notice }}</p>
  <p v-if="loading" class="u-muted" role="status">正在加载邀请与佣金信息…</p>

  <div class="u-grid">
    <section class="u-card">
      <h2>邀请好友</h2>
      <p class="u-sub">好友通过你的链接注册并付费后，你可获得佣金（最多两级分销）。</p>
      <template v-if="inviteUrl">
        <div class="u-form">
          <label for="u-invite-url">邀请链接</label>
          <div class="u-row">
            <input id="u-invite-url" class="u-input u-grow" readonly :value="inviteUrl" @focus="$event.target.select()" />
            <button class="u-btn primary" type="button" @click="copy(inviteUrl, '邀请链接')">复制链接</button>
          </div>
          <template v-if="inviteCode">
            <label for="u-invite-code">邀请码</label>
            <div class="u-row">
              <input id="u-invite-code" class="u-input u-grow" readonly :value="inviteCode" @focus="$event.target.select()" />
              <button class="u-btn" type="button" @click="copy(inviteCode, '邀请码')">复制邀请码</button>
            </div>
          </template>
        </div>
      </template>
      <p v-else-if="!loading" class="u-empty">接口未返回邀请链接，该功能可能尚未开通。</p>
    </section>

    <section class="u-card">
      <h2>邀请海报</h2>
      <p class="u-sub">{{ posterUrl ? '本站提供的推广海报。' : '本地生成的海报（含邀请链接与邀请码文字）。' }}</p>
      <div class="u-poster">
        <img v-if="posterUrl" :src="posterUrl" alt="邀请海报" />
        <template v-else>
          <h3>{{ props.siteName || 'AI 助手' }}</h3>
          <div>AI 对话 · AI 生图</div>
          <div v-if="inviteCode">邀请码 {{ inviteCode }}</div>
          <div class="u-poster-link">{{ inviteUrl || '邀请链接加载后显示' }}</div>
        </template>
      </div>
      <div class="u-row" style="margin-top: 14px">
        <a v-if="posterUrl" class="u-btn primary" :href="posterUrl" download target="_blank" rel="noopener"
          style="text-decoration: none; display: inline-flex; align-items: center">下载海报</a>
        <button v-else class="u-btn primary" type="button" :disabled="!inviteUrl" @click="downloadPoster">下载海报图片</button>
      </div>
    </section>
  </div>

  <section>
    <div class="u-metrics">
      <article class="u-metric"><span>可提现佣金（元）</span><strong>{{ fmtMinor(info?.available) }}</strong></article>
      <article class="u-metric"><span>结算中（元）</span><strong>{{ fmtMinor(info?.pending) }}</strong></article>
      <article class="u-metric"><span>提现冻结（元）</span><strong>{{ fmtMinor(info?.frozen) }}</strong></article>
      <article class="u-metric"><span>已提现（元）</span><strong>{{ fmtMinor(info?.withdrawn) }}</strong></article>
    </div>
  </section>

  <div class="u-grid">
    <section class="u-card">
      <h2>佣金提现</h2>
      <p class="u-sub">提交后需人工审核，打款到你填写的账户；审核前金额冻结。</p>
      <form class="u-form" @submit.prevent="submitWithdraw">
        <label for="u-withdraw-amount">提现金额（元）</label>
        <input id="u-withdraw-amount" v-model="withdraw.amount" class="u-input" required
          inputmode="decimal" pattern="[0-9]+(\.[0-9]{1,2})?" placeholder="例如 50.00" />
        <label for="u-withdraw-method">收款方式</label>
        <select id="u-withdraw-method" v-model="withdraw.method" class="u-select">
          <option value="alipay">支付宝</option>
          <option value="wechat">微信</option>
          <option value="bank">银行卡</option>
        </select>
        <label for="u-withdraw-account">收款账号</label>
        <input id="u-withdraw-account" v-model="withdraw.account" class="u-input" required maxlength="128"
          placeholder="支付宝/微信账号或银行卡号" autocomplete="off" />
        <button class="u-btn primary" type="submit" :disabled="withdrawing">
          {{ withdrawing ? '提交中…' : '申请提现' }}
        </button>
      </form>
    </section>

    <section class="u-card">
      <h2>本次提交的提现</h2>
      <p class="u-sub">佣金按好友实际付款金额计算，结算期满后转入可提现。</p>
      <div v-if="submitted.length" class="u-list">
        <div v-for="(row, i) in submitted" :key="i" class="u-list-row">
          <div class="u-main-cell">
            {{ row.withdraw_no }}
            <small>{{ row.method }} · ¥{{ row.amount }}</small>
          </div>
          <span class="u-tag">{{ stateLabel(row.state) }}</span>
        </div>
      </div>
      <p v-else class="u-empty">本次打开页面后尚未提交提现申请。</p>
    </section>
  </div>
</template>
