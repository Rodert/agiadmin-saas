<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElDialog, ElInput, ElTree } from 'element-plus'
import CrudTable from '../components/CrudTable.vue'
import { can, management, refreshAccess } from '../admin'

const props = defineProps({ module: { type: String, required: true }, scope: String })

const definitions = {
  channels: {
    resource: 'channels', title: '模型渠道', columns: [{ prop: 'code', label: '渠道编码', width: 150 }, { prop: 'app_code', label: '应用', width: 100 }, { prop: 'provider_type', label: 'Provider', width: 140 }, { prop: 'endpoint', label: '地址' }, { prop: 'statusLabel', label: '状态', width: 80 }],
    fields: [['code', '渠道编码'], ['app_code', '应用编码'], ['provider_type', 'Provider 类型'], ['endpoint', '接口地址'], ['secret_ref', '密钥引用'], ['status', '状态', 'select', ['active', 'disabled']]],
  },
  roles: {
    resource: 'system/roles', title: '角色管理', columns: [
      { prop: 'code', label: '编码', width: 130 }, { prop: 'name', label: '名称', width: 150 },
      { prop: 'description', label: '说明' }, { prop: 'menuLabel', label: '菜单权限' }, { prop: 'statusLabel', label: '状态', width: 80 },
    ], fields: [
      ['code', '编码'], ['name', '名称'], ['description', '说明'], ['menu_keys', '菜单与操作', 'permissions'], ['status', '状态', 'select', ['active', 'disabled']],
    ],
  },
  menus: {
    resource: 'system/menus', title: '菜单管理', columns: [
      { prop: 'menu_key', label: '编码', width: 140 }, { prop: 'name', label: '名称', width: 140 },
      { prop: 'typeLabel', label: '类型', width: 80 }, { prop: 'parentLabel', label: '上级菜单', width: 120 },
      { prop: 'route_path', label: '路由' }, { prop: 'permission', label: '权限标识' }, { prop: 'sort', label: '排序', width: 70 }, { prop: 'statusLabel', label: '状态', width: 80 },
    ], fields: [
      ['menu_key', '编码'], ['name', '名称'], ['route_path', '路由'], ['icon', '图标'], ['permission', '权限标识'],
      ['parent_id', '上级菜单', 'parent'], ['menu_type', '类型', 'select', ['directory', 'menu', 'button']], ['sort', '排序', 'number'], ['visible', '显示', 'select', ['true', 'false']], ['status', '状态', 'select', ['active', 'disabled']],
    ],
  },
  departments: {
    resource: 'system/departments', title: '部门管理', columns: [
      { prop: 'name', label: '部门名称', width: 180 }, { prop: 'leader', label: '负责人', width: 120 }, { prop: 'phone', label: '联系电话' }, { prop: 'email', label: '邮箱' }, { prop: 'statusLabel', label: '状态', width: 80 },
    ], fields: [['name', '部门名称'], ['leader', '负责人'], ['phone', '联系电话'], ['email', '邮箱'], ['sort', '排序', 'number'], ['status', '状态', 'select', ['active', 'disabled']]],
  },
  posts: {
    resource: 'system/posts', title: '岗位管理', columns: [{ prop: 'code', label: '编码', width: 140 }, { prop: 'name', label: '岗位名称' }, { prop: 'sort', label: '排序', width: 80 }, { prop: 'statusLabel', label: '状态', width: 80 }],
    fields: [['code', '编码'], ['name', '岗位名称'], ['sort', '排序', 'number'], ['status', '状态', 'select', ['active', 'disabled']]],
  },
  dicts: {
    resource: 'system/dicts', title: '字典管理', columns: [{ prop: 'type_code', label: '类型编码', width: 160 }, { prop: 'name', label: '名称' }, { prop: 'remark', label: '说明' }, { prop: 'statusLabel', label: '状态', width: 80 }],
    fields: [['type_code', '类型编码'], ['name', '名称'], ['remark', '说明'], ['status', '状态', 'select', ['active', 'disabled']]],
  },
  configs: {
    resource: 'system/configs', title: '参数设置', columns: [{ prop: 'config_key', label: '参数键', width: 180 }, { prop: 'config_value', label: '参数值' }, { prop: 'value_type', label: '类型', width: 100 }, { prop: 'remark', label: '说明' }, { prop: 'statusLabel', label: '状态', width: 80 }],
    fields: [['config_key', '参数键'], ['config_value', '参数值', 'textarea'], ['value_type', '类型', 'select', ['string', 'number', 'boolean', 'json']], ['remark', '说明'], ['status', '状态', 'select', ['active', 'disabled']]],
  },
  notices: {
    resource: 'system/notices', title: '通知公告', columns: [{ prop: 'title', label: '标题', width: 220 }, { prop: 'notice_type', label: '类型', width: 100 }, { prop: 'statusLabel', label: '状态', width: 90 }, { prop: 'publish_at', label: '发布时间' }],
    fields: [['title', '标题'], ['content', '内容', 'textarea'], ['notice_type', '类型', 'select', ['notice', 'alert']], ['status', '状态', 'select', ['draft', 'published', 'disabled']]],
  },
  jobs: {
    resource: 'system/jobs', title: '定时任务', columns: [{ prop: 'job_key', label: '任务编码', width: 160 }, { prop: 'name', label: '名称' }, { prop: 'cron_expr', label: 'Cron' }, { prop: 'handler', label: '处理器' }, { prop: 'statusLabel', label: '状态', width: 90 }],
    fields: [['job_key', '任务编码'], ['name', '名称'], ['cron_expr', 'Cron 表达式'], ['handler', '处理器'], ['config_json', '配置 JSON', 'textarea'], ['status', '状态', 'select', ['running', 'paused', 'disabled']]],
  },
  'operation-logs': {
    resource: 'system/operation-logs', title: '操作日志', readonly: true, columns: [{ prop: 'account', label: '账号', width: 120 }, { prop: 'module', label: '模块', width: 140 }, { prop: 'method', label: '方法', width: 80 }, { prop: 'path', label: '路径' }, { prop: 'status_code', label: '状态', width: 70 }, { prop: 'duration_ms', label: '耗时(ms)', width: 90 }, { prop: 'created_at', label: '时间', width: 180 }],
  },
  'login-logs': {
    resource: 'system/login-logs', title: '登录日志', readonly: true, columns: [{ prop: 'account', label: '账号', width: 140 }, { prop: 'principal_type', label: '类型', width: 120 }, { prop: 'ip', label: 'IP', width: 140 }, { prop: 'successLabel', label: '结果', width: 80 }, { prop: 'message', label: '说明' }, { prop: 'created_at', label: '时间', width: 180 }],
  },
  'online-users': {
    resource: 'system/online-users', title: '在线用户', readonly: true, columns: [{ prop: 'account', label: '用户账号', width: 150 }, { prop: 'tenant_id', label: '租户 ID', width: 90 }, { prop: 'user_id', label: '用户 ID', width: 90 }, { prop: 'created_at', label: '登录时间', width: 180 }, { prop: 'expires_at', label: '过期时间', width: 180 }],
  },
  codegen: { resource: 'system/codegen', title: '代码生成', readonly: true, columns: [{ prop: 'name', label: '表名', width: 260 }, { prop: 'comment', label: '说明' }, { prop: 'created_at', label: '创建时间', width: 180 }] },
}

