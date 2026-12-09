<script setup>
import { ElTable, ElTableColumn } from 'element-plus'
defineProps({ rows: Array, columns: Array, rowKey: String, emptyText: String, actionsWidth: { type: Number, default: 96 } })
</script>
<template>
  <ElTable :data="rows" :row-key="rowKey" :empty-text="emptyText || '暂无记录'">
    <ElTableColumn v-for="col in columns" :key="col.prop" :prop="col.prop" :label="col.label" :min-width="col.width" :show-overflow-tooltip="!!col.tooltip" />
    <ElTableColumn v-if="$slots.actions" label="操作" :width="actionsWidth" align="right">
      <template #default="{ row }"><slot name="actions" :row="row" /></template>
    </ElTableColumn>
  </ElTable>
</template>
