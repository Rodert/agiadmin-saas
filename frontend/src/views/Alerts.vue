<script setup>
import HelpTip from '../components/HelpTip.vue'
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElInput } from 'element-plus'
import { management } from '../admin'
import CrudTable from '../components/CrudTable.vue'

// 告警监控（平台后台）: service health, host CPU/memory/disk, task
// backlog + 24h trend, channel failure rates vs threshold.
// GET /v1/admin/alerts/overview?failure_rate_threshold=&min_samples=
const data = ref(null)
const loading = ref(true)
const error = ref('')
const thresholdPct = ref('20')
const minSamples = ref('10')

const serviceLabel = { api: 'API', worker: 'Worker', mysql: 'MySQL', redis: 'Redis' }
const statusLabel = { ok: '正常', warn: '异常', down: '不可用', unknown: '未知' }
const taskStatusLabel = {
  queued: '排队中', running: '运行中', retry_wait: '等待重试', success: '成功',
  partial_success: '部分成功', failed: '失败', dead: '死信', unknown: '待核对',
}
const services = computed(() => (data.value?.services || []).map(s => ({
  ...s,
  nameLabel: serviceLabel[s.name] || s.name,
  statusLabel: statusLabel[s.status] || s.status,
  latency: s.latency_ms ? s.latency_ms + ' ms' : '—',
})))
const pct = (v) => v == null ? '—' : v.toFixed(1) + '%'
const gib = (bytes) => bytes ? (bytes / 1073741824).toFixed(1) + ' GiB' : '—'
const hostRows = computed(() => {
  const h = data.value?.host
  if (!h) return []
  return [
    { item: 'CPU', value: pct(h.cpu_percent), detail: h.cpu_cores + ' 核' + (h.load1 != null ? `，负载 ${h.load1}/${h.load5}/${h.load15}` : '') },
    { item: '内存', value: pct(h.mem_percent), detail: gib(h.mem_used_bytes) + ' / ' + gib(h.mem_total_bytes) },
    { item: '磁盘（' + h.disk_path + '）', value: pct(h.disk_percent), detail: gib(h.disk_used_bytes) + ' / ' + gib(h.disk_total_bytes) },
  ]
})
const taskRows = computed(() => (data.value?.tasks.by_status || []).map(r => ({
  status: taskStatusLabel[r.status] || r.status, count: r.count,
})))
const trend = computed(() => data.value?.tasks.trend_24h || [])
const trendMax = computed(() => Math.max(1, ...trend.value.map(p => p.created)))
const hourLabel = (iso) => new Date(iso).getHours() + ':00'
const channelRows = computed(() => (data.value?.channels || []).map(c => ({
  ...c,
  nameLabel: c.name ? `${c.name}（${c.code}）` : c.code,
  rateLabel: (c.failure_rate * 100).toFixed(1) + '%',
  alertLabel: c.alert ? '告警' : '—',
})))

