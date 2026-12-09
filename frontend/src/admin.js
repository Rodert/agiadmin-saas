import { ref } from 'vue'

export const session = ref(null)
export const pendingChange = ref(null)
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
  invalid_api_key: 'API Key 无效，请检查渠道密钥。',
}

function readableError(status, data) {
  const code = typeof data?.error === 'string' ? data.error : ''
  if (codeMessages[code]) return codeMessages[code]
  // A Chinese message from the backend is already readable.
  const message = typeof data?.message === 'string' ? data.message : ''
  if (/[一-鿿]/.test(message)) return message
  if (/[一-鿿]/.test(code)) return code
  if (/(^|_)(sn|tenant).*(exist|duplicate|conflict|taken)/.test(code)) return codeMessages.tenant_sn_exists
  if (/domain.*(exist|duplicate|conflict|taken|bound)/.test(code)) return codeMessages.domain_exists
  if (/duplicate|already_exists|conflict/.test(code)) return messages[409]
  return messages[status] || '服务暂时不可用，请重试。'
}

export function signOut() {
  authorization = ''
  session.value = null
  pendingChange.value = null
}

// The backend resolves the site from Host and the optional /t/{id} prefix.
export const sitePrefix = location.pathname.match(/^\/t\/[1-9]\d*(?=\/)/)?.[0] || ''
export const entry = location.pathname.slice(sitePrefix.length).split('/')[1]
export const base = sitePrefix + '/' + entry

async function request(path, { method = 'GET', body, auth = authorization } = {}) {
  const headers = { Accept: 'application/json' }
  if (auth) headers.Authorization = auth
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  const response = await fetch(sitePrefix + '/v1/' + path, {
    method, headers, body: JSON.stringify(body), redirect: 'error', credentials: 'omit',
  })
  if (!response.ok) {
    if (response.status === 401 && auth === authorization) signOut()
    const data = await response.json().catch(() => ({}))
    const error = new Error(readableError(response.status, data))
    error.code = data.error
    error.status = response.status
    throw error
  }
  if (response.status !== 204) return response.json()
}

export const loadEntry = () => request('admin/entry', { auth: '' })

export async function signIn(account, password) {
  const bytes = new TextEncoder().encode(account + ':' + password)
  const auth = 'Basic ' + btoa(Array.from(bytes, b => String.fromCharCode(b)).join(''))
  let menu
  try {
    menu = await request('admin/' + entry + '/menu', { auth })
  } catch (e) {
    if (e.code === 'must_change_password') {
      authorization = auth
      pendingChange.value = { account }
      return
    }
    throw e
  }
  if (menu.scope !== entry) throw new Error('账号与后台入口不匹配。')
  authorization = auth
  session.value = { account, role: menu.role, items: menu.items, permissions: menu.permissions }
}

export async function changeInitialPassword(next) {
  const account = pendingChange.value?.account
  await request('admin/security', { method: 'PUT', body: { password: next } })
  pendingChange.value = null
  await signIn(account, next)
}

export const can = (permission) => session.value?.permissions.includes(permission) ?? false

export async function refreshAccess() {
  const menu = await management(entry + '/menu')
  if (session.value) session.value = { ...session.value, items: menu.items, role: menu.role, permissions: menu.permissions }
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
