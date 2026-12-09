<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElButton, ElDialog, ElInput } from 'element-plus'
import { can, loadPrices, savePrice } from '../admin'
import CrudTable from '../components/CrudTable.vue'

const props = defineProps({ scope: String })
const platform = computed(() => props.scope === 'platform')
const columns = computed(() => [
  { prop: 'model', label: '模型', width: 140 },
  { prop: 'spec_code', label: '规格', width: 120 },
  ...(platform.value ? [{ prop: 'supply_points', label: '供货积分', width: 110 }] : []),
  { prop: 'retail_points', label: '零售积分', width: 110 },
])
const rows = ref([])
const draft = ref({})
const open = ref(false)
const loading = ref(true)
const saving = ref(false)
const error = ref('')
const editError = ref('')
const notice = ref('')
const pattern = '[0-9]{1,16}([.][0-9]{1,4})?'

async function reload() {
  loading.value = true
  error.value = ''
  try { rows.value = await loadPrices() }
  catch (e) { error.value = e.message }
  finally { loading.value = false }
}
onMounted(reload)

function edit(row) {
  draft.value = { ...row }
  open.value = true
  editError.value = notice.value = ''
}

async function save() {
  saving.value = true
  editError.value = ''
  const values = { retail_points: draft.value.retail_points }
  if (platform.value) values.supply_points = draft.value.supply_points
  try {
    await savePrice(draft.value.spec_id, values)
    open.value = false
    notice.value = '价格已保存。'
    await reload()
  } catch (e) { editError.value = e.message }
  finally { saving.value = false }
}
</script>
<template>
  <section class="panel">
    <div class="panel-head"><p>按模型规格设置每次生成的积分价格。</p><ElButton :loading="loading" @click="reload">刷新</ElButton></div>
    <p v-if="notice" role="status" class="success">{{ notice }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <p v-else-if="loading" role="status">正在加载规格…</p>
    <CrudTable v-else :rows="rows" :columns="columns" row-key="spec_id" empty-text="暂无启用的模型规格">
      <template #actions="{ row }"><ElButton v-if="can('image-prices-write')" link type="primary" @click="edit(row)">编辑</ElButton></template>
    </CrudTable>
  </section>
  <ElDialog v-model="open" title="编辑价格" width="min(440px, 92vw)" :close-on-click-modal="!saving" :close-on-press-escape="!saving" :show-close="!saving">
    <p>{{ draft.model }} · {{ draft.spec_code }}</p>
    <form @submit.prevent="save">
      <template v-if="platform">
        <label for="supply">供货积分</label>
        <ElInput id="supply" v-model="draft.supply_points" required :pattern="pattern" inputmode="decimal" />
      </template>
      <label for="retail">零售积分</label>
      <ElInput id="retail" v-model="draft.retail_points" required :pattern="pattern" inputmode="decimal" />
      <p v-if="editError" role="alert" class="error">{{ editError }}</p>
      <div class="actions"><ElButton :disabled="saving" @click="open = false">取消</ElButton>
        <ElButton type="primary" native-type="submit" :loading="saving">保存价格</ElButton></div>
    </form>
  </ElDialog>
</template>