async function load() {
  loading.value = true
  error.value = ''
  const params = new URLSearchParams()
  const pctValue = Number(thresholdPct.value)
  if (pctValue > 0 && pctValue <= 100) params.set('failure_rate_threshold', String(pctValue / 100))
  if (/^[1-9]\d*$/.test(minSamples.value)) params.set('min_samples', minSamples.value)
  try { data.value = await management('alerts/overview?' + params) }
  catch (e) { error.value = e.message }
  finally { loading.value = false }
}
onMounted(load)
</script>
<template>
  <p v-if="error" role="alert" class="error">{{ error }} <ElButton @click="load">重试</ElButton></p>
  <p v-else-if="loading && !data" role="status">正在读取告警监控…</p>
  <template v-if="data">
    <section class="panel">
      <div class="panel-head">
        <h2>服务健康</h2>
        <span class="muted">{{ new Date(data.generated_at).toLocaleString() }}</span>
        <ElButton :loading="loading" @click="load">刷新</ElButton>
      </div>
      <div class="metrics">
        <article v-for="s in services" :key="s.name" class="metric">
          <span>{{ s.nameLabel }}</span>
          <strong>{{ s.statusLabel }}</strong>
          <p class="muted">{{ s.detail }}<template v-if="s.latency !== '—'">（{{ s.latency }}）</template></p>
        </article>
      </div>
      <p v-if="!data.alerts.length" class="success">当前无告警。</p>
      <ul v-else class="alert-list">
        <li v-for="a in data.alerts" :key="a.code + a.message">
          <span class="tag" :class="a.level === 'critical' ? 'tag-danger' : 'tag-pending'">{{ a.level === 'critical' ? '严重' : '警告' }}</span>
          {{ a.message }}
        </li>
      </ul>
    </section>

    <section class="panel">
      <div class="panel-head"><h2>服务器资源</h2></div>
      <CrudTable :rows="hostRows" row-key="item"
        :columns="[{ prop: 'item', label: '资源' }, { prop: 'value', label: '使用率' }, { prop: 'detail', label: '详情' }]" />
    </section>

    <section class="panel">
      <div class="panel-head">
        <h2>任务积压</h2>
        <span class="muted">积压 {{ data.tasks.backlog }} · 死信 {{ data.tasks.dead }} · 待核对 {{ data.tasks.unknown }}
          · 活跃租约 {{ data.tasks.running_leases }} · 到期积压 {{ data.tasks.due_pending }}</span>
      </div>
      <CrudTable :rows="taskRows" row-key="status" empty-text="暂无任务"
        :columns="[{ prop: 'status', label: '状态' }, { prop: 'count', label: '数量' }]" />
      <h3>近 24 小时趋势（按创建小时）</h3>
      <div class="trend" role="img" aria-label="近24小时任务创建量柱状图">
        <div v-for="p in trend" :key="p.hour" class="trend-col"
          :title="`${hourLabel(p.hour)} 创建 ${p.created}，成功 ${p.succeeded}，失败 ${p.failed}`">
          <div class="trend-bar" :style="{ height: Math.max(2, p.created / trendMax * 100) + '%' }"></div>
          <span>{{ hourLabel(p.hour) }}</span>
        </div>
      </div>
    </section>

    <section class="panel">
      <div class="panel-head"><h2>渠道失败率（近 24 小时）</h2></div>
      <form class="threshold-form" @submit.prevent="load">
        <label>失败率阈值 %<HelpTip text-key="alerts.threshold" /> <ElInput v-model="thresholdPct" inputmode="decimal" /></label>
        <label>最少样本<HelpTip text-key="alerts.minSample" /> <ElInput v-model="minSamples" inputmode="numeric" /></label>
        <ElButton native-type="submit" type="primary" :loading="loading">应用</ElButton>
      </form>
      <CrudTable :rows="channelRows" row-key="channel_id" empty-text="暂无渠道"
        :columns="[
          { prop: 'nameLabel', label: '渠道' }, { prop: 'status', label: '状态' },
          { prop: 'finished_24h', label: '完成调用' }, { prop: 'failed_24h', label: '失败' },
          { prop: 'rateLabel', label: '失败率' }, { prop: 'unhealthy_specs', label: '不健康规格' },
          { prop: 'alertLabel', label: '告警' },
        ]" />
    </section>
  </template>
</template>
<style scoped>
.panel + .panel { margin-top: 24px; }
.alert-list { margin: 0; padding-left: 18px; line-height: 2; }
.threshold-form { display: flex; gap: 12px; align-items: end; flex-wrap: wrap; margin-bottom: 16px; }
.threshold-form label { display: grid; gap: 6px; font-size: 14px; }
.threshold-form .el-input { width: 130px; }
.trend { display: flex; align-items: end; gap: 3px; height: 140px; margin-top: 12px; }
.trend-col { flex: 1; display: flex; flex-direction: column; align-items: center; justify-content: end; height: 100%; min-width: 0; }
.trend-bar { width: 100%; max-width: 26px; background: #12644e; border-radius: 3px 3px 0 0; }
.trend-col span { font-size: 10px; color: #586b65; margin-top: 4px; transform: rotate(-45deg); white-space: nowrap; }
</style>
