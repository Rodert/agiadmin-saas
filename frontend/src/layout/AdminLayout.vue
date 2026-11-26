<script setup>
import { ElButton } from 'element-plus'
defineProps({ name: String, area: String, account: String, items: Array, base: String, title: String })
defineEmits(['logout'])
</script>
<template>
  <div class="console">
    <aside>
      <div class="brand"><span class="mark" aria-hidden="true"></span> AGI Admin</div>
      <div class="site-name">{{ name }}</div>
      <nav aria-label="后台菜单">
        <RouterLink v-for="item in items" :key="item.key" :to="base + '/' + item.key">{{ item.label }}</RouterLink>
      </nav>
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
.site-name { padding: 20px 0; font-size: 13px; color: #c0d5cc; overflow-wrap: anywhere; }
nav { display: grid; gap: 6px; }
nav a { text-decoration: none; color: #d9e6df; padding: 12px 14px; border-radius: 6px; font-size: 14px; }
nav a:hover, nav a.router-link-active { color: white; background: #2c5345; }
header { background: white; padding: 0 clamp(18px, 4vw, 48px); height: 62px; border-bottom: 1px solid #dce4df; display: flex; align-items: center; justify-content: space-between; font-size: 14px; }
.content { padding: clamp(18px, 4vw, 48px); max-width: 1280px; }
.account { display: flex; align-items: center; gap: 12px; }
@media (max-width: 720px) {
  .console { display: block; }
  aside { padding: 14px 18px; }
  aside .brand, .site-name { margin: 0; }
  .site-name { padding: 8px 0; }
  nav { display: flex; flex-wrap: wrap; }
  nav a { padding: 8px 12px; }
  header { height: 48px; }
}
</style>
