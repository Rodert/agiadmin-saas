<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElButton } from 'element-plus'
import { base, management, session } from '../admin'
import CrudTable from '../components/CrudTable.vue'

const props = defineProps({ scope: String })
const platform = computed(() => props.scope === 'platform')
const counts = ref(null)
const recent = ref([])
const busy = ref(false)
const error = ref('')
const directory = computed(() => platform.value ? 'tenants' : 'users')
const canList = computed(() => (session.value?.items || []).some(i => i.key === directory.value || i.children?.some(c => c.key === directory.value)))
const metrics = computed(() => [
  ...(platform.value ? [['租户总数', counts.value.tenants]] : []),
  [platform.value ? '平台用户' : '本站用户', counts.value.users],
  ['累计任务', counts.value.tasks], ['后台管理员', counts.value.admins],
])
const columns = computed(() => [
  { prop: 'id', label: 'ID', width: 65 },
  { prop: platform.value ? 'name' : 'account', label: platform.value ? '租户名称' : '用户账号', width: 150 },
  { prop: 'state', label: '状态', width: 80 },
])

async function load() {
  busy.value = true
  error.value = ''
  try {
    counts.value = await management('overview')
    if (canList.value) {
      const data = await management(directory.value)
      recent.value = data.items.slice(0, 5).map(row => ({ ...row, state: row.status === 'active' ? '启用' : '已停用' }))
    }
  } catch (e) { error.value = e.message }
  finally { busy.value = false }
}
onMounted(load)
</script>
<template>
  <p v-if="error" role="alert" class="error">{{ error }} <ElButton @click="load">重试</ElButton></p>
  <template v-if="counts">
    <div class="metrics">
      <article v-for="[label, value] in metrics" :key="label" class="metric"><span>{{ label }}</span><strong>{{ value }}</strong></article>
    </div>
    <section v-if="canList" class="panel">
      <div class="panel-head"><h2>{{ platform ? '最近开通的租户' : '最近注册的用户' }}</h2>
        <RouterLink :to="base + '/' + directory">查看全部</RouterLink></div>
      <CrudTable :rows="recent" :columns="columns" row-key="id" :empty-text="platform ? '尚未开通租户' : '本站暂无注册用户'" />
    </section>
  </template>
  <p v-else-if="busy" role="status">正在读取工作台…</p>
</template>
