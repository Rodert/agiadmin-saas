<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElDialog, ElInput } from 'element-plus'
import CrudTable from '../components/CrudTable.vue'
import { management, session } from '../admin'

const props = defineProps({ kind: { type: String, required: true }, scope: String })
const isTenant = props.kind === 'tenants'
const isAdmin = props.kind === 'admins'
const noun = isTenant ? '租户' : isAdmin ? '管理员' : '用户'
const columns = [
  { prop: 'id', label: 'ID', width: 65 },
  ...(isTenant ? [{ prop: 'name', label: '租户名称', width: 140 }, { prop: 'sn', label: '租户编码' }, { prop: 'grantLabel', label: '生图授权' }]
    : [{ prop: 'account', label: '账号', width: 140 }]),
  ...(isAdmin ? [{ prop: 'roleLabel', label: '角色' }] : []),
  ...(props.kind === 'users' ? [{ prop: 'available_points', label: '可用积分' }, { prop: 'frozen_points', label: '冻结积分' }] : []),
  { prop: 'state', label: '状态', width: 80 },
]
const query = ref('')
const search = ref('')
const page = ref(1)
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
const verb = computed(() => {
  if (modal.value === 'create') return '新增' + noun
  if (modal.value === 'grant') return current.value.image_granted ? '收回生图授权' : '开通生图'
  return current.value?.status === 'active' ? '停用' + noun : '启用' + noun
})
async function load() {
  busy.value = true
  error.value = ''
  try {
    const params = new URLSearchParams({ q: search.value, page: String(page.value) })
    const data = await management(props.kind + '?' + params)
    total.value = data.total
    rows.value = data.items.map(row => ({
      ...row, state: row.status === 'active' ? '启用' : '已停用',
      grantLabel: row.image_granted ? '已授权' : '未授权', roleLabel: row.role === 'owner' ? '负责人' : '看板查看员',
    }))
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}
function find() {
  search.value = query.value.trim()
  page.value = 1
  load()
}
function open(action, row = null) {
  modal.value = action
  current.value = row
  draft.value = { account: isTenant ? 'owner' : '', password: '', ...(isTenant ? { name: '', sn: '' } : {}), ...(isAdmin ? { role: 'viewer' } : {}) }
  formError.value = notice.value = ''
}
async function save() {
  saving.value = true
  formError.value = ''
  try {
    if (modal.value === 'create') {
      await management(props.kind, 'POST', draft.value)
      page.value = 1
      search.value = query.value = ''
    } else if (modal.value === 'grant') {
      await management('tenants/' + current.value.sn + '/image-grant', 'PUT', { granted: !current.value.image_granted })
    } else {
      await management(props.kind + '/' + current.value.id + '/status', 'PUT', { status: current.value.status === 'active' ? 'disabled' : 'active' })
    }
    notice.value = verb.value + '成功。'
    modal.value = ''
    await load()
  } catch (e) { formError.value = e.message }
  finally { saving.value = false }
}
onMounted(load)
</script>
<template>
  <section class="panel">
    <div class="directory-tools">
      <form class="query" @submit.prevent="find"><ElInput v-model="query" :aria-label="'搜索' + noun" :placeholder="isTenant ? '搜索租户名称或编码' : '搜索账号'" maxlength="100" clearable />
        <ElButton native-type="submit" :disabled="busy">查询</ElButton></form>
      <ElButton type="primary" @click="open('create')">新增{{ noun }}</ElButton>
    </div>
    <p v-if="notice" role="status" class="success">{{ notice }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-else-if="busy" role="status">正在加载…</p>
    <CrudTable v-else :rows="rows" :columns="columns" row-key="id" :actions-width="isTenant ? 210 : 85" :empty-text="search ? '没有匹配的记录' : '暂无' + noun">
      <template #actions="{row}">
        <template v-if="isTenant && row.status === 'active'">
          <a :href="'/t/' + row.id + '/tenant'" target="_blank" rel="noopener">入口</a>
          <ElButton link @click="open('grant', row)">{{ row.image_granted ? '收回授权' : '开通生图' }}</ElButton>
        </template>
        <ElButton link :disabled="isAdmin && row.account === session.account" @click="open('status', row)">{{ row.status === 'active' ? '停用' : '启用' }}</ElButton>
      </template>
    </CrudTable>
    <div class="pagination">
      <span>共 {{ total }} 条 · 第 {{ page }} 页</span>
      <ElButton :disabled="busy || page <= 1" @click="page--; load()">上一页</ElButton>
      <ElButton :disabled="busy || page * 20 >= total" @click="page++; load()">下一页</ElButton>
    </div>
  </section>
  <ElDialog :model-value="!!modal" :title="verb" width="min(440px, 92vw)" :close-on-click-modal="!saving" :show-close="!saving" :close-on-press-escape="!saving" @update:model-value="value => { if (!value) modal = '' }" @closed="draft.password = ''">
    <form @submit.prevent="save">
      <template v-if="modal === 'create'">
        <template v-if="isTenant">
          <label for="site-name">租户名称</label><ElInput id="site-name" v-model="draft.name" required maxlength="120" />
          <label for="site-sn">租户编码</label><ElInput id="site-sn" v-model="draft.sn" required maxlength="63" pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?" placeholder="小写字母、数字或连字符" />
        </template>
        <label for="new-account">{{ isTenant ? '站主账号' : '账号' }}</label><ElInput id="new-account" v-model="draft.account" required maxlength="100" autocomplete="off" />
        <label for="new-password">初始密码</label><ElInput id="new-password" v-model="draft.password" type="password" required minlength="8" maxlength="72" autocomplete="new-password" />
        <template v-if="isAdmin">
          <label for="new-role">角色</label><select id="new-role" v-model="draft.role"><option value="viewer">看板查看员</option><option value="owner">负责人</option></select>
        </template>
      </template>
      <p v-else-if="current">确认对「{{ current.name || current.account }}」执行{{ verb }}？</p>
      <p v-if="formError" role="alert" class="error">{{ formError }}</p>
      <div class="actions"><ElButton :disabled="saving" @click="modal = ''">取消</ElButton>
        <ElButton type="primary" native-type="submit" :loading="saving">确认</ElButton></div>
    </form>
  </ElDialog>
</template>
