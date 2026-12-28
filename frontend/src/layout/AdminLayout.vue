<script setup>
import { ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElButton } from 'element-plus'
const props = defineProps({ name: String, area: String, account: String, version: String, items: Array, base: String, title: String })
defineEmits(['logout'])
const route = useRoute()
// Groups start collapsed; the group holding the current page opens itself.
const open = ref(new Set())
function syncOpen() {
  for (const item of props.items || []) {
    if (item.children?.some(child => route.path === props.base + '/' + child.key)) open.value.add(item.key)
  }
}
watch([() => route.path, () => props.items], syncOpen, { immediate: true })
function toggle(key) {
  if (open.value.has(key)) open.value.delete(key)
  else open.value.add(key)
}
</script>
<template>
  <div class="console">
    <aside>
      <div class="brand"><span class="mark" aria-hidden="true"></span> AGI Admin</div>
      <div class="site-name">{{ name }}</div>
      <nav aria-label="后台菜单">
        <template v-for="item in items" :key="item.key">
          <div v-if="item.children?.length" class="group">
            <button type="button" class="group-head" :aria-expanded="open.has(item.key)" @click="toggle(item.key)">
              <span>{{ item.label }}</span><span class="caret" :class="{ open: open.has(item.key) }" aria-hidden="true"></span>
            </button>
            <div v-show="open.has(item.key)" class="group-items">
              <RouterLink v-for="child in item.children" :key="child.key" :to="base + '/' + child.key">{{ child.label }}</RouterLink>
            </div>
          </div>
          <RouterLink v-else :to="base + '/' + item.key">{{ item.label }}</RouterLink>
        </template>
      </nav>
      <div v-if="version" class="version">版本 {{ version }}</div>
    </aside>
    <div class="workspace">
      <header>
        <span>{{ area }}</span>
        <div class="account"><span>{{ account }}</span><ElButton text @click="$emit('logout')">退出</ElButton></div>
      </header>
      <main class="content"><h1>{{ title }}</h1><slot /></main>
    </div>
  </div>
</template>

<style scoped>
.console { min-height: 100vh; display: grid; grid-template-columns: 216px minmax(0, 1fr); }
aside { background: #16362d; color: white; padding: 28px 16px; }
aside .brand, .site-name { margin: 0 12px; }
.version { margin: 20px 12px 0; font-size: 12px; color: #8fb3a4; }
.site-name { padding: 20px 0; font-size: 13px; color: #c0d5cc; overflow-wrap: anywhere; }
nav { display: grid; gap: 6px; }
nav a, .group-head { text-decoration: none; color: #d9e6df; padding: 12px 14px; border-radius: 6px; font-size: 14px; }
nav a:hover, nav a.router-link-active { color: white; background: #2c5345; }
.group-head { width: 100%; display: flex; align-items: center; justify-content: space-between; background: none; border: 0; cursor: pointer; font: inherit; text-align: left; }
.group-head:hover { color: white; background: #22463a; }
.caret { width: 7px; height: 7px; border-right: 2px solid currentColor; border-bottom: 2px solid currentColor; transform: rotate(-45deg); transition: transform .15s; }
.caret.open { transform: rotate(45deg); }
.group-items { display: grid; gap: 4px; margin: 4px 0 2px 12px; }
.group-items a { padding: 9px 12px; font-size: 13px; }
header { background: white; padding: 0 clamp(18px, 4vw, 48px); height: 62px; border-bottom: 1px solid #dce4df; display: flex; align-items: center; justify-content: space-between; font-size: 14px; }
.content { padding: clamp(18px, 4vw, 48px); max-width: 1280px; }
.account { display: flex; align-items: center; gap: 12px; }
@media (max-width: 720px) {
  .console { display: block; }
  aside { padding: 14px 18px; }
  aside .brand, .site-name { margin: 0; }
  .version { margin: 20px 12px 0; font-size: 12px; color: #8fb3a4; }
.site-name { padding: 8px 0; }
  nav { display: flex; flex-wrap: wrap; }
  nav a, .group-head { padding: 8px 12px; }
  .group { flex-basis: 100%; }
  .group-items { display: flex; flex-wrap: wrap; margin-left: 0; }
  header { height: 48px; }
}
</style>
