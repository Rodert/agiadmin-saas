<script setup>
import { onMounted, ref } from 'vue'
import { asList, copyText, fmtTime, pick, request, sitePrefix } from './api'

const keys = ref([])
const loading = ref(false)
const creating = ref(false)
const name = ref('')
const newKey = ref('')
const error = ref('')
const notice = ref('')
const apiBase = `${location.origin}${sitePrefix}/v1`

async function load() {
  loading.value = true
  error.value = ''
  try {
    keys.value = asList(await request('/v1/api-keys'), ['items', 'keys', 'data', 'list'])
  } catch (e) {
    error.value = `API Key 列表加载失败：${e.message}`
  } finally {
    loading.value = false
  }
}
onMounted(load)

async function create() {
  error.value = ''
  notice.value = ''
  creating.value = true
  try {
    const result = await request('/v1/api-keys', { method: 'POST', body: { name: name.value.trim() } })
    const secret = pick(result, ['key', 'api_key', 'secret', 'token'])
    if (!secret) throw new Error('接口未返回 Key 明文，无法确认创建结果，请刷新列表核对，不要重复创建。')
    newKey.value = secret
    name.value = ''
    notice.value = '创建成功。Key 明文只显示这一次，请立即复制保存。'
    load()
  } catch (e) {
    error.value = e.message
  } finally {
    creating.value = false
  }
}

async function revoke(key) {
  const id = pick(key, ['id', 'key_id'])
  if (!window.confirm(`确定撤销「${pick(key, ['name'], id)}」吗？撤销后使用该 Key 的调用将立即失败。`)) return
  error.value = ''
  notice.value = ''
  try {
    await request(`/v1/api-keys/${encodeURIComponent(id)}`, { method: 'DELETE' })
    notice.value = '已撤销。'
    load()
  } catch (e) {
    error.value = `撤销失败：${e.message}`
  }
}

async function copy(text, label) {
  notice.value = await copyText(text) ? `${label}已复制。` : `复制失败，请手动选中${label}复制。`
}
</script>

<template>
  <section class="u-card">
    <h2>API Key</h2>
    <p class="u-sub">API 调用与本站共用账号和积分余额。接口地址：<code>{{ apiBase }}</code>
      <button class="u-link-btn" type="button" @click="copy(apiBase, '接口地址')">复制</button></p>

    <form class="u-form" @submit.prevent="create">
      <label for="u-key-name">Key 名称</label>
      <div class="u-row">
        <input id="u-key-name" v-model="name" class="u-input u-grow" required maxlength="64"
          placeholder="例如：我的脚本" />
        <button class="u-btn primary" type="submit" :disabled="creating || !name.trim()">
          {{ creating ? '创建中…' : '创建 Key' }}
        </button>
      </div>
    </form>

    <div v-if="newKey" style="margin-top: 16px; display: grid; gap: 10px">
      <div class="u-secret">{{ newKey }}</div>
      <div class="u-row">
        <button class="u-btn small" type="button" @click="copy(newKey, 'API Key')">复制 Key</button>
        <button class="u-btn small" type="button" @click="newKey = ''">我已保存，隐藏</button>
      </div>
    </div>

    <p v-if="notice" class="u-notice" role="status">{{ notice }}</p>
    <p v-if="error" class="u-error" role="alert">{{ error }}
      <button class="u-link-btn" type="button" @click="load">重试</button></p>

    <p v-if="loading" class="u-muted" role="status">正在加载…</p>
    <div v-else-if="keys.length" class="u-list" style="margin-top: 10px">
      <div v-for="key in keys" :key="pick(key, ['id', 'key_id'])" class="u-list-row">
        <div class="u-main-cell">
          {{ pick(key, ['name'], '未命名') }}
          <small>
            {{ pick(key, ['key_hint', 'masked_key', 'key_prefix', 'prefix'], '明文不可见') }}
            · 创建于 {{ fmtTime(key.created_at) }}
            <template v-if="key.last_used_at"> · 最近使用 {{ fmtTime(key.last_used_at) }}</template>
          </small>
        </div>
        <span class="u-tag" :class="{ ok: !key.status || key.status === 'active', bad: key.status && key.status !== 'active' }">
          {{ !key.status || key.status === 'active' ? '启用' : key.status }}
        </span>
        <button v-if="!key.status || key.status === 'active'" class="u-btn small danger" type="button" @click="revoke(key)">撤销</button>
      </div>
    </div>
    <p v-else-if="!error" class="u-empty">还没有 API Key。</p>
  </section>
</template>