const definition = computed(() => definitions[props.module] || definitions.roles)
const rows = ref([])
const total = ref(0)
const page = ref(1)
const query = ref('')
const search = ref('')
const busy = ref(false)
const error = ref('')
const notice = ref('')
const dialog = ref(false)
const saving = ref(false)
const current = ref(null)
const draft = ref({})
const monitor = ref(null)

const menuOptions = ref([])
const menuTree = computed(() => {
  const nodes = new Map(menuOptions.value.map(menu => [menu.id, { ...menu, children: [] }]))
  const roots = []
  for (const node of nodes.values()) {
    const parent = nodes.get(node.parent_id)
    if (parent) parent.children.push(node)
    else roots.push(node)
  }
  return roots
})
const canEdit = computed(() => !definition.value.readonly && can(props.module + '-write'))

const displayColumns = computed(() => definition.value.columns.map(col => ({ ...col })))

function emptyDraft() {
  const result = {}
  for (const [key, , type, options] of definition.value.fields || []) {
    result[key] = type === 'select' ? options[0] : type === 'number' ? 0 : ''
  }
  if (props.module === 'roles') result.menu_keys = []
  if (props.module === 'menus') result.parent_id = null
  if (props.module === 'jobs') result.config_json = '{}'
  return result
}

function formatRow(row) {
  const result = { ...row }
  if (Array.isArray(result.menu_keys)) result.menuLabel = result.menu_keys.map(key => menuOptions.value.find(menu => menu.menu_key === key)?.name || key).join('、')
  result.statusLabel = result.status === 'active' ? '启用' : result.status === 'published' ? '已发布' : result.status === 'draft' ? '草稿' : result.status === 'running' ? '运行中' : result.status === 'paused' ? '已暂停' : '已停用'
  result.successLabel = result.success ? '成功' : '失败'
  result.typeLabel = { directory: '目录', menu: '页面', button: '按钮' }[result.menu_type] || result.menu_type || ''
  result.parentLabel = menuOptions.value.find(menu => menu.id === result.parent_id)?.name || '顶级'
  return result
}

