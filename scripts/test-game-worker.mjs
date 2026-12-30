import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';
import { Miniflare, convertV4MiniflareOptions } from 'miniflare';
const mf = new Miniflare(
  convertV4MiniflareOptions({
    cf: false,
    modules: true,
    compatibilityDate: '2026-12-30',
    script: readFileSync(process.argv[2], 'utf8'),
    durableObjects: { GAMES: { className: 'GameSession', useSQLite: true } },
  }),
);
async function join(room) {
  const res = await mf.dispatchFetch('https://game.test/ws/' + room, {
    headers: { upgrade: 'websocket', origin: 'https://game.test' },
  });
  assert.equal(res.status, 101);
  const c = res.webSocket;
  const first = message(c);
  c.accept();
  return [c, await first];
}
function message(c) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(Error('socket timeout')), 4000);
    c.addEventListener(
      'message',
      (e) => {
        clearTimeout(timer);
        resolve(JSON.parse(e.data));
      },
      { once: true },
    );
  });
}
try {
  const [a, start] = await join('first');
  const [b, other] = await join('first');
  assert.ok(start.you && start.you !== other.you);
  const broadcast = message(b);
  a.send('2');
  assert.equal((await broadcast).state.score, 2);
  const [c, isolated] = await join('second');
  assert.deepEqual(isolated.state, {});
  const [d, restored] = await join('first');
  assert.equal(restored.state.score, 2);
  for (const ws of [a, b, c, d]) ws.close();
  const api = await mf.dispatchFetch('https://game.test/api', { method: 'POST', body: '3' });
  assert.deepEqual(await api.json(), { echo: 3 });
} finally {
  await mf.dispose();
}
