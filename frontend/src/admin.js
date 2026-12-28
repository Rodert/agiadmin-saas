import { ref } from 'vue'

export const session = ref(null)
export const pendingChange = ref(null)
export const restoringSession = ref(false)
let authorization = ''

const messages = {
  400: '请检查填写的内容。',
  401: '请重新输入管理员账号和密码。',
  403: '当前账号或站点没有此项权限。',
  404: '找不到该站点或记录。',
  409: '记录已存在或操作与当前状态冲突。',
  429: '操作过于频繁，请稍后再试。',
}

// Backend error codes -> readable Chinese. Callers may add context
// (e.g. tenant creation maps a 409 to "租户编码已存在").
const codeMessages = {
  password_unchanged: '新密码不能与当前密码相同。',
  must_change_password: '首次登录必须先修改初始密码。',
  tenant_sn_exists: '租户编码已存在，请更换编码或点击「随机生成」。',
  sn_exists: '租户编码已存在，请更换编码或点击「随机生成」。',
  tenant_exists: '租户已存在，请更换编码或点击「随机生成」。',
  domain_exists: '该域名已被绑定，请换一个域名。',
  domain_already_bound: '该域名已被绑定，请换一个域名。',
  domain_not_verified: '域名尚未验证通过，请先按 TXT 记录完成验证。',
  domain_verification_failed: 'TXT 验证未通过，请确认 DNS 记录已生效后重试。',
  domain_not_bound: '该租户尚未绑定域名，请先在域名管理中绑定。',
  txt_not_found: '未查到 TXT 验证记录，请确认 DNS 已生效后重试。',
  txt_mismatch: 'TXT 验证记录不匹配，请核对记录名与记录值。',
  channel_exists: '渠道编码已存在，请更换编码。',
  model_exists: '模型已存在，请勿重复导入。',
  upstream_error: '上游渠道请求失败，请检查地址、协议与 API Key。',
  upstream_pricing_unavailable: '同步不到上游价格：该渠道没有定价接口（官方直连不支持同步），请手工填写供货价。',
  upstream_unreachable: '上游不可达，请检查渠道地址后重试。',
  upstream_unavailable: '上游渠道暂时不可用，请稍后重试。',
  video_not_supported: '视频应用暂不支持：类型选视频的模型不能导入，请改成对话或生图后再导入。',
  storage_not_configured: '本站未配置对象存储，暂不能生图，请联系站点管理员',
  invalid_api_key: 'API Key 无效，请检查渠道密钥。',
}

// Unified failure classification for every admin request:
// 401 = session invalid (clear + back to login on the same route),
// 403 = permission/scope problem (never kick a valid session),
// network/timeout/5xx = transient (keep session, caller shows retry).
export function classifyError(status, code = '') {
  if (status === 401) return 'unauthorized'
  if (status === 403) return 'forbidden'
  if (status === 0) return code === 'timeout' ? 'timeout' : 'network'
  if (status >= 500) return 'server'
  return 'client'
}

function readableError(status, data) {
  const code = typeof data?.error === 'string' ? data.error : ''
  if (code === 'storage_test_failed' && typeof data?.message === 'string' && data.message) return data.message
  if (code === 'invalid_storage_config' && typeof data?.message === 'string' && data.message) return '存储配置不合法：' + data.message
  if (codeMessages[code]) return codeMessages[code]
  // A Chinese message from the backend is already readable.
  const message = typeof data?.message === 'string' ? data.message : ''
  if (/[一-鿿]/.test(message)) return message
  if (/[一-鿿]/.test(code)) return code
  if (/(^|_)(sn|tenant).*(exist|duplicate|conflict|taken)/.test(code)) return codeMessages.tenant_sn_exists
  if (/domain.*(exist|duplicate|conflict|taken|bound)/.test(code)) return codeMessages.domain_exists
  if (/duplicate|already_exists|conflict/.test(code)) return messages[409]
  if (status >= 500) return '服务暂时不可用，请稍后重试。'
  return messages[status] || '请求失败，请重试。'
}

