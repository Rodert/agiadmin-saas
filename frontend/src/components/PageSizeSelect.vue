<script setup>
// 每页条数选择框：默认 20，可选 20/50/100/200。切换后由父组件
// 重置到第 1 页并重新查询。
defineProps({
  modelValue: { type: Number, default: 20 },
  disabled: { type: Boolean, default: false },
})
const emit = defineEmits(['update:modelValue', 'change'])
function onChange(event) {
  const value = Number(event.target.value)
  emit('update:modelValue', value)
  emit('change', value)
}
</script>
<template>
  <label class="page-size-select">每页
    <select :value="modelValue" :disabled="disabled" aria-label="每页条数" @change="onChange">
      <option v-for="size in [20, 50, 100, 200]" :key="size" :value="size">{{ size }} 条</option>
    </select>
  </label>
</template>
<style scoped>
.page-size-select { display: inline-flex; gap: 6px; align-items: center; font-size: 14px; color: #536960; }
.page-size-select select { height: 32px; border: 1px solid #c8d4cf; border-radius: 4px; background: #fff; padding: 0 8px; font: inherit; color: inherit; }
</style>
