<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { asList, fmtPoints, fmtTime, isHttpUrl, newIdempotencyKey, pick, request } from './api'

const emit = defineEmits(['points-changed'])

const prices = ref([])
const specId = ref('')
const loadingPrices = ref(false)
const prompt = ref('')
const count = ref(1)
const size = ref('')
const submitting = ref(false)
const error = ref('')
const notice = ref('')
const task = ref(null)
const history = ref([])
const historyError = ref('')
let pollTimer = null
let pollAttempts = 0

const terminal = ['succeeded', 'failed', 'dead']
const statusLabel = (s) => ({
  queued: '排队中', running: '生成中', retry_wait: '等待重试', succeeded: '已完成',
  failed: '失败', dead: '失败（已终止）', unknown: '状态待核对',
}[s] || s || '未知')

async function loadPrices() {
  loadingPrices.value = true
  error.value = ''
  try {
    prices.value = asList(await request('/v1/image-prices'))
    if (prices.value.length && !prices.value.some(p => String(p.spec_id) === String(specId.value))) {
      specId.value = prices.value[0].spec_id
    }
  } catch (e) {
    error.value = `生图模型/价格加载失败：${e.message}`
  } finally {
    loadingPrices.value = false
  }
}

async function loadHistory() {
  historyError.value = ''
  try {
    history.value = asList(await request('/v1/tasks'))
      .filter(t => !t.app_code || t.app_code === 'image')
  } catch (e) {
    historyError.value = e.message
  }
}
onMounted(() => { loadPrices(); loadHistory() })
onBeforeUnmount(stopPolling)

function stopPolling() {
  if (pollTimer) clearTimeout(pollTimer)
  pollTimer = null
}

async function poll(taskNo) {
  stopPolling()
  try {
    task.value = await request(`/v1/tasks/${encodeURIComponent(taskNo)}`)
  } catch (e) {
    error.value = `任务状态查询失败：${e.message} 可稍后在下方记录中重新打开。`
    submitting.value = false
    return
  }
  if (terminal.includes(task.value.status)) {
    submitting.value = false
    if (task.value.status === 'succeeded') {
      notice.value = `生成完成，实际扣积分 ${fmtPoints(task.value.actual_points)}。`
    } else {
      error.value = '生成失败，未交付的图片不会扣积分（以积分记录为准）。'
    }
    emit('points-changed')
    loadHistory()
    return
  }
  pollAttempts += 1
  if (pollAttempts > 100) {
    submitting.value = false
    error.value = '等待超时，任务可能仍在处理中，请稍后在下方记录中查看结果，不要重复提交。'
    loadHistory()
    return
  }
  pollTimer = setTimeout(() => poll(taskNo), 3000)
}

async function submit() {
  error.value = ''
  notice.value = ''
  if (!specId.value) { error.value = '尚未选择生图模型，请先刷新模型列表。'; return }
  submitting.value = true
  pollAttempts = 0
  try {
    const params = {}
    if (size.value) params.size = size.value
    const result = await request('/v1/image-tasks', {
      method: 'POST',
      body: {
        idempotency_key: newIdempotencyKey(),
        prompt: prompt.value.trim(),
        params,
        spec_id: Number(specId.value),
        requested_count: Number(count.value),
      },
    })
    if (!result?.task_no) throw new Error('生图接口未返回任务编号，无法确认是否已受理，请先查看下方记录再决定是否重试。')
    task.value = { task_no: result.task_no, status: result.status || 'queued', progress: result.progress || 0, results: [] }
    notice.value = `任务已受理（${result.task_no}），正在生成…`
    emit('points-changed')
    poll(result.task_no)
  } catch (e) {
    submitting.value = false
    // 租户未配置对象存储时后端禁用生图（403 storage_not_configured）：
    // 给用户明确说法，不用后端原文/通用权限提示。
    error.value = e.code === 'storage_not_configured'
      ? '本站未配置对象存储，暂不能生图，请联系站点管理员'
      : e.message
  }
}

async function openTask(taskNo) {
  error.value = ''
  notice.value = ''
  pollAttempts = 0
  submitting.value = true
  await poll(taskNo)
}

const resultUrl = (r) => {
  const url = pick(r, ['url', 'image_url', 'download_url', 'object_key'])
  return isHttpUrl(url) ? url : ''
}
</script>

