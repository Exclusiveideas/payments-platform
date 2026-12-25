import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [react()],
  // Keep fonts as files: our security rules don't allow them inside the CSS.
  build: { assetsInlineLimit: 0 },
  // "npm run dev" shows the pages, and sends API calls to the Go app.
  server: { proxy: { '/public': 'http://localhost:8080', '/v1': 'http://localhost:8080' } },
})
