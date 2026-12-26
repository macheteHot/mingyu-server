import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// The Go server owns /api. During `npm run dev` the Vite dev server forwards
// those paths to the Go process, so the browser still sees one origin and
// session cookies work without CORS.
export default defineConfig({
  plugins: [react()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:4533',
      '/logout': 'http://127.0.0.1:4533',
      '/healthz': 'http://127.0.0.1:4533',
      '/.well-known': 'http://127.0.0.1:4533',
    },
  },
})
