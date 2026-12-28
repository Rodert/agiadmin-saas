<script setup>
import HelpTip from '../components/HelpTip.vue'
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElDialog, ElInput } from 'element-plus'
import CrudTable from '../components/CrudTable.vue'
import PageSizeSelect from '../components/PageSizeSelect.vue'
import { can, domainStatusLabel, management, session } from '../admin'

const props = defineProps({ kind: { type: String, required: true }, scope: String })
const isTenant = props.kind === 'tenants'
const isAdmin = props.kind === 'admins'
const noun = isTenant ? '租户' : isAdmin ? '管理员' : '用户'
const columns = [
  { prop: 'id', label: 'ID', width: 65 },
  ...(isTenant ? [{ prop: 'name', label: '租户名称', width: 140 }, { prop: 'sn', label: '租户编码' }, { prop: 'domainLabel', label: '域名状态' }, { prop: 'primary_host', label: '主域名' }, { prop: 'grantLabel', label: '生图授权' }]
    : [{ prop: 'account', label: '账号', width: 140 }]),
  ...(isAdmin ? [{ prop: 'roleLabel', label: '角色' }] : []),
  ...(props.kind === 'users' ? [{ prop: 'available_points', label: '可用积分' }, { prop: 'frozen_points', label: '冻结积分' }] : []),
  { prop: 'state', label: '状态', width: 80 },
]
const query = ref('')
const search = ref('')
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const rows = ref([])
const busy = ref(false)
const error = ref('')
const notice = ref('')
const modal = ref('')
const current = ref(null)
const draft = ref({})
const saving = ref(false)
const formError = ref('')
const roles = ref([])
const verb = computed(() => {
  if (modal.value === 'create') return '新增' + noun
  if (modal.value === 'role') return '分配角色'
  if (modal.value === 'grant') return current.value.image_granted ? '收回生图授权' : '开通生图'
  return current.value?.status === 'active' ? '停用' + noun : '启用' + noun
})
let loadSeq = 0
async function load() {
  const seq = ++loadSeq
  busy.value = true
  error.value = ''
  try {
    const params = new URLSearchParams({ q: search.value, page: String(page.value), page_size: String(pageSize.value) })
    const data = await management(props.kind + '?' + params)
    if (seq !== loadSeq) return
    total.value = data.total
    rows.value = data.items.map(row => ({
      ...row, state: row.status === 'active' ? '启用' : '已停用',
      grantLabel: row.image_granted ? '已授权' : '未授权',
      domainLabel: domainStatusLabel(row.domain_status) || '—', primary_host: row.primary_host || '—', roleLabel: roles.value.find(role => role.code === row.role)?.name || row.role,
    }))
  } catch (e) {
    // Keep previously loaded rows on a transient failure; 401 already
    // cleared the session in the request layer and shows the login form.
    if (seq === loadSeq && e.kind !== 'unauthorized') error.value = e.message
  } finally { if (seq === loadSeq) busy.value = false }
}
async function loadRoles() {
  if (!isAdmin || !can('admins-assign')) return
  try { roles.value = await management('system/roles/options') }
  catch (e) { formError.value = e.message }
}
function find() {
  search.value = query.value.trim()
  page.value = 1
  load()
}
function open(action, row = null) {
  modal.value = action
  current.value = row
  const defaultRole = roles.value.find(role => role.code === 'viewer')?.code || roles.value[0]?.code || 'viewer'
  draft.value = { account: isTenant ? 'owner' : '', password: '', ...(isTenant ? { name: '', sn: '' } : {}), ...(isAdmin ? { role: row?.role || defaultRole } : {}) }
  formError.value = notice.value = ''
}
function randomSn() {
  const letters = 'abcdefghijklmnopqrstuvwxyz'
  const chars = letters + '0123456789'
  const bytes = new Uint32Array(10)
  crypto.getRandomValues(bytes)
  draft.value.sn = letters[bytes[0] % letters.length] + Array.from(bytes.slice(1), b => chars[b % chars.length]).join('')
  formError.value = ''
}
async function save() {
  saving.value = true
  formError.value = ''
  try {
    if (modal.value === 'create') {
      await management(props.kind, 'POST', draft.value)
      page.value = 1
      search.value = query.value = ''
    } else if (modal.value === 'role') {
      await management('admins/' + current.value.id + '/role', 'PUT', { role: draft.value.role })
    } else if (modal.value === 'grant') {
      await management('tenants/' + current.value.sn + '/image-grant', 'PUT', { granted: !current.value.image_granted })
    } else {
      await management(props.kind + '/' + current.value.id + '/status', 'PUT', { status: current.value.status === 'active' ? 'disabled' : 'active' })
    }
    notice.value = verb.value + '成功。'
    modal.value = ''
    await load()
  } catch (e) {
    formError.value = isTenant && modal.value === 'create' && (e.status === 409 || /sn|tenant|duplicate|exists/.test(e.code || ''))
      ? '租户编码已存在，请更换编码或点击「随机生成」。' : e.message
  }
  finally { saving.value = false }
}
onMounted(async () => { await loadRoles(); await load() })
</script>
<template>
  <section class="panel">
    <div class="directory-tools">
      <form class="query" @submit.prevent="find"><ElInput v-model="query" :aria-label="'搜索' + noun" :placeholder="isTenant ? '搜索租户名称或编码' : '搜索账号'" maxlength="100" clearable />
        <ElButton native-type="submit" :disabled="busy">查询</ElButton></form>
      <ElButton v-if="can(isAdmin ? 'admins-assign' : kind + '-create')" type="primary" @click="open('create')">新增{{ noun }}</ElButton>
    </div>
    <p v-if="notice" role="status" class="success">{{ notice }}</p>
    <p v-if="error" role="alert" class="error">{{ error }} <ElButton link type="primary" :disabled="busy" @click="load">重试</ElButton></p>
    <p v-else-if="busy && !rows.length" role="status">正在加载…</p>
    <CrudTable v-if="rows.length || (!busy && !error)"  :rows="rows" :columns="columns" row-key="id" :actions-width="isTenant ? 270 : isAdmin ? 210 : 85" :empty-text="search ? '没有匹配的记录' : '暂无' + noun">
      <template #actions="{row}">
        <template v-if="isTenant && row.status === 'active'">
          <a :href="'/t/' + row.id + '/tenant'" target="_blank" rel="noopener">入口</a>
          <RouterLink :to="'/platform/domains?tenant=' + row.id">域名{{ row.domain_status === 'pending' ? '（待绑定）' : row.domain_status === 'unbound' ? '（未绑定）' : '' }}</RouterLink>
          <ElButton v-if="can('tenants-image-grant')" link @click="open('grant', row)">{{ row.image_granted ? '收回授权' : '开通生图' }}</ElButton>
        </template>
        <ElButton v-if="isAdmin && can('admins-assign') && row.account !== session.account" link @click="open('role', row)">分配角色</ElButton>
        <ElButton v-if="can(kind + '-status')" link :disabled="isAdmin && row.account === session.account" @click="open('status', row)">{{ row.status === 'active' ? '停用' : '启用' }}</ElButton>
      </template>
    </CrudTable>
    <div class="pagination">
      <span>共 {{ total }} 条 · 第 {{ page }} 页</span>
      <PageSizeSelect v-model="pageSize" :disabled="busy" @change="page = 1; load()" />
      <ElButton :disabled="busy || page <= 1" @click="page--; load()">上一页</ElButton>
      <ElButton :disabled="busy || page * pageSize >= total" @click="page++; load()">下一页</ElButton>
    </div>
  </section>
  <ElDialog :model-value="!!modal" :title="verb" width="min(440px, 92vw)" :close-on-click-modal="!saving" :show-close="!saving" :close-on-press-escape="!saving" @update:model-value="value => { if (!value) modal = '' }" @closed="draft.password = ''">
    <form @submit.prevent="save">
      <template v-if="modal === 'create'">
        <template v-if="isTenant">
          <label for="site-name">租户名称<HelpTip text-key="directory.tenantName" /></label><ElInput id="site-name" v-model="draft.name" required maxlength="120" />
          <label for="site-sn">租户编码<HelpTip text-key="directory.tenantSn" /></label>
          <span class="sn-row"><ElInput id="site-sn" v-model="draft.sn" required maxlength="63" pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?" placeholder="可手填：小写字母、数字或连字符" /><ElButton @click="randomSn">随机生成</ElButton></span>
        </template>
        <label for="new-account">{{ isTenant ? '站主账号' : '账号' }}<HelpTip text-key="directory.account" /></label><ElInput id="new-account" v-model="draft.account" required maxlength="100" autocomplete="off" />
        <label for="new-password">初始密码<HelpTip text-key="directory.initPassword" /></label><ElInput id="new-password" v-model="draft.password" type="password" show-password required minlength="8" maxlength="72" autocomplete="new-password" />
      </template>
      <template v-if="isAdmin && ['role', 'create'].includes(modal)">
          <label for="new-role">角色<HelpTip text-key="directory.role" /></label><select id="new-role" v-model="draft.role"><option v-for="role in roles" :key="role.code" :value="role.code">{{ role.name }}（{{ role.code }}）</option></select>
      </template>
      <p v-else-if="current">确认对「{{ current.name || current.account }}」执行{{ verb }}？</p>
      <p v-if="formError" role="alert" class="error">{{ formError }}</p>
      <div class="actions"><ElButton :disabled="saving" @click="modal = ''">取消</ElButton>
        <ElButton type="primary" native-type="submit" :loading="saving">确认</ElButton></div>
    </form>
  </ElDialog>
</template>

<style scoped>
.sn-row { display: flex; gap: 10px; }
.sn-row .el-input { flex: 1; }
</style>
