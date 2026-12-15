import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig(({ mode }) => ({
  plugins: [react()],
  build: { outDir: 'dist' },
  server: {
    proxy: { '/api': loadEnv(mode, '.', 'VITE_').VITE_ROUTER_URL || 'https://192.168.1.1:8443' },
  },
}))
