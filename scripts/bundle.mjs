import { build } from 'esbuild';
import { copyFile, mkdir, writeFile } from 'node:fs/promises';
const dir = 'internal/console/bundle';
await mkdir(dir, { recursive: true });
await build({
  entryPoints: ['cloud/dashboard.ts', 'cloud/monitor.ts'],
  bundle: true,
  format: 'esm',
  outExtension: { '.js': '.mjs' },
  outdir: dir,
  target: 'es2022',
  minify: true,
  external: ['cloudflare:*'],
});
for (const name of ['schema.sql', 'wrangler.jsonc', 'monitor.jsonc'])
  await copyFile('cloud/' + name, dir + '/' + name);

await writeFile('internal/console/dist/.keep', '');