async function load() {
  busy.value = true
  error.value = ''
  try {
    if (props.module === 'monitor') {
      monitor.value = await management('system/monitor')
      return
    }
    if (props.module === 'roles' || props.module === 'menus') {
      menuOptions.value = await management('system/menus/options')
    }
    const params = new URLSearchParams({ q: search.value, page: String(page.value) })
    const response = await management(definition.value.resource + '?' + params)
    if (Array.isArray(response)) {
      rows.value = response.map(formatRow)
      total.value = rows.value.length
    } else {
      rows.value = (response.items || []).map(formatRow)
      total.value = response.total || 0
    }
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}

function find() {
  search.value = query.value.trim()
  page.value = 1
  load()
}

function openCreate() {
  current.value = null
  draft.value = emptyDraft()
  dialog.value = true
  notice.value = ''
}

function openEdit(row) {
  current.value = row
  draft.value = { ...row }
  if (props.module === 'roles') draft.value.menu_keys = [...(row.menu_keys || [])]
  if (props.module === 'menus') draft.value.visible = String(row.visible)
  dialog.value = true
  notice.value = ''
}

function payload() {
  const result = Object.fromEntries(definition.value.fields.map(([key]) => [key, draft.value[key]]))
  if (props.module === 'menus') {
    result.visible = result.visible !== 'false'
    if (result.parent_id == null || result.parent_id === '') delete result.parent_id
  }
  return result
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    const resource = definition.value.resource
    await management(current.value ? resource + '/' + current.value.id : resource, current.value ? 'PUT' : 'POST', payload())
    dialog.value = false
    notice.value = '保存成功。'
    if (props.module === 'roles' || props.module === 'menus') await refreshAccess()
    await load()
  } catch (e) { error.value = e.message }
  finally { saving.value = false }
}

async function revoke(row) {
  try {
    await management('system/online-users/' + row.session_id + '/revoke', 'POST', {})
    notice.value = '会话已撤销。'
    await load()
  } catch (e) { error.value = e.message }
}

onMounted(load)
</script>