// The backend resolves the site from Host and the optional /t/{id} prefix.
export const sitePrefix = location.pathname.match(/^\/t\/[1-9]\d*(?=\/)/)?.[0] || ''
export const entry = location.pathname.slice(sitePrefix.length).split('/')[1]
export const base = sitePrefix + '/' + entry

// Persist the admin token per entry + site so a page refresh restores the
// session instead of bouncing to the login form. Platform and tenant
// entries (and different tenant sites) never share a stored token.
const tokenKey = `agiadmin:admin-token:${location.host}${sitePrefix}:${entry}`

function persistSession(account, token, expiresAt) {
  try { localStorage.setItem(tokenKey, JSON.stringify({ account, token, expires_at: expiresAt || tokenExpiry(token) })) } catch { /* storage unavailable */ }
}

// JWT exp (seconds) without verifying: only used to drop/schedule expiry
// locally; the backend remains the authority on every request.
export function tokenExpiry(token) {
  try {
    const payload = JSON.parse(atob(token.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')))
    return payload.exp ? payload.exp * 1000 : 0
  } catch { return 0 }
}

let expiryTimer = null
function scheduleExpiry(token) {
  clearTimeout(expiryTimer)
  const at = tokenExpiry(token)
  if (!at) return
  const delay = at - Date.now()
  if (delay <= 0) { signOut(false); return }
  // setTimeout caps at ~24.8 days; re-arm for longer lifetimes.
  expiryTimer = setTimeout(() => scheduleExpiry(token), Math.min(delay, 2 ** 31 - 1))
}

function clearPersistedSession() {
  try { localStorage.removeItem(tokenKey) } catch { /* storage unavailable */ }
}

function readPersistedSession() {
  try {
    const saved = JSON.parse(localStorage.getItem(tokenKey) || 'null')
    return saved?.token ? saved : null
  } catch { return null }
}

export function signOut(remote = true) {
  clearTimeout(expiryTimer)
  const auth = authorization
  authorization = ''
  session.value = null
  pendingChange.value = null
  clearPersistedSession()
  if (remote && auth) request('admin/logout', { method: 'POST', body: {}, auth }).catch(() => {})
}

async function request(path, { method = 'GET', body, auth = authorization, timeout = 15000 } = {}) {
  const headers = { Accept: 'application/json' }
  if (auth) headers.Authorization = auth
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeout)
  let response
  try {
    response = await fetch(sitePrefix + '/v1/' + path, {
      method, headers, body: JSON.stringify(body), redirect: 'error', credentials: 'omit',
      signal: controller.signal,
    })
  } catch {
    const timedOut = controller.signal.aborted
    const error = new Error(timedOut ? '请求超时，请检查网络后重试。' : '网络请求失败，请检查网络连接后重试。')
    error.status = 0
    error.code = timedOut ? 'timeout' : 'network_error'
    error.kind = classifyError(0, error.code)
    error.retryable = true
    throw error
  } finally { clearTimeout(timer) }
  if (!response.ok) {
    const data = await response.json().catch(() => ({}))
    // Only the session that made the request is cleared: a late 401 from
    // an old token must not kick a newer login in the same tab.
    if (response.status === 401 && auth && auth === authorization) signOut(false)
    const error = new Error(readableError(response.status, data))
    error.code = data.error
    error.status = response.status
    error.kind = classifyError(response.status, data.error)
    error.retryable = error.kind === 'server'
    throw error
  }
  if (response.status !== 204) return response.json()
}

export const loadEntry = () => request('admin/entry', { auth: '' })

async function openSession(account, token) {
  const auth = 'Bearer ' + token
  const menu = await request('admin/' + entry + '/menu', { auth })
  if (menu.scope !== entry) {
    const error = new Error('账号与后台入口不匹配，请重新登录。')
    error.kind = 'unauthorized'; error.code = 'scope_mismatch'; error.status = 401
    throw error
  }
  authorization = auth
  session.value = { account, role: menu.role, items: menu.items, permissions: menu.permissions }
  scheduleExpiry(token)
}

export async function signIn(account, password) {
  const login = await request('admin/login', { method: 'POST', body: { account, password }, auth: '' })
  if (login.must_change_password) {
    // Not persisted: refreshing returns to login, never a half-open session.
    clearPersistedSession()
    authorization = 'Bearer ' + login.token
    pendingChange.value = { account, password }
    return
  }
  await openSession(account, login.token)
  persistSession(account, login.token, login.expires_at ? Date.parse(login.expires_at) : 0)
}

// Restore a persisted session on page load, staying on the current route.
// An invalid/expired token is cleared (login form shows on the same route,
// so signing in again lands back on this page); a transient failure keeps
// the stored token for the next load.
export async function restoreSession() {
  if (!['platform', 'tenant'].includes(entry) || session.value) return false
  const saved = readPersistedSession()
  if (!saved) return false
  if (tokenExpiry(saved.token) && tokenExpiry(saved.token) <= Date.now()) {
    clearPersistedSession()
    return false
  }
  restoringSession.value = true
  try {
    await openSession(saved.account || '', saved.token)
    return true
  } catch (e) {
    if (e.kind === 'unauthorized' || e.status === 401) {
      clearPersistedSession()
      return false
    }
    // 403 / network / timeout / 5xx: the stored session may still be
    // valid (e.g. api container still starting, nginx 502). Keep it and
    // let the caller show a retry state instead of the login form.
    throw e
  } finally {
    restoringSession.value = false
  }
}

export async function changeInitialPassword(next) {
  const { account, password } = pendingChange.value || {}
  await request('admin/security', { method: 'PUT', body: { current_password: password, password: next } })
  pendingChange.value = null
  await signIn(account, next)
}

export const can = (permission) => session.value?.permissions.includes(permission) ?? false

export async function refreshAccess() {
  const auth = authorization
  const menu = await management(entry + '/menu')
  // Ignore a late response if the session changed while in flight.
  if (session.value && authorization === auth) session.value = { ...session.value, items: menu.items, role: menu.role, permissions: menu.permissions }
}

export const loadContact = () => request('admin/refund-contact')
export const saveContact = (card) => request('admin/refund-contact', { method: 'PUT', body: card })
export const loadPrices = () => request('admin/image-prices')
export const savePrice = (id, values) => request('admin/image-prices/' + id, { method: 'PUT', body: values })

export const management = (path, method = 'GET', body) => request('admin/' + path, { method, body })

// List endpoints return either a bare array or a { items, total } page.
export const asList = (data) => Array.isArray(data) ? data : (data?.items || data?.models || data?.data || [])

// All tenants for selectors: page through the tenant list (20 per page).
export async function loadAllTenants() {
  const tenants = []
  for (let page = 1; ; page++) {
    const data = await management('tenants?page=' + page)
    const items = asList(data)
    tenants.push(...items)
    if (!items.length || tenants.length >= (data?.total ?? tenants.length)) return tenants
  }
}

export const domainStatusLabel = (status) => ({ active: '已绑定', pending: '待绑定', unbound: '未绑定' })[status] || ''

// Multi-tab sync: signing out (or in as another account) in one tab
// applies to every tab of the same entry + site.
if (typeof window !== 'undefined') {
  window.addEventListener('storage', (event) => {
    if (event.key !== tokenKey) return
    const saved = readPersistedSession()
    if (!saved) {
      if (session.value) signOut(false)
      return
    }
    if ('Bearer ' + saved.token !== authorization) {
      session.value = null
      authorization = ''
      restoreSession().catch(() => {})
    }
  })
  // Force-offline / revocation / expiry while the page sits idle: re-check
  // on focus and once a minute; a 401 clears the session via request().
  let validating = false
  const validate = async () => {
    if (!session.value || validating || restoringSession.value || document.hidden) return
    validating = true
    try { await refreshAccess() } catch { /* 401 already signed out */ } finally { validating = false }
  }
  window.addEventListener('focus', validate)
  document.addEventListener('visibilitychange', validate)
  setInterval(validate, 60000)
}
