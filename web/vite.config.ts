import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// The production bundle is written into internal/webui/dist so the Go binary
// can embed it (go build -tags release). During development, run
// `rnd serve --no-auth --port 8765` and `npm run dev` (proxying /api there).
export default defineConfig({
  plugins: [react()],
  build: {
    outDir: '../internal/webui/dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1200,
  },
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8765',
        changeOrigin: true,
      },
    },
  },
});
