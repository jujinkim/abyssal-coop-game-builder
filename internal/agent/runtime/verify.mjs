import fs from 'node:fs';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
function check(args, input) {
  const p = spawnSync(process.execPath, args, {
    input,
    stdio: ['pipe', 'ignore', 'ignore'],
    timeout: 50000,
  });
  if (p.status !== 0) throw Error('Test failed');
}
if (fs.existsSync('build.mjs')) check(['build.mjs']);
check(['test.mjs']);
if (!fs.statSync('public/index.html').isFile()) throw Error('Missing entry');
if (fs.existsSync('server.mjs')) {
  check(['--check', 'server.mjs']);
  const game = await import('file:///work/server.mjs');
  if (typeof game.update !== 'function' && typeof game.api !== 'function')
    throw Error('Missing server API');
}
function validate(dir) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const name = path.join(dir, ent.name);
    if (ent.isDirectory()) validate(name);
    else if (/\.m?js$/.test(ent.name)) check(['--input-type=module', '--check'], fs.readFileSync(name));
    else if (ent.name.endsWith('.html')) {
      const html = fs.readFileSync(name, 'utf8');
      if (ent.name === 'index.html' && !/<(html|body|canvas|main|div|script)\b/i.test(html))
        throw Error('Empty page');
      for (const [, attrs, code] of html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script\s*>/gi)) {
        if (!/\bsrc=|\btype=["'](?:application\/json|importmap)/i.test(attrs))
          check(['--input-type=module', '--check'], code);
      }
    }
  }
}
validate('public');
