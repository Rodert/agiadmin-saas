<script setup>
import { ref } from 'vue'

// Password field with an eye toggle: hidden by default, click to reveal.
defineProps({
  id: { type: String, default: undefined },
  autocomplete: { type: String, default: 'current-password' },
  placeholder: { type: String, default: '' },
  minlength: { type: [String, Number], default: undefined },
  maxlength: { type: [String, Number], default: undefined },
  required: { type: Boolean, default: false },
})
const model = defineModel({ type: String, default: '' })
const visible = ref(false)
</script>

<template>
  <span class="u-password">
    <input :id="id" v-model="model" class="u-input" :type="visible ? 'text' : 'password'"
      :required="required" :minlength="minlength" :maxlength="maxlength"
      :autocomplete="autocomplete" :placeholder="placeholder" />
    <button type="button" class="u-password-eye" tabindex="-1"
      :aria-label="visible ? '隐藏密码' : '显示密码'" :title="visible ? '隐藏密码' : '显示密码'"
      @click="visible = !visible">
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true">
        <path d="M2 12s3.5-6.5 10-6.5S22 12 22 12s-3.5 6.5-10 6.5S2 12 2 12Z" />
        <circle cx="12" cy="12" r="3" />
        <path v-if="!visible" d="M4 4l16 16" />
      </svg>
    </button>
  </span>
</template>

<style scoped>
.u-password { position: relative; display: block; }
.u-password .u-input { width: 100%; box-sizing: border-box; padding-right: 40px; }
.u-password-eye {
  position: absolute; right: 6px; top: 50%; transform: translateY(-50%);
  display: inline-flex; align-items: center; justify-content: center;
  width: 30px; height: 30px; padding: 0; border: 0; background: transparent;
  color: inherit; opacity: .65; cursor: pointer;
}
.u-password-eye:hover { opacity: 1; }
</style>
