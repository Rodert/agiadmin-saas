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
    const error = new Error(data.error === 'password_unchanged' ? '新密码不能与当前密码相同。' : messages[response.status] || '服务暂时不可用，请重试。')
    error.code = data.error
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

export const loadContact = () => request('refund-contact', { auth: '' })
export const saveContact = (card) => request('admin/refund-contact', { method: 'PUT', body: card })
export const loadPrices = () => request('admin/image-prices')
export const savePrice = (id, values) => request('admin/image-prices/' + id, { method: 'PUT', body: values })

export const management = (path, method = 'GET', body) => request('admin/' + path, { method, body })
