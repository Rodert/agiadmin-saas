<script setup>
import { computed, onMounted, ref } from 'vue'
import { management } from '../admin'

// 平台后台「模型目录」：主流模型枚举目录只读查看。
// 枚举配置在代码文件 backend/internal/modelhub/catalog.go 中维护，
// 本页不提供编辑入口；增减模型改目录文件后随版本更新生效。
const entries = ref([])
const keyword = ref('')
const error = ref('')
const loading = ref(true)

const typeLabel = {
  chat: '对话', image: '生图', video: '视频', audio: '音频',
  embedding: '向量', rerank: '重排', other: '其他',
}

const filtered = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return entries.value
  return entries.value.filter((item) =>
    [item.vendor, item.series, item.app_type, item.note, ...(item.patterns || [])]
      .join(' ').toLowerCase().includes(kw))
})

// 按厂商分组，保持目录原顺序（顺序即识别优先级）。
const groups = computed(() => {
  const map = new Map()
  for (const item of filtered.value) {
    if (!map.has(item.vendor)) map.set(item.vendor, [])
    map.get(item.vendor).push(item)
  }
  return [...map.entries()].map(([vendor, items]) => ({ vendor, items }))
})

onMounted(async () => {
  try {
    entries.value = await management('model-catalog')
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
})
</script>
<template>
  <section class="panel">
    <div class="panel-head">
      <h2>模型目录</h2>
      <span class="muted">共 {{ entries.length }} 条枚举</span>
    </div>
    <p class="muted">
      主流厂商与模型系列的枚举目录，获取模型导入时按此目录自动识别对话/生图等类型（顺序即匹配优先级）。
      枚举配置在代码目录文件 <code>backend/internal/modelhub/catalog.go</code> 中维护，本页只读查看，暂不允许在后台修改；
      增减模型改目录文件后随版本更新生效。
    </p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <input v-model="keyword" class="field-select" type="search" placeholder="搜索厂商 / 系列 / 模型名模式" aria-label="搜索模型目录" />
    <p v-if="loading" role="status">正在加载模型目录…</p>
    <template v-else>
      <template v-for="group in groups" :key="group.vendor">
        <h3>{{ group.vendor }}</h3>
        <table class="simple-table">
          <thead>
            <tr><th>系列</th><th>模型名模式</th><th>匹配</th><th>类型</th><th>本系统支持</th><th>备注</th></tr>
          </thead>
          <tbody>
            <tr v-for="(item, index) in group.items" :key="group.vendor + index">
              <td>{{ item.series }}</td>
              <td class="key">{{ (item.patterns || []).join('、') }}</td>
              <td>{{ item.match === 'prefix' ? '前缀' : '包含' }}</td>
              <td>{{ typeLabel[item.app_type] || item.app_type }}</td>
              <td>
                <span class="tag" :class="{ 'tag-disabled': !item.supported }">
                  {{ item.supported ? '支持' : '暂不支持' }}
                </span>
              </td>
              <td class="muted">{{ item.note }}</td>
            </tr>
          </tbody>
        </table>
      </template>
      <p v-if="!groups.length" class="muted">没有匹配的枚举条目。</p>
    </template>
  </section>
</template>
