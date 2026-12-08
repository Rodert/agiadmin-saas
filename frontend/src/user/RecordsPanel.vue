<script setup>
import { onMounted, ref } from 'vue'
import { asList, fmtPoints, fmtTime, request } from './api'

const balance = ref(null)
const ledger = ref([])
const nextBeforeId = ref('')
const tasks = ref([])
const orders = ref([])
const loading = ref(false)
const loadingMore = ref(false)
const error = ref('')

const delta = (row) => row.available_delta ?? row.delta ?? row.points ?? ''
const deltaClass = (row) => {
  const value = Number(delta(row))
  return Number.isNaN(value) || value === 0 ? '' : value > 0 ? 'plus' : 'minus'
}
const entryLabel = (row) => row.reason || row.entry_type || row.source_type || '积分变动'
const statusLabel = (s) => ({
  queued: '排队中', running: '处理中', retry_wait: '等待重试', succeeded: '已完成',
  failed: '失败', dead: '失败（已终止）', unknown: '待核对',
}[s] || s || '未知')

async function load() {
  loading.value = true
  error.value = ''
  const results = await Promise.allSettled([
    request('/v1/points'),
    request('/v1/points/ledger'),
    request('/v1/tasks'),
    request('/v1/orders'),
  ])
  const failures = []
  if (results[0].status === 'fulfilled') balance.value = results[0].value
  else failures.push(`积分余额：${results[0].reason.message}`)
  if (results[1].status === 'fulfilled') {
    ledger.value = asList(results[1].value)
    nextBeforeId.value = results[1].value?.next_before_id || ''
  } else failures.push(`积分记录：${results[1].reason.message}`)
  if (results[2].status === 'fulfilled') tasks.value = asList(results[2].value)
  else failures.push(`消费/任务记录：${results[2].reason.message}`)
  if (results[3].status === 'fulfilled') orders.value = asList(results[3].value)
  else failures.push(`订单记录：${results[3].reason.message}`)
  if (failures.length) error.value = failures.join('；')
  loading.value = false
}

async function loadMore() {
  if (!nextBeforeId.value) return
  loadingMore.value = true
  try {
    const page = await request(`/v1/points/ledger?before_id=${encodeURIComponent(nextBeforeId.value)}`)
    ledger.value.push(...asList(page))
    nextBeforeId.value = page?.next_before_id || ''
  } catch (e) {
    error.value = `加载更多失败：${e.message}`
  } finally {
    loadingMore.value = false
  }
}
onMounted(load)
</script>

<template>
  <section>
    <div class="u-metrics">
      <article class="u-metric"><span>可用积分</span><strong>{{ fmtPoints(balance?.available_points) }}</strong></article>
      <article class="u-metric"><span>冻结积分</span><strong>{{ fmtPoints(balance?.frozen_points) }}</strong></article>
    </div>
  </section>

  <section class="u-card">
    <h2>积分与消费记录</h2>
    <p class="u-sub">充值、兑换、对话与生图扣费都会记在这里。</p>
    <p v-if="error" class="u-error" role="alert">{{ error }}
      <button class="u-link-btn" type="button" @click="load">重试</button></p>
    <p v-if="loading" class="u-muted" role="status">正在加载…</p>
    <div v-else-if="ledger.length" class="u-list">
      <div v-for="row in ledger" :key="row.id" class="u-list-row">
        <div class="u-main-cell">
          {{ entryLabel(row) }}
          <small>{{ fmtTime(row.created_at) }}<template v-if="row.source_no"> · {{ row.source_no }}</template>
            <template v-if="row.available_after !== undefined"> · 余额 {{ fmtPoints(row.available_after) }}</template></small>
        </div>
        <span class="u-amount" :class="deltaClass(row)">
          {{ Number(delta(row)) > 0 ? '+' : '' }}{{ fmtPoints(delta(row)) }}
        </span>
      </div>
    </div>
    <p v-else-if="!error" class="u-empty">暂无积分记录。</p>
    <div v-if="nextBeforeId" class="u-row" style="margin-top: 14px">
      <button class="u-btn small" type="button" :disabled="loadingMore" @click="loadMore">
        {{ loadingMore ? '加载中…' : '加载更多' }}
      </button>
    </div>
  </section>

  <section class="u-card">
    <h2>任务记录</h2>
    <p class="u-sub">对话、生图与 API 调用的任务状态。</p>
    <div v-if="tasks.length" class="u-list">
      <div v-for="t in tasks" :key="t.task_no" class="u-list-row">
        <div class="u-main-cell">
          {{ t.app_code === 'image' ? '生图' : t.app_code === 'chat' ? '对话' : t.app_code || '任务' }} · {{ t.task_no }}
          <small>{{ fmtTime(t.created_at) }}</small>
        </div>
        <span class="u-tag" :class="{ ok: t.status === 'succeeded', bad: ['failed', 'dead'].includes(t.status) }">
          {{ statusLabel(t.status) }}
        </span>
      </div>
    </div>
    <p v-else-if="!loading && !error" class="u-empty">暂无任务记录。</p>
  </section>

  <section class="u-card">
    <h2>订单记录</h2>
    <p class="u-sub">充值与会员订单。</p>
    <div v-if="orders.length" class="u-list">
      <div v-for="o in orders" :key="o.order_no" class="u-list-row">
        <div class="u-main-cell">
          {{ o.order_type === 'membership' ? '会员' : '充值' }} · {{ o.order_no }}
          <small>{{ fmtTime(o.created_at) }}</small>
        </div>
        <span class="u-tag" :class="{ ok: o.state === 'paid' }">{{ o.state === 'paid' ? '已支付' : o.state || '未知' }}</span>
        <span class="u-amount">¥{{ isNaN(Number(o.amount_minor)) ? '—' : (Number(o.amount_minor) / 100).toFixed(2) }}</span>
      </div>
    </div>
    <p v-else-if="!loading && !error" class="u-empty">暂无订单记录。</p>
  </section>
</template>
