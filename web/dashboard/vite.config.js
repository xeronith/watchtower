import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// In development `npm run dev` proxies the API to a collector running on
// localhost:9110. In production nginx serves the built files and proxies /api/.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:9110',
      '/healthz': 'http://127.0.0.1:9110',
      '/v1': 'http://127.0.0.1:9110',
    },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
  },
});
