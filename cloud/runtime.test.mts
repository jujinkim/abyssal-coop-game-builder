// Exercise deployed module code on workerd. All provider calls stay in-process.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createHmac, createHash } from 'node:crypto';
import { exportJWK, generateKeyPair, SignJWT } from 'jose';
import { Miniflare, convertV4MiniflareOptions, Response as EdgeResponse } from 'miniflare';
import { build } from 'esbuild';

async function bundle(path: string) {
  const result = await build({
    entryPoints: [path],
    write: false,
    bundle: true,
    format: 'esm',
    target: 'es2022',
  });
  return result.outputFiles[0].text;
}

test('D1, authenticated heartbeat, OAuth, room actions and independent monitor', async () => {
  const key = 'synthetic-role-key';
  const owner = createHmac('sha256', key).update('discord:123').digest('hex');
  const notifications: string[] = [];
  let allow = true;
  const { publicKey, privateKey } = await generateKeyPair('RS256');
  const jwk = await exportJWK(publicKey);
  let tgAllowed = true,
    challenge = '',
    audience = '12345';
  const mock = async (req: Request) => {
    const url = new URL(req.url);
    if (url.host === 'oauth.telegram.org') {
      if (url.pathname === '/.well-known/jwks.json')
        return EdgeResponse.json({ keys: [{ ...jwk, kid: 'fixture', alg: 'RS256' }] });
      if (url.pathname === '/token') {
        const body = new URLSearchParams(await req.text());
        if (createHash('sha256').update(body.get('code_verifier')!).digest('base64url') !== challenge)
          return EdgeResponse.json({}, { status: 400 });
        const jwt = await new SignJWT({ id: 777, name: 'Private profile' })
          .setProtectedHeader({ alg: 'RS256', kid: 'fixture' })
          .setIssuedAt()
          .setExpirationTime('60s')
          .setAudience(audience)
          .setIssuer('https://oauth.telegram.org')
          .setSubject('ignored')
          .sign(privateKey);
        return EdgeResponse.json({ id_token: jwt });
      }
    }
    if (url.pathname.endsWith('/getChatMember')) {
      const body = (await req.json()) as { chat_id: string; user_id: number };
      const canSee = tgAllowed && body.chat_id === '-987' && body.user_id === 777;
      return EdgeResponse.json({ ok: true, result: { status: canSee ? 'member' : 'left' } });
    }
    if (url.pathname.endsWith('/sendMessage')) return EdgeResponse.json({ ok: true });
    if (url.pathname.endsWith('/messages')) {
      const body = (await req.json()) as { content: string };
      notifications.push(body.content);
      return EdgeResponse.json({});
    }
    if (url.pathname.endsWith('/oauth2/token'))
      return EdgeResponse.json({ access_token: 'for-testing' });
    if (url.pathname.endsWith('/users/@me'))
      return EdgeResponse.json({ id: '123', username: 'not-for-display' });
    if (url.pathname.endsWith('/members/123')) return EdgeResponse.json({ roles: ['10'] });
    if (url.pathname.endsWith('/guilds/789'))
      return EdgeResponse.json({
        id: '789',
        owner_id: '321',
        roles: [{ id: '789', permissions: '1024' }],
      });
    if (url.pathname.endsWith('/channels/456'))
      return EdgeResponse.json({
        guild_id: '789',
        type: 0,
        permission_overwrites: allow ? [] : [{ id: '789', type: 0, allow: '0', deny: '1024' }],
      });
    throw Error('Unexpected provider call');
  };
  const bots = JSON.stringify({ discord: 'synthetic-credential', telegram: 'tg-credential' });
  const mf = new Miniflare(
    convertV4MiniflareOptions({
      cf: false,
      workers: [
        {
          name: 'dash',
          modules: true,
          script: await bundle('cloud/dashboard.ts'),
          compatibilityDate: '2026-12-30',
          d1Databases: { DB: 'test-db' },
          bindings: {
            SESSION_KEY: 'temporary-session',
            SYNC_TOKEN: 'test-sync',
            ACCOUNT_KEY: key,
            BOT_KEYS: bots,
            LOGIN: JSON.stringify({
              discord: { client: 'abc', secret: 'synthetic-secret' },
              telegram: { client: '12345', secret: 'tg-secret' },
            }),
          },
          outboundService: mock,
        },
        {
          name: 'watch',
          modules: true,
          script: await bundle('cloud/monitor.ts'),
          compatibilityDate: '2026-12-30',
          d1Databases: { DB: 'test-db' },
          bindings: { BOT_KEYS: bots },
          outboundService: mock,
        },
      ],
    }),
  );
  try {
    const db = await mf.getD1Database('DB', 'dash');
    const schema = await readFile('cloud/schema.sql', 'utf8');
    for (const q of schema.split(';')) if (q.trim()) await db.prepare(q.trim()).run();
    const watch = await mf.getWorker('watch');
    const origin = 'https://dash.test';
    const request = (path: string, init: RequestInit = {}) =>
      mf.dispatchFetch(origin + '/api/' + path, { redirect: 'manual', ...init });
    assert.equal((await request('state')).status, 401);
    const links = [
      { platform: 'discord', channel: '456', guild: '789' },
      { platform: 'telegram', channel: '-987' },
    ];
    const publicData = {
      rooms: [
        { id: 'r', name: 'Visible', projects: [{ id: 'p' }] },
        { id: 's', name: 'Private', projects: [] },
      ],
      health: { chat: 'ok' },
    };
    const sync = (token: string, ack: string[] = []) =>
      request('sync', {
        method: 'POST',
        headers: { Authorization: 'Bearer ' + token, 'content-type': 'application/json' },
        body: JSON.stringify({
          snapshot: publicData,
          access: {
            admins: [],
            rooms: [
              { id: 'r', links, owners: [owner], language: 'en', interval: 20 },
              { id: 's', links: [] },
            ],
          },
          ack,
        }),
      });
    assert.equal((await sync('wrong')).status, 401);
    assert.equal((await sync('test-sync')).status, 200);
    const login = await request('login/discord');
    const cookie = login.headers.get('set-cookie')!.split(';')[0];
    const state = new URL(login.headers.get('location')!).searchParams.get('state')!;
    const callback = await request('callback/discord?code=local&state=' + state, {
      headers: { cookie },
    });
    assert.equal(callback.headers.get('location'), '/');
    const session = callback.headers.get('set-cookie')!.split(';')[0];
    const status = await request('state', { headers: { cookie: session } });
    assert.equal(status.status, 200);
    const visible = (await status.json()) as { seen: number; rooms: { id: string; role: number }[] };
    assert.deepEqual(
      visible.rooms.map((r) => [r.id, r.role]),
      [['r', 2]],
    );
    for (const text of ['not-for-display', '123', 'synthetic-credential', 'Private']) {
      assert.equal(JSON.stringify(visible.rooms).includes(text), false);
    }
    const action = (room: string, source = origin) =>
      request('action', {
        method: 'POST',
        headers: { cookie: session, origin: source, 'content-type': 'application/json' },
        body: JSON.stringify({ kind: 'pause', room, project: 'p' }),
      });
    assert.equal((await action('s')).status, 403);
    assert.equal((await action('r', 'https://untrusted.invalid')).status, 403);
    assert.equal((await action('r')).status, 202);
    const commands = (await (await sync('test-sync')).json()) as {
      actions: { id: string; kind: string }[];
    };
    assert.equal(commands.actions[0]?.kind, 'pause');
    assert.deepEqual(await (await sync('test-sync', [commands.actions[0].id])).json(), { actions: [] });
    allow = false;
    assert.equal((await request('state', { headers: { cookie: session } })).status, 403);
    const tg = await request('login/telegram');
    const params = new URL(tg.headers.get('location')!).searchParams;
    challenge = params.get('code_challenge')!;
    assert.equal(params.get('code_challenge_method'), 'S256');
    const finish = (s: string) =>
      request('callback/telegram?code=fake&state=' + s, {
        headers: { cookie: tg.headers.get('set-cookie')!.split(';')[0] },
      });
    assert.equal((await finish('wrong')).headers.get('location'), '/?auth=expired');
    audience = '00000';
    assert.equal((await finish(params.get('state')!)).headers.get('location'), '/?auth=failed');
    audience = '12345';
    const tgSession = await finish(params.get('state')!);
    assert.equal(tgSession.headers.get('location'), '/');
    const tgCookie = tgSession.headers.get('set-cookie')!.split(';')[0];
    const tgState = await request('state', { headers: { cookie: tgCookie } });
    assert.equal(tgState.status, 200);
    const stateBody = (await tgState.json()) as { rooms: { id: string; role: number }[] };
    assert.deepEqual(
      stateBody.rooms.map((r) => [r.id, r.role]),
      [['r', 0]],
    );
    assert.equal(JSON.stringify(stateBody).includes('Private profile'), false);
    assert.equal(
      (
        await request('action', {
          method: 'POST',
          headers: { cookie: tgCookie, origin, 'content-type': 'application/json' },
          body: JSON.stringify({ room: 'r', kind: 'pause', project: 'p' }),
        })
      ).status,
      403,
    );
    tgAllowed = false;
    assert.equal((await request('state', { headers: { cookie: tgCookie } })).status, 403);
    const scheduled = async (offset: number) =>
      watch.scheduled({ scheduledTime: (visible.seen + offset) * 1000, cron: '* * * * *' });
    await scheduled(89);
    assert.equal(notifications.length, 0);
    await scheduled(90);
    assert.equal(notifications.length, 1);
    await scheduled(180);
    assert.equal(notifications.length, 1);
    await scheduled(1290);
    assert.equal(notifications.length, 2);
    await db
      .prepare('UPDATE current_state SET seen=?')
      .bind(visible.seen + 1300)
      .run();
    await scheduled(1320);
    assert.equal(notifications.length, 3);
    assert.match(notifications[2], /recovered/);
  } finally {
    await mf.dispose();
  }
});
