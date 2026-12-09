<script setup>
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { asList, pick, request, streamChat } from './api'

const emit = defineEmits(['points-changed'])

const models = ref([])
const model = ref('')
const modelsError = ref('')
const loadingModels = ref(false)
const messages = ref([])
const draft = ref('')
const sending = ref(false)
const error = ref('')
const logEl = ref(null)
let controller = null

const modelId = (m) => String(pick(m, ['model', 'id', 'code', 'name']))
const modelLabel = (m) => {
  const name = pick(m, ['name', 'display_name', 'model', 'id'])
  const provider = pick(m, ['vendor', 'provider'])
  return provider && provider !== name ? `${name}（${provider}）` : String(name)
}

async function loadModels() {
  loadingModels.value = true
  modelsError.value = ''
  try {
    const data = await request('/v1/models')
    models.value = asList(data, ['items', 'models', 'data', 'list'])
      .filter(m => {
        const kind = m.capability || m.app_code
        return !kind || kind === 'chat'
      })
    if (models.value.length && !models.value.some(m => modelId(m) === model.value)) {
      model.value = modelId(models.value[0])
    }
  } catch (e) {
    modelsError.value = e.message
  } finally {
    loadingModels.value = false
  }
}
onMounted(loadModels)
onBeforeUnmount(() => controller?.abort())

async function scrollLog() {
  await nextTick()
  if (logEl.value) logEl.value.scrollTop = logEl.value.scrollHeight
}

async function send() {
  const text = draft.value.trim()
  if (!text || sending.value) return
  if (!model.value) {
    error.value = '尚未选择模型：模型列表为空或加载失败，请先重试加载模型。'
    return
  }
  error.value = ''
  draft.value = ''
  messages.value.push({ role: 'user', content: text })
  const reply = { role: 'assistant', content: '' }
  messages.value.push(reply)
  sending.value = true
  controller = new AbortController()
  await scrollLog()
  try {
    await streamChat({
      model: model.value,
      messages: messages.value.slice(0, -1).map(({ role, content }) => ({ role, content })),
      signal: controller.signal,
      onDelta: (_delta, full) => { reply.content = full; scrollLog() },
    })
    emit('points-changed')
  } catch (e) {
    if (e?.name === 'AbortError') {
      error.value = reply.content
        ? '已停止生成，上方为已收到的部分回复；计费以服务端记录为准。'
        : '已停止生成，未收到回复内容。'
      if (!reply.content) messages.value.pop()
    } else {
      error.value = reply.content
        ? `回复中途中断：${e.message} 上方为已收到的部分内容。`
        : e.message
      if (!reply.content) messages.value.pop()
    }
  } finally {
    sending.value = false
    controller = null
    scrollLog()
  }
}

function stop() { controller?.abort() }
function clearChat() {
  if (sending.value) return
  messages.value = []
  error.value = ''
}
</script>

<template>
  <section class="u-card">
    <h2>AI 对话</h2>
    <p class="u-sub">按模型用量扣积分，余额不足时服务端会直接拒绝，不会扣费。</p>
    <div class="u-row" style="margin-bottom: 14px">
      <label class="u-muted" for="u-chat-model">模型</label>
      <select id="u-chat-model" v-model="model" class="u-select u-grow" :disabled="loadingModels || !models.length">
        <option v-if="!models.length" value="">{{ loadingModels ? '正在加载模型…' : '暂无可用模型' }}</option>
        <option v-for="m in models" :key="modelId(m)" :value="modelId(m)">{{ modelLabel(m) }}</option>
      </select>
      <button class="u-btn small" type="button" :disabled="loadingModels" @click="loadModels">刷新模型</button>
      <button class="u-btn small" type="button" :disabled="sending || !messages.length" @click="clearChat">清空对话</button>
    </div>
    <p v-if="modelsError" class="u-error" role="alert">模型列表加载失败：{{ modelsError }}</p>

    <div ref="logEl" class="u-chat-log" aria-live="polite">
      <p v-if="!messages.length" class="u-empty">还没有对话，在下方输入第一条消息。</p>
      <div v-for="(msg, i) in messages" :key="i" class="u-msg" :class="msg.role">
        <span class="u-who">{{ msg.role === 'user' ? '我' : model || '助手' }}</span>{{ msg.content || '正在生成…' }}
      </div>
    </div>

    <p v-if="error" class="u-error" role="alert">{{ error }}</p>
    <form class="u-form" @submit.prevent="send">
      <label for="u-chat-input">消息</label>
      <textarea id="u-chat-input" v-model="draft" class="u-textarea" rows="3" maxlength="20000"
        placeholder="输入消息，Ctrl/⌘ + Enter 发送"
        @keydown.ctrl.enter.prevent="send" @keydown.meta.enter.prevent="send" />
      <div class="u-row">
        <button class="u-btn primary" type="submit" :disabled="sending || !draft.trim()">
          {{ sending ? '生成中…' : '发送' }}
        </button>
        <button v-if="sending" class="u-btn danger" type="button" @click="stop">停止生成</button>
      </div>
    </form>
  </section>
</template>
