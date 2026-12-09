<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElInput } from 'element-plus'
import { management } from '../admin'
import CrudTable from '../components/CrudTable.vue'
import PageSizeSelect from '../components/PageSizeSelect.vue'

// 租户存储（平台后台）: each tenant's storage config status, usage and
// retention setting. OSS transfer is not wired yet and no credential
// is stored, so the OSS column reports 未接线 and never a secret.
// Viewing is audited server-side (content_access_log).
// GET /v1/admin/tenant-storage?q=&page=&page_size=
const rows = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const search = ref('')
const loading = ref(true)
const error = ref('')

const gib = (bytes) => bytes == null ? '—' : (bytes / 1073741824).toFixed(2) + ' GiB'
const displayRows = computed(() => rows.value.map(r => ({
  ...r,
  tenantLabel: `${r.tenant_name}（${r.tenant_sn}）`,
  configLabel: r.config_status === 'configured' ? '已配置' : '默认（未单独配置）',
  usageLabel: `${gib(r.used_bytes)} / ${gib(r.quota_bytes)}` +
    (r.usage_percent == null ? '' : `（${r.usage_percent.toFixed(1)}%）`),
  retentionLabel: r.retention_days + ' 天' + (r.cleanup_enabled ? '' : '（清理未运行）'),
  assetsLabel: `共 ${r.assets_total}，待转存 ${r.assets_pending_transfer}，失败 ${r.assets_failed_transfer}`,
  ossLabel: r.oss?.status === 'not_wired' ? '未接线' : (r.oss?.status || '—'),
  secretLabel: r.oss?.secret_configured ? (r.oss.access_key_masked || '已配置（掩码）') : '未配置',
})))
const pages = computed(() => Math.max(1, Math.ceil(total.value / pageSize.value)))

async function load() {
  loading.value = true
  error.value = ''
  const params = new URLSearchParams({ page: String(page.value), page_size: String(pageSize.value) })
  if (search.value.trim()) params.set('q', search.value.trim())
  try {
    const data = await management('tenant-storage?' + params)
    rows.value = data.items || []
    total.value = data.total || 0
  } catch (e) { error.value = e.message }
  finally { loading.value = false }
}
function searchNow() { page.value = 1; load() }
function turn(delta) {
  page.value = Math.min(pages.value, Math.max(1, page.value + delta))
  load()
}
onMounted(load)
</script>
<template>
  <section class="panel">
    <div class="panel-head">
      <p>各租户存储配额、占用与保留期设置。资产转存 OSS 尚未接线，密钥不回显；查看记录审计日志。</p>
      <ElButton :loading="loading" @click="load">刷新</ElButton>
    </div>
    <form class="search-row" @submit.prevent="searchNow">
      <ElInput v-model="search" placeholder="搜索租户名称或编码" clearable />
      <ElButton native-type="submit" type="primary" :loading="loading">搜索</ElButton>
    </form>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-else-if="loading && !rows.length" role="status">正在读取租户存储…</p>
    <CrudTable v-else :rows="displayRows" row-key="tenant_id" empty-text="暂无租户"
      :columns="[
        { prop: 'tenantLabel', label: '租户' }, { prop: 'tenant_status', label: '状态' },
        { prop: 'configLabel', label: '配置状态' }, { prop: 'usageLabel', label: '占用 / 配额' },
        { prop: 'retentionLabel', label: '保留期' }, { prop: 'assetsLabel', label: '资产' },
        { prop: 'ossLabel', label: 'OSS' }, { prop: 'secretLabel', label: '密钥' },
      ]" />
    <div class="pagination">
      <span>共 {{ total }} 个租户，第 {{ page }} / {{ pages }} 页</span>
      <PageSizeSelect v-model="pageSize" :disabled="loading" @change="page = 1; load()" />
      <ElButton :disabled="page <= 1 || loading" @click="turn(-1)">上一页</ElButton>
      <ElButton :disabled="page >= pages || loading" @click="turn(1)">下一页</ElButton>
    </div>
  </section>
</template>
<style scoped>
.search-row { display: flex; gap: 10px; margin-bottom: 16px; }
.search-row .el-input { max-width: 320px; }
</style>
