// This process runs inside the networkless container. The parent speaks
// JSON Lines on stdio. Only the host can authenticate outbound model calls.
import { createServer } from 'node:http';
import { createInterface } from 'node:readline';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import fs from 'node:fs';
import path from 'node:path';

const lines = createInterface({ input: process.stdin, crlfDelay: Infinity });
const pending = new Map();
const emit = (kind, fields = {}) => process.stdout.write(JSON.stringify({ kind, ...fields }) + '\n');
let started = false;
let serial = 0;
const server = createServer(async (req, res) => {
  const route = new URL(req.url, 'http://localhost').pathname;
  if (
    req.method !== 'POST' ||
    !['/v1/responses', '/v1/messages', '/v1/messages/count_tokens'].includes(route) ||
    pending.size >= 4
  ) {
    res.writeHead(403).end();
    return;
  }
  const chunks = [];
  let size = 0;
  for await (const chunk of req) {
    if ((size += chunk.length) > 12 * 1024 * 1024) {
      res.writeHead(413).end();
      return;
    }
    chunks.push(chunk);
  }
  const id = ++serial;
  pending.set(id, res);
  res.on('close', () => pending.delete(id));
  emit('request', {
    id,
    route,
    beta: req.headers['anthropic-beta'],
    data: Buffer.concat(chunks).toString('base64'),
  });
});

async function files(dir) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const name = path.join(dir, ent.name);
    if (ent.isSymbolicLink()) throw Error();
    if (ent.isDirectory()) await files(name);
    else {
      if (!ent.isFile() || fs.statSync(name).size > 25 * 1024 * 1024) throw Error();
      if (
        !emit('file', {
          name: path.relative('/work', name),
          data: fs.readFileSync(name).toString('base64'),
        })
      )
        await once(process.stdout, 'drain');
    }
  }
}

async function run(cfg) {
  fs.cpSync('/source', '/work', { recursive: true, force: true });
  const env = {
    ...process.env,
    HOME: '/tmp/home',
    CODEX_HOME: '/tmp/home/.codex',
    XDG_CONFIG_HOME: '/tmp/home/config',
    TMPDIR: '/tmp',
  };
  fs.mkdirSync(env.CODEX_HOME, { recursive: true });
  if (cfg.provider) {
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    const origin = 'http://127.0.0.1:' + server.address().port;
    if (cfg.provider === 'codex') {
      env.CODEX_API_KEY = 'local-inference-relay';
      env.OPENAI_API_KEY = 'local-inference-relay';
      cfg.args.push(
        '-c',
        'model_provider="acogb"',
        '-c',
        'model_providers.acogb={ name="ACOGB", base_url=' +
          JSON.stringify(origin + '/v1') +
          ', env_key="OPENAI_API_KEY", wire_api="responses", supports_websockets=false }',
      );
    } else if (cfg.provider === 'claude') {
      env.ANTHROPIC_BASE_URL = origin;
      env.ANTHROPIC_API_KEY = 'local-inference-relay';
    }
  }
  const child = spawn(cfg.program, cfg.args || [], {
    cwd: '/work',
    env,
    stdio: ['pipe', 'pipe', 'ignore'],
  });
  child.stdin.on('error', () => {});
  child.stdin.end(Buffer.from(cfg.input || '', 'base64'));
  child.stdout.on('data', (b) => emit('stdout', { data: b.toString('base64') }));
  const [code] = await once(child, 'close');
  if (code === 0 && !cfg.readOnly) await files('/work');
  emit('exit', { code: code ?? 1 });
  process.stdout.write('', () => process.exit(0));
}
lines.on('line', (line) => {
  const msg = JSON.parse(line);
  if (!started) {
    started = true;
    run(msg).catch(() => process.exit(1));
    return;
  }
  const res = pending.get(msg.id);
  if (!res) return;
  if (msg.kind === 'head')
    res.writeHead(msg.status, { 'content-type': msg.type, 'cache-control': 'no-cache' });
  else if (msg.kind === 'chunk') res.write(Buffer.from(msg.data, 'base64'));
  else if (msg.kind === 'end') res.end();
  else if (msg.kind === 'abort') res.destroy();
});
lines.on('close', () => process.exit(1));
