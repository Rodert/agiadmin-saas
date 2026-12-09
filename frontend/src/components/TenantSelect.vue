<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElButton } from 'element-plus'
import { domainStatusLabel, loadAllTenants } from '../admin'

// Shared tenant picker: shows 名称 + 编码 (+ domain state), value is tenant id.
// Used by commerce (上分/年费/兑换码) and domain management.
const props = defineProps({
  modelValue: { type: [String, Number], default: '' },
  placeholder: { type: String, default: '请选择租户' },
  allowEmpty: { type: String, default: '' }, // label for the empty option, if any
  disabled: Boolean,
})
const emit = defineEmits(['update:modelValue', 'change'])
const tenants = ref([])
const loading = ref(true)
const error = ref('')

const selected = computed(() => tenants.value.find(t => String(t.id) === String(props.modelValue)) || null)

function label(tenant) {
  const domain = tenant.domain_status
    ? ' · ' + domainStatusLabel(tenant.domain_status) + (tenant.primary_host ? ' ' + tenant.primary_host : '')
    : ''
  return `${tenant.name}（${tenant.sn}）${domain}`
}

async function reload() {
  loading.value = true
  error.value = ''
  try {
    tenants.value = await loadAllTenants()
    emit('change', selected.value)
  } catch (e) { error.value = e.message }
  finally { loading.value = false }
}

function onChange(event) {
  emit('update:modelValue', event.target.value)
  emit('change', tenants.value.find(t => String(t.id) === event.target.value) || null)
}

onMounted(reload)
defineExpose({ reload, tenants })
</script>
<template>
  <span class="tenant-select">
    <select class="field-select" :value="modelValue" :disabled="disabled || loading" aria-label="选择租户" @change="onChange">
      <option value="">{{ loading ? '正在加载租户…' : (allowEmpty || placeholder) }}</option>
      <option v-for="tenant in tenants" :key="tenant.id" :value="String(tenant.id)">{{ label(tenant) }}</option>
    </select>
    <span v-if="error" class="error">{{ error }} <ElButton link type="primary" @click="reload">重试</ElButton></span>
    <span v-else-if="!loading && !tenants.length" class="muted">暂无租户，请先在租户管理中新增。</span>
  </span>
</template>
<style scoped>
.tenant-select { display: grid; gap: 6px; }
.muted { color: #586b65; font-size: 13px; }
</style>
