import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

const api = { target: process.env.API_TARGET || 'http://127.0.0.1:8080', changeOrigin: false }
export default defineConfig({
  plugins: [vue()],
  server: {
    proxy: { '^/v1/': api, '^/t/[1-9][0-9]*/v1/': api },
  },
})