<template>
  <section v-if="module === 'monitor'" class="panel">
    <div class="panel-head"><p>当前作用域的运行摘要。</p><ElButton @click="load">刷新</ElButton></div>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <div v-else-if="monitor" class="metrics">
      <article class="metric"><span>数据库</span><strong>{{ monitor.database ? '正常' : '异常' }}</strong></article>
      <article class="metric"><span>Redis</span><strong>{{ monitor.redis ? '正常' : '异常' }}</strong></article>
      <article class="metric"><span>数据表</span><strong>{{ monitor.tables }}</strong></article>
      <article class="metric"><span>用户</span><strong>{{ monitor.users }}</strong></article>
      <article class="metric"><span>任务</span><strong>{{ monitor.tasks }}</strong></article>
      <article class="metric"><span>操作日志</span><strong>{{ monitor.operation_logs }}</strong></article>
    </div>
    <p v-else role="status">正在读取监控数据…</p>
  </section>

  <section v-else class="panel">
    <div class="directory-tools">
      <form class="query" @submit.prevent="find"><ElInput v-model="query" :placeholder="'搜索' + definition.title" clearable /><ElButton native-type="submit" :disabled="busy">查询</ElButton></form>
      <ElButton v-if="canEdit" type="primary" @click="openCreate">新增</ElButton>
    </div>
    <p v-if="notice" role="status" class="success">{{ notice }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-else-if="busy" role="status">正在加载…</p>
    <CrudTable v-else :rows="rows" :columns="displayColumns" row-key="id" :empty-text="'暂无' + definition.title">
      <template #actions="{row}">
        <ElButton v-if="canEdit && props.module !== 'online-users'" link type="primary" @click="openEdit(row)">编辑</ElButton>
        <ElButton v-if="props.module === 'online-users' && can('online-users-revoke')" link type="danger" @click="revoke(row)">强制下线</ElButton>
      </template>
    </CrudTable>
    <div v-if="!['codegen'].includes(module)" class="pagination"><span>共 {{ total }} 条 · 第 {{ page }} 页</span><ElButton :disabled="busy || page <= 1" @click="page--; load()">上一页</ElButton><ElButton :disabled="busy || page * 20 >= total" @click="page++; load()">下一页</ElButton></div>
  </section>

  <ElDialog destroy-on-close v-if="canEdit" v-model="dialog" :title="current ? '编辑' + definition.title : '新增' + definition.title" width="min(560px, 92vw)" :close-on-click-modal="!saving" :show-close="!saving">
    <form class="system-form" @submit.prevent="save">
      <template v-for="field in definition.fields" :key="field[0]">
        <label :for="'system-' + field[0]">{{ field[1] }}</label>
        <ElTree v-if="field[2] === 'permissions'" aria-label="菜单与操作" :data="menuTree" node-key="menu_key" :props="{ label: 'name' }"
          show-checkbox check-strictly :default-checked-keys="draft.menu_keys" @check="(_, state) => draft.menu_keys = state.checkedKeys" />
        <select v-else-if="field[2] === 'parent'" :id="'system-' + field[0]" v-model="draft.parent_id">
          <option :value="null">顶级菜单</option>
          <option v-for="menu in menuOptions.filter(m => m.menu_type !== 'button' && m.id !== current?.id)" :key="menu.id" :value="menu.id">{{ menu.name }}</option>
        </select>
        <select v-else-if="field[2] === 'select'" :id="'system-' + field[0]" v-model="draft[field[0]]"><option v-for="option in field[3]" :key="option" :value="option">{{ option }}</option></select>
        <input v-else-if="field[2] === 'number'" :id="'system-' + field[0]" v-model.number="draft[field[0]]" type="number" />
        <textarea v-else-if="field[2] === 'textarea'" :id="'system-' + field[0]" v-model="draft[field[0]]" rows="4" />
        <ElInput v-else :disabled="!!current && ['code', 'menu_key'].includes(field[0]) && ['roles', 'menus'].includes(module)" :id="'system-' + field[0]" v-model="draft[field[0]]" />
      </template>
      <p v-if="error" role="alert" class="error">{{ error }}</p>
      <div class="actions"><ElButton :disabled="saving" @click="dialog = false">取消</ElButton><ElButton type="primary" native-type="submit" :loading="saving">保存</ElButton></div>
    </form>
  </ElDialog>
</template>
