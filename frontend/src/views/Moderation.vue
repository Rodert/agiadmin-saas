<script setup>
import HelpTip from '../components/HelpTip.vue'
import { onMounted, ref } from 'vue'
import { ElButton, ElInput } from 'element-plus'
import { asList, management } from '../admin'
import TenantSelect from '../components/TenantSelect.vue'
import PageSizeSelect from '../components/PageSizeSelect.vue'

// 内容审核（平台后台）：词典增删启停 + 拦截日志。对话与生图入口在
// 冻结/扣费前按启用词典拦截，命中记日志（不存完整提示词）。
const words = ref([])
const wordsTotal = ref(0)
const wordsPage = ref(1)
const wordsPageSize = ref(20)
const logs = ref([])
const logsTotal = ref(0)
const logsPage = ref(1)
const logsPageSize = ref(20)
const loading = ref(true)
const error = ref('')
const message = ref('')
const busy = ref(false)
const newWord = ref('')
const newCategory = ref('')
const wordFilter = ref({ q: '', status: '' })
const logFilter = ref({ tenantId: '', scene: '', word: '' })

const sceneLabel = (s) => ({ chat: '对话', image: '生图' })[s] || s || '—'
const timeLabel = (raw) => raw ? new Date(raw).toLocaleString() : '—'
const tenantLabel = (row) => row.tenant_name ? `${row.tenant_name}（${row.tenant_sn}）` : (row.tenant_id || '—')

async function loadWords() {
  const params = new URLSearchParams({ page: String(wordsPage.value), page_size: String(wordsPageSize.value) })
  if (wordFilter.value.q.trim()) params.set('q', wordFilter.value.q.trim())
  if (wordFilter.value.status) params.set('status', wordFilter.value.status)
  const data = await management('moderation/words?' + params)
  words.value = asList(data)
  wordsTotal.value = data?.total ?? words.value.length
}
async function loadLogs() {
  const params = new URLSearchParams({ page: String(logsPage.value), page_size: String(logsPageSize.value) })
  if (logFilter.value.tenantId) params.set('tenant_id', logFilter.value.tenantId)
  if (logFilter.value.scene) params.set('scene', logFilter.value.scene)
  if (logFilter.value.word.trim()) params.set('word', logFilter.value.word.trim())
  const data = await management('moderation/logs?' + params)
  logs.value = asList(data)
  logsTotal.value = data?.total ?? logs.value.length
}
async function load() {
  loading.value = true
  error.value = ''
  try { await Promise.all([loadWords(), loadLogs()]) }
  catch (e) { error.value = e.message }
  finally { loading.value = false }
}
function searchWords() { wordsPage.value = 1; load() }
function searchLogs() { logsPage.value = 1; load() }

