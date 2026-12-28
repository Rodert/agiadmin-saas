// User-facing API client. All calls are same-origin relative /v1/* paths;
// on the platform host a tenant is addressed by the /t/{id} prefix, on a
// tenant domain there is no prefix. Tenant identity is never sent by the
// client: the backend resolves it from Host / prefix and the bearer token.
export const sitePrefix = location.pathname.match(/^\/t\/[1-9]\d*(?=\/)/)?.[0] || ''

const tokenKey = `agiadmin:user-token:${location.host}${sitePrefix}`
export function tokenExpiry(token) {
  try {
    const payload = JSON.parse(atob(token.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')))
    return payload.exp ? payload.exp * 1000 : 0
  } catch { return 0 }
}
let expiryTimer = null
function scheduleExpiry(token) {
  clearTimeout(expiryTimer)
  const at = token ? tokenExpiry(token) : 0
  if (!at) return
  const delay = at - Date.now()
  if (delay <= 0) { onUnauthorized(); return }
  expiryTimer = setTimeout(() => scheduleExpiry(token), Math.min(delay, 2 ** 31 - 1))
}
export const getToken = () => {
  try {
    const token = localStorage.getItem(tokenKey) || ''
    if (token && tokenExpiry(token) && tokenExpiry(token) <= Date.now()) {
      localStorage.removeItem(tokenKey)
      return ''
    }
    return token
  } catch { return '' }
}
export const setToken = (token) => {
  try { localStorage.setItem(tokenKey, token) } catch { /* storage unavailable */ }
  scheduleExpiry(token)
}
export const clearToken = () => {
  clearTimeout(expiryTimer)
  try { localStorage.removeItem(tokenKey) } catch { /* storage unavailable */ }
}
// Multi-tab sync + expiry scheduling for a token restored on page load.
if (typeof window !== 'undefined') {
  scheduleExpiry(getToken())
  window.addEventListener('storage', (event) => {
    if (event.key !== tokenKey) return
    scheduleExpiry(getToken())
    window.dispatchEvent(new CustomEvent('agi-user-session-changed'))
  })
}

const codeMessages = {
  invalid_credentials: '账号或密码不正确，或登录已过期，请重新登录。',
  invalid_input: '填写的内容不合法，请检查后重试。',
  invalid_account: '账号需为邮箱或手机号，如 name@example.com 或 13800138000。',
  invalid_password: '密码需为 8–72 位。',
  invalid_cursor: '分页参数不合法，请刷新后重试。',
  already_exists: '该账号已存在，请直接登录。',
  conflict: '操作与当前状态冲突，请刷新后重试。',
  insufficient_points: '积分不足，请先充值或兑换积分。',
  image_access_required: '当前账号未开通生图功能，请查看会员权益或联系站点客服。',
  storage_not_configured: '本站未配置对象存储，暂不能生图，请联系站点管理员',
  idempotency_conflict: '本次提交与之前的一次提交冲突，请重新发起。',
  not_found: '接口或记录不存在，该功能可能尚未开通。',
  forbidden: '当前账号没有此项权限。',
  too_many_requests: '操作过于频繁，请稍后再试。',
  temporarily_unavailable: '服务暂时不可用，请稍后重试。',
  internal_error: '服务器处理失败，请稍后重试。',
}

// Same classification as the admin client: 401 clears the session,
// 403 is a permission problem (no kick), network/timeout/5xx are
// transient and retryable without losing a valid session.
export function classifyError(status, code = '') {
  if (status === 401) return 'unauthorized'
  if (status === 403) return 'forbidden'
  if (status === 0) return code === 'timeout' ? 'timeout' : 'network'
  if (status >= 500) return 'server'
  return 'client'
}
function networkError(timedOut) {
  const error = new Error(timedOut ? '请求超时，请检查网络后重试。' : '网络请求失败，请检查网络连接后重试。')
  error.status = 0
  error.code = timedOut ? 'timeout' : 'network_error'
  error.kind = classifyError(0, error.code)
  error.retryable = true
  return error
}

function apiError(status, data) {
  const code = data?.error || data?.code || ''
  const detail = typeof data?.message === 'string' && data.message ? data.message : ''
  const message = detail || codeMessages[code] ||
    (status === 404 ? codeMessages.not_found : `请求失败（HTTP ${status}），请稍后重试。`)
  const error = new Error(message)
  error.status = status
  error.code = code
  error.kind = classifyError(status, code)
  error.retryable = error.kind === 'server'
  return error
}

function onUnauthorized(usedToken) {
  // A late 401 from an old token must not kick a newer login.
  if (usedToken && getToken() && getToken() !== usedToken) return
  clearToken()
  window.dispatchEvent(new CustomEvent('agi-user-unauthorized'))
}

async function parseBody(response) {
  const text = await response.text()
  if (!text) return null
  try { return JSON.parse(text) } catch { return { message: text.slice(0, 200) } }
}

// request('/v1/me') -> parsed JSON (null for 204). Throws Error with a
// user-readable Chinese message; never resolves on failure.
export async function request(path, { method = 'GET', body, auth = true, signal, timeout = 15000 } = {}) {
  if (!path.startsWith('/v1/')) throw new Error(`非法接口路径：${path}`)
  const headers = { Accept: 'application/json' }
  const token = auth ? getToken() : ''
  if (token) headers.Authorization = `Bearer ${token}`
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeout)
  if (signal) {
    if (signal.aborted) controller.abort()
    else signal.addEventListener('abort', () => controller.abort(), { once: true })
  }
  let response
  try {
    response = await fetch(sitePrefix + path, {
      method, headers, signal: controller.signal, credentials: 'omit', redirect: 'error',
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch (e) {
    if (signal?.aborted) throw e
    throw networkError(controller.signal.aborted)
  } finally { clearTimeout(timer) }
  const data = await parseBody(response)
  if (!response.ok) {
    if (response.status === 401 && auth) onUnauthorized(token)
    throw apiError(response.status, data)
  }
  return data
}

// Extract assistant text from the shapes chat endpoints commonly return:
// OpenAI-style choices, or flat {content|text|delta} fields.
function extractText(payload) {
  if (!payload || typeof payload !== 'object') return ''
  const choice = Array.isArray(payload.choices) ? payload.choices[0] : null
  const parts = [
    choice?.delta?.content, choice?.message?.content, choice?.text,
    payload.delta?.content, payload.content, payload.text,
  ]
  for (const part of parts) {
    if (typeof part === 'string' && part) return part
    if (Array.isArray(part)) {
      const joined = part.map(p => (typeof p === 'string' ? p : p?.text || '')).join('')
      if (joined) return joined
    }
  }
  return ''
}

// Streaming chat via fetch + ReadableStream. Tolerates SSE (data: lines,
// [DONE]), NDJSON lines, a single JSON response, and plain-text streams.
// Resolves with the full text; rejects on HTTP error, an in-stream error
// event, an empty reply, or abort (AbortError) — partial text already
// delivered through onDelta stays visible to the caller.
export async function streamChat({ model, messages, signal, onDelta }) {
  const headers = { Accept: 'text/event-stream, application/json', 'Content-Type': 'application/json' }
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`
  let response
  try {
    response = await fetch(`${sitePrefix}/v1/chat/completions`, {
      method: 'POST', headers, signal, credentials: 'omit', redirect: 'error',
      body: JSON.stringify({ model, messages, stream: true }),
    })
  } catch (e) {
    if (e?.name === 'AbortError') throw e
    throw networkError(false)
  }
  if (!response.ok) {
    const data = await parseBody(response)
    if (response.status === 401) onUnauthorized(token)
    throw apiError(response.status, data)
  }
  const contentType = response.headers.get('content-type') || ''
  let full = ''
  const emit = (text) => { if (text) { full += text; onDelta?.(text, full) } }

  if (contentType.includes('application/json') || !response.body?.getReader) {
    const data = await parseBody(response)
    if (data?.error) throw apiError(response.status, data)
    emit(extractText(data) || (typeof data?.message === 'string' ? data.message : ''))
  } else {
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    const handleLine = (rawLine) => {
      const line = rawLine.trim()
      if (!line || line.startsWith(':') || line.startsWith('event:')) return
      const payload = line.startsWith('data:') ? line.slice(5).trim() : line
      if (!payload || payload === '[DONE]') return
      let parsed
      try { parsed = JSON.parse(payload) } catch { emit(payload); return }
      if (parsed?.error) throw apiError(200, parsed)
      emit(extractText(parsed))
    }
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      const lines = buffer.split(/\r?\n/)
      buffer = lines.pop() ?? ''
      for (const line of lines) handleLine(line)
    }
    buffer += decoder.decode()
    if (buffer.trim()) handleLine(buffer)
  }
  if (!full) throw new Error('对话接口未返回内容，请稍后重试或更换模型。')
  return full
}

// ---- small shared helpers -------------------------------------------------

export function asList(data, keys = ['items', 'list', 'data', 'records']) {
  if (Array.isArray(data)) return data
  for (const key of keys) if (Array.isArray(data?.[key])) return data[key]
  return []
}

export function pick(obj, keys, fallback = '') {
  for (const key of keys) {
    const value = obj?.[key]
    if (value !== undefined && value !== null && value !== '') return value
  }
  return fallback
}

export function fmtPoints(value) {
  if (value === undefined || value === null || value === '') return '—'
  const text = String(value)
  return /^-?\d+\.\d+$/.test(text) ? text.replace(/\.?0+$/, '') : text
}

export function fmtTime(value) {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString('zh-CN', { hour12: false })
}

export function newIdempotencyKey() {
  if (crypto?.randomUUID) return crypto.randomUUID()
  return `u-${Date.now()}-${Math.random().toString(36).slice(2, 12)}`
}

export const isHttpUrl = (value) => typeof value === 'string' && /^(https?:\/\/|\/)/.test(value)

export async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    const area = document.createElement('textarea')
    area.value = text
    area.style.position = 'fixed'
    area.style.opacity = '0'
    document.body.appendChild(area)
    area.select()
    let ok = false
    try { ok = document.execCommand('copy') } catch { ok = false }
    area.remove()
    return ok
  }
}