<template>
  <section class="u-card">
    <h2>AI 生图</h2>
    <p class="u-sub">按实际交付张数扣积分；少交付部分不扣费。</p>
    <p v-if="loadingPrices" class="u-muted" role="status">正在加载生图模型与价格…</p>
    <div v-else-if="prices.length" class="u-choices" role="radiogroup" aria-label="生图模型">
      <button v-for="p in prices" :key="p.spec_id" type="button" class="u-choice"
        :class="{ selected: String(specId) === String(p.spec_id) }"
        :aria-checked="String(specId) === String(p.spec_id)" role="radio"
        @click="specId = p.spec_id">
        <strong>{{ p.model }}</strong>
        <span>{{ p.spec_code }}</span>
        <span class="u-price">{{ fmtPoints(p.retail_points) }} 积分 / 张</span>
      </button>
    </div>
    <p v-else class="u-empty">暂无可用生图模型。</p>
    <div class="u-row" style="margin-top: 10px">
      <button class="u-btn small" type="button" :disabled="loadingPrices" @click="loadPrices">刷新模型与价格</button>
    </div>

    <form class="u-form" style="margin-top: 16px" @submit.prevent="submit">
      <label for="u-image-prompt">提示词</label>
      <textarea id="u-image-prompt" v-model="prompt" class="u-textarea" rows="3" required maxlength="4000"
        placeholder="描述你想生成的图片" />
      <div class="u-row">
        <div class="u-grow">
          <label for="u-image-count">张数</label>
          <select id="u-image-count" v-model="count" class="u-select">
            <option v-for="n in [1, 2, 3, 4]" :key="n" :value="n">{{ n }} 张</option>
          </select>
        </div>
        <div class="u-grow">
          <label for="u-image-size">尺寸（选填）</label>
          <select id="u-image-size" v-model="size" class="u-select">
            <option value="">模型默认</option>
            <option value="1024x1024">1024×1024</option>
            <option value="1024x1792">1024×1792（竖版）</option>
            <option value="1792x1024">1792×1024（横版）</option>
          </select>
        </div>
      </div>
      <p v-if="notice" class="u-notice" role="status">{{ notice }}</p>
      <p v-if="error" class="u-error" role="alert">{{ error }}</p>
      <div class="u-row">
        <button class="u-btn primary" type="submit" :disabled="submitting || !prompt.trim() || !prices.length">
          {{ submitting ? '生成中…' : '开始生成' }}
        </button>
        <span v-if="task" class="u-tag" :class="{ ok: task.status === 'succeeded', bad: ['failed', 'dead'].includes(task.status) }">
          {{ statusLabel(task.status) }}<template v-if="task.progress"> · {{ task.progress }}%</template>
        </span>
      </div>
    </form>

    <div v-if="task?.results?.length" class="u-images" style="margin-top: 18px">
      <figure v-for="r in task.results" :key="r.output_index ?? r.object_key ?? r.url">
        <img v-if="resultUrl(r)" :src="resultUrl(r)" :alt="`生成结果 ${(r.output_index ?? 0) + 1}`" loading="lazy" />
        <figcaption>
          <template v-if="resultUrl(r)"><a :href="resultUrl(r)" target="_blank" rel="noopener">打开原图</a></template>
          <template v-else>已交付（存储键：{{ r.object_key || '—' }}，接口未返回可预览地址）</template>
          <template v-if="r.transfer_status"> · {{ r.transfer_status }}</template>
        </figcaption>
      </figure>
    </div>
  </section>

  <section class="u-card">
    <h2>生图记录</h2>
    <p class="u-sub">最近的任务记录，点击可查看结果。</p>
    <p v-if="historyError" class="u-error" role="alert">记录加载失败：{{ historyError }}
      <button class="u-link-btn" type="button" @click="loadHistory">重试</button></p>
    <div v-else-if="history.length" class="u-list">
      <div v-for="t in history" :key="t.task_no" class="u-list-row">
        <div class="u-main-cell">{{ t.task_no }}<small>{{ fmtTime(t.created_at) }}</small></div>
        <span class="u-tag" :class="{ ok: t.status === 'succeeded', bad: ['failed', 'dead'].includes(t.status) }">{{ statusLabel(t.status) }}</span>
        <button class="u-btn small" type="button" :disabled="submitting" @click="openTask(t.task_no)">查看</button>
      </div>
    </div>
    <p v-else class="u-empty">暂无生图记录。</p>
  </section>
</template>