async function addWord() {
  if (!newWord.value.trim()) { message.value = '请填写违规词。'; return }
  busy.value = true
  message.value = ''
  try {
    await management('moderation/words', 'POST', { word: newWord.value.trim(), category: newCategory.value.trim() })
    newWord.value = ''
    newCategory.value = ''
    message.value = '违规词已添加并启用。'
    searchWords()
  } catch (e) { message.value = e.message }
  finally { busy.value = false }
}
async function toggleWord(row) {
  busy.value = true
  message.value = ''
  try {
    await management(`moderation/words/${row.id}/status`, 'PUT',
      { status: row.status === 'active' ? 'disabled' : 'active' })
    await loadWords()
  } catch (e) { message.value = e.message }
  finally { busy.value = false }
}
async function deleteWord(row) {
  busy.value = true
  message.value = ''
  try {
    await management(`moderation/words/${row.id}`, 'DELETE', {})
    message.value = '违规词已删除。'
    await loadWords()
  } catch (e) { message.value = e.message }
  finally { busy.value = false }
}
onMounted(load)
</script>
<template>
  <section class="panel">
    <h2>内容审核</h2>
    <p class="muted">对话与生图在冻结/扣费前按启用词典拦截，命中直接拒绝、不生成不扣费，并记入下方拦截日志。</p>

    <h3>违规词典</h3>
    <div class="form-grid">
      <label>违规词<HelpTip text-key="moderation.word" /><ElInput v-model="newWord" maxlength="120" placeholder="如：赌博网站" /></label>
      <label>分类（可选）<HelpTip text-key="moderation.category" /><ElInput v-model="newCategory" maxlength="32" placeholder="如：赌博" /></label>
    </div>
    <div class="actions">
      <ElButton type="primary" :loading="busy" @click="addWord">添加并启用</ElButton>
    </div>
    <form class="filters" @submit.prevent="searchWords">
      <label>搜索词<HelpTip text-key="moderation.search" /><ElInput v-model="wordFilter.q" placeholder="词条包含" /></label>
      <label>状态<HelpTip text-key="moderation.status" />
        <select v-model="wordFilter.status" class="field-select">
          <option value="">全部状态<HelpTip text-key="moderation.status" /></option><option value="active">启用</option><option value="disabled">停用</option>
        </select></label>
      <span class="filter-actions"><ElButton type="primary" native-type="submit" :loading="loading">查询</ElButton></span>
    </form>
    <p v-if="message" role="status">{{ message }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-else-if="loading" role="status">正在加载…</p>
    <div v-else class="table-wrap">
      <table class="simple-table">
        <thead><tr><th>违规词</th><th>分类</th><th>状态</th><th>更新时间</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="row in words" :key="row.id">
            <td>{{ row.word }}</td>
            <td>{{ row.category }}</td>
            <td><span class="tag" :class="{ 'tag-disabled': row.status !== 'active' }">{{ row.status === 'active' ? '启用' : '停用' }}</span></td>
            <td class="nowrap">{{ timeLabel(row.updated_at) }}</td>
            <td class="nowrap">
              <ElButton link :loading="busy" @click="toggleWord(row)">{{ row.status === 'active' ? '停用' : '启用' }}</ElButton>
              <ElButton link :loading="busy" @click="deleteWord(row)">删除</ElButton>
            </td>
          </tr>
          <tr v-if="!words.length"><td colspan="5" class="muted">暂无词条。</td></tr>
        </tbody>
      </table>
    </div>
    <div class="pagination">
      <span>共 {{ wordsTotal }} 条 · 第 {{ wordsPage }} 页</span>
      <PageSizeSelect v-model="wordsPageSize" :disabled="loading" @change="wordsPage = 1; loadWords()" />
      <ElButton :disabled="loading || wordsPage <= 1" @click="wordsPage--; loadWords()">上一页</ElButton>
      <ElButton :disabled="loading || wordsPage * wordsPageSize >= wordsTotal" @click="wordsPage++; loadWords()">下一页</ElButton>
    </div>

    <h3>拦截日志</h3>
    <form class="filters" @submit.prevent="searchLogs">
      <label>租户<HelpTip text-key="moderation.tenant" /><TenantSelect v-model="logFilter.tenantId" placeholder="全部租户" /></label>
      <label>场景<HelpTip text-key="moderation.scene" />
        <select v-model="logFilter.scene" class="field-select">
          <option value="">全部场景<HelpTip text-key="moderation.scene" /></option><option value="chat">对话</option><option value="image">生图</option>
        </select></label>
      <label>命中词<HelpTip text-key="moderation.hit" /><ElInput v-model="logFilter.word" placeholder="命中词包含" /></label>
      <span class="filter-actions"><ElButton type="primary" native-type="submit" :loading="loading">查询</ElButton></span>
    </form>
    <div class="table-wrap">
      <table class="simple-table">
        <thead><tr><th>时间</th><th>租户</th><th>用户</th><th>场景</th><th>命中词</th><th>分类</th><th>拒绝原因</th></tr></thead>
        <tbody>
          <tr v-for="row in logs" :key="row.id">
            <td class="nowrap">{{ timeLabel(row.created_at) }}</td>
            <td>{{ tenantLabel(row) }}</td>
            <td>{{ row.user_account || row.user_id }}</td>
            <td>{{ sceneLabel(row.scene) }}</td>
            <td>{{ row.matched_word }}</td>
            <td>{{ row.category }}</td>
            <td>{{ row.reason }}</td>
          </tr>
          <tr v-if="!logs.length"><td colspan="7" class="muted">暂无拦截记录。</td></tr>
        </tbody>
      </table>
    </div>
    <div class="pagination">
      <span>共 {{ logsTotal }} 条 · 第 {{ logsPage }} 页</span>
      <PageSizeSelect v-model="logsPageSize" :disabled="loading" @change="logsPage = 1; loadLogs()" />
      <ElButton :disabled="loading || logsPage <= 1" @click="logsPage--; loadLogs()">上一页</ElButton>
      <ElButton :disabled="loading || logsPage * logsPageSize >= logsTotal" @click="logsPage++; loadLogs()">下一页</ElButton>
    </div>
  </section>
</template>
<style scoped>
.form-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; margin: 16px 0; }
.form-grid label, .filters label { display: grid; gap: 6px; font-size: 14px; font-weight: 600; }
.filters { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 12px; align-items: end; margin: 20px 0 16px; }
.filter-actions, .actions { display: flex; gap: 10px; flex-wrap: wrap; margin: 12px 0; }
.table-wrap { overflow-x: auto; }
.simple-table { width: 100%; border-collapse: collapse; font-size: 14px; }
.simple-table th, .simple-table td { text-align: left; padding: 10px 8px; border-bottom: 1px solid #e3eae6; vertical-align: top; }
.nowrap { white-space: nowrap; }
.muted { color: #586b65; }
</style>
