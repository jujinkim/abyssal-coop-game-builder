import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
export default defineConfig({
  plugins: [svelte()],
  build: {
    license: { fileName: 'web-licenses.txt' },
    outDir: '../internal/console/dist',
    emptyOutDir: true,
    assetsInlineLimit: 1024,
  },
  server: { host: '127.0.0.1' },
});
