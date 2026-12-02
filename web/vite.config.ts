import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwind from '@tailwindcss/vite'

export default defineConfig({
  plugins: [react(), tailwind()],
  define: { __ECHOCAST_BUILD_TIME__: JSON.stringify(process.env.ECHOCAST_BUILD_TIME || 'development') },
})
