<script setup>
import { computed, ref, watch } from 'vue'

// Searchable dropdown: type to filter by label, pick from the list.
// The value is always a picked option value, never hand-typed text/ID.
const props = defineProps({
  modelValue: { type: [String, Number], default: '' },
  options: { type: Array, default: () => [] }, // [{ value, label, sublabel }]
  placeholder: { type: String, default: '请选择' },
  emptyLabel: { type: String, default: '全部' },
  disabled: Boolean,
})
const emit = defineEmits(['update:modelValue', 'change'])
const query = ref('')
const open = ref(false)
const selected = computed(() => props.options.find(o => String(o.value) === String(props.modelValue)) || null)
const visible = computed(() => {
  const text = query.value.trim().toLowerCase()
  const list = text
    ? props.options.filter(o => (o.label + ' ' + (o.sublabel || '')).toLowerCase().includes(text))
    : props.options
  return list.slice(0, 100)
})

watch(selected, (option) => { if (!open.value) query.value = option ? option.label : '' }, { immediate: true })

function onFocus() {
  open.value = true
  query.value = ''
}
function onBlur() {
  // Delay so a click on an option registers first.
  setTimeout(() => {
    open.value = false
    query.value = selected.value ? selected.value.label : ''
  }, 150)
}
function onInput() {
  // Typing a new search invalidates the previous pick until reselected.
  if (selected.value && query.value !== selected.value.label) {
    emit('update:modelValue', '')
    emit('change', null)
  }
}
function pick(option) {
  emit('update:modelValue', option ? String(option.value) : '')
  emit('change', option)
  query.value = option ? option.label : ''
  open.value = false
}
</script>
<template>
  <span class="search-select">
    <input v-model="query" class="field-select" :placeholder="selected ? selected.label : placeholder"
      :disabled="disabled" autocomplete="off" @focus="onFocus" @blur="onBlur" @input="onInput" />
    <ul v-if="open && !disabled" class="options" role="listbox">
      <li role="option" @mousedown.prevent="pick(null)">{{ emptyLabel }}</li>
      <li v-for="option in visible" :key="option.value" role="option"
        :class="{ current: String(option.value) === String(modelValue) }" @mousedown.prevent="pick(option)">
        {{ option.label }}<span v-if="option.sublabel" class="sub"> {{ option.sublabel }}</span>
      </li>
      <li v-if="!visible.length" class="muted">没有匹配的选项</li>
    </ul>
  </span>
</template>
<style scoped>
.search-select { position: relative; display: block; }
.options {
  position: absolute; z-index: 20; top: calc(100% + 4px); left: 0; right: 0;
  max-height: 260px; overflow: auto; margin: 0; padding: 6px; list-style: none;
  background: #fff; border: 1px solid #c8d4cf; border-radius: 8px; box-shadow: 0 10px 30px #1533291f;
  font-size: 14px; font-weight: 400;
}
.options li { padding: 8px 10px; border-radius: 6px; cursor: pointer; overflow-wrap: anywhere; }
.options li:hover, .options li.current { background: #eef6f2; }
.options .sub { color: #586b65; font-size: 12px; }
.options .muted { color: #586b65; cursor: default; }
</style>
