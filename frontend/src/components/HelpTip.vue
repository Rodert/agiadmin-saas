<script setup>
import { ElTooltip } from 'element-plus'
import { helpText } from '../help-texts'
defineProps({ textKey: { type: String, required: true } })
</script>
<template>
  <ElTooltip v-if="helpText(textKey)" :content="helpText(textKey)" placement="top" :trigger="['hover', 'click', 'focus']">
    <span class="help-tip" tabindex="0" role="button" aria-label="字段说明" @click.stop.prevent>?</span>
  </ElTooltip>
</template>
<style scoped>
.help-tip { display: inline-flex; align-items: center; justify-content: center; width: 15px; height: 15px; margin-left: 4px; border: 1px solid #9db3a8; border-radius: 50%; color: #586b65; font-size: 11px; font-weight: 400; line-height: 1; cursor: help; vertical-align: 2px; user-select: none; }
.help-tip:hover, .help-tip:focus { color: #0f5132; border-color: #0f5132; outline: none; }
</style>
