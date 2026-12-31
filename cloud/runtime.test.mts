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
  const lookups: string[] = [];
  let allow = true;
  const { publicKey, privateKey } = await generateKeyPair('RS256');
  const jwk = await exportJWK(publicKey);
  let tgAllowed = true,
    challenge = '',
    audience = '12345';
  const mock = async (req: Request) => {
    const url = new URL(req.url);
    if (/\/(guilds|channels)\//.test(url.pathname) && req.method === 'GET') lookups.push(url.pathname);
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
    const accessRooms = [
      { id: 'r', links, owners: [owner], language: 'en', interval: 20 },
      { id: 's', links: [] },
    ];
    const sync = (token: string, ack: string[] = []) =>
      request('sync', {
        method: 'POST',
        headers: { Authorization: 'Bearer ' + token, 'content-type': 'application/json' },
        body: JSON.stringify({
          snapshot: publicData,
          access: {
            admins: [],
            rooms: accessRooms,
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
    publicData.rooms.push({ id: 'q', name: 'Second', projects: [] });
    accessRooms.push({ id: 'q', links: links.slice(0, 1) });
    assert.equal((await sync('test-sync')).status, 200);
    lookups.length = 0;
    const both = await request('state', { headers: { cookie: session } });
    assert.deepEqual(
      ((await both.json()) as { rooms: { id: string }[] }).rooms.map((r) => r.id),
      ['r', 'q'],
    );
    assert.equal(lookups.length, 3, 'rooms in one guild must share provider lookups');
    publicData.rooms.pop();
    accessRooms.pop();
    assert.equal((await sync('test-sync')).status, 200);
    const job = (id: number, ended: number, summary: string) => ({ id, ended, result: { summary } });
    const report = async (jobs: object[], body: object, name = 'Visible') =>
      (
        await request('sync', {
          method: 'POST',
          headers: { Authorization: 'Bearer test-sync', 'content-type': 'application/json' },
          body: JSON.stringify({
            snapshot: { rooms: [{ id: 'r', name, projects: [{ id: 'p', jobs }] }], health: {} },
            access: { admins: [], rooms: accessRooms },
            ack: [],
            ...body,
          }),
        })
      ).json();
    const shown = async () => {
      const state = await request('state', { headers: { cookie: session } });
      const [room] = (
        (await state.json()) as { rooms: Array<{ name: string; projects: Array<{ jobs: object[] }> }> }
      ).rooms;
      return [room.name, ...room.projects[0].jobs];
    };
    const [first1, second2, running3] = [job(1, 50, 'one'), job(2, 60, 'two'), job(3, 0, '')];
    assert.deepEqual(await report([running3, first1], { history: 'v1' }), {
      actions: [],
      history: 'v1',
    });
    assert.deepEqual(await shown(), ['Visible', running3, first1]);
    assert.deepEqual(await report([job(3, 0, 'new')], { history: 'v1', partial: true }, 'Renamed'), {
      actions: [],
      history: 'v1',
    });
    assert.deepEqual(await shown(), ['Renamed', job(3, 0, 'new'), first1], 'ended jobs stay visible');
    assert.deepEqual(await report([], { history: 'v2', partial: true }, 'Incomplete'), {
      actions: [],
      history: '',
    });
    assert.deepEqual(
      await shown(),
      ['Renamed', job(3, 0, 'new'), first1],
      'incomplete state is not stored',
    );
    await report([second2], { history: 'v2' });
    await report([job(1, 0, 'late')], { history: 'v2', partial: true });
    assert.deepEqual(await shown(), ['Visible', second2, job(1, 0, 'late')], 'newest job first');
    assert.deepEqual(await report([], { partial: true }), { error: 'invalid' });
    assert.deepEqual(
      await report([running3, second2], {}),
      { actions: [] },
      'older hosts get the old reply',
    );
    assert.deepEqual(await shown(), ['Visible', running3, second2]);
    assert.equal((await sync('test-sync')).status, 200);
    assert.equal(
      (await db.prepare('SELECT jobs FROM history').first<{ jobs: string }>())!.jobs.includes('two'),
      false,
      'a full state replaces earlier jobs',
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
    // Anchor the simulated clock to one heartbeat even when later syncs crossed a second.
    await db.prepare('UPDATE current_state SET seen=?').bind(visible.seen).run();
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

    const pending = (ack: string[] = [], setupError = '') =>
      request('sync', {
        method: 'POST',
        headers: { Authorization: 'Bearer test-sync', 'content-type': 'application/json' },
        body: JSON.stringify({
          snapshot: { rooms: [{ id: 'r', name: 'Discord', projects: [] }], health: {} },
          access: {
            setupRoom: 'r',
            setupError,
            admins: [owner],
            rooms: [{ id: 'r', links, language: 'en' }],
          },
          ack,
        }),
      });
    assert.equal((await pending()).status, 200);
    await scheduled(1800);
    assert.equal(notifications.length, 3, 'no outage alerts before the first game');
    const view = (cookie: string) => request('state', { headers: { cookie } });
    tgAllowed = true;
    assert.equal((await view(tgCookie)).status, 403, 'membership alone cannot finish setup');
    assert.equal((await view(session)).status, 403, 'paired account still needs access');
    allow = true;
    const ready = (await (await view(session)).json()) as { setup: unknown };
    assert.deepEqual(ready.setup, { platform: 'discord', queued: false, error: '' });
    for (const hidden of [owner, '456', 'synthetic-credential', 'actor', 'admins']) {
      assert.equal(
        JSON.stringify(ready)
          .replace(/"seen":\d+/g, '')
          .includes(hidden),
        false,
      );
    }
    const settings = {
      schedule: 40,
      daily: true,
      images: false,
      limit: 12,
      length: 520,
      rules: '게임'.repeat(2000),
    };
    const first = {
      kind: 'first-game',
      room: 'r',
      roomName: 'Ocean',
      roomRules: '방'.repeat(4000),
      value: 'Reef',
      settings,
    };
    const send = (body: unknown, cookie = session) =>
      request('action', {
        method: 'POST',
        headers: { cookie, origin, 'content-type': 'application/json' },
        body: JSON.stringify(body),
      });
    assert.equal((await action('r')).status, 400);
    assert.equal((await send(first, tgCookie)).status, 403);
    assert.equal((await send({ ...first, actor: owner })).status, 400);
    assert.equal((await send({ ...first, room: 's' })).status, 403);
    assert.equal((await send({ ...first, settings: { ...settings, hosting: 'tunnel' } })).status, 400);
    assert.equal((await send(first)).status, 202);
    assert.equal((await send({ ...first, value: 'Duplicate' })).status, 202);
    const queued = (await (await view(session)).json()) as { setup: { queued: boolean } };
    assert.equal(queued.setup.queued, true);
    assert.deepEqual(await (await pending()).json(), {
      actions: [{ ...first, id: 'first-r', actor: owner }],
    });
    assert.deepEqual(await (await pending(['first-r'], 'invalid')).json(), { actions: [] });
    const retry = (await (await view(session)).json()) as { setup: unknown };
    assert.deepEqual(retry.setup, { platform: 'discord', queued: false, error: 'invalid' });
    const roomOnly = { kind: 'room-only', room: 'r', roomName: 'Ocean', roomRules: '' };
    assert.equal((await send({ ...roomOnly, settings })).status, 400);
    assert.equal((await send(roomOnly, tgCookie)).status, 403);
    assert.equal((await send(roomOnly)).status, 202);
    assert.deepEqual(await (await pending()).json(), {
      actions: [{ ...roomOnly, id: 'first-r', actor: owner }],
    });
    await db.prepare('UPDATE current_state SET seen=0').run();
    assert.equal((await send(first)).status, 503);
    const savedChat = { since: 1700000000, count: 13, hours: { 1: 4, 5: 2, 99: 7 } };
    const waiting = (ack: string[] = []) =>
      request('sync', {
        method: 'POST',
        headers: { Authorization: 'Bearer test-sync', 'content-type': 'application/json' },
        body: JSON.stringify({
          snapshot: { rooms: [{ id: 'r', projects: [], waiting: savedChat }], health: {} },
          access: {
            admins: [],
            rooms: [{ id: 'r', links, owners: [owner], language: 'en', interval: 20 }],
          },
          ack,
        }),
      });
    assert.deepEqual(await (await waiting(['first-r'])).json(), { actions: [] });
    const backlog = async (cookie: string) => {
      const state = (await (await view(cookie)).json()) as { rooms: Array<{ waiting: unknown }> };
      return state.rooms[0].waiting;
    };
    assert.deepEqual(await backlog(session), { ...savedChat, queued: false });
    assert.deepEqual(await backlog(tgCookie), { since: 1700000000, count: 13 });
    const startGame = {
      room: 'r',
      kind: 'start-game',
      value: 'Reef',
      settings: { rules: '' },
      window: { unit: 'hours', amount: 3 },
    };
    assert.equal((await send(startGame, tgCookie)).status, 403);
    assert.equal((await send({ kind: 'create', room: 'r', value: 'Skip' })).status, 400);
    assert.equal((await send(startGame)).status, 202);
    assert.equal((await send({ ...startGame, window: { unit: 'all' } })).status, 202);
    assert.deepEqual(await backlog(session), { ...savedChat, queued: true });
    assert.deepEqual(await (await waiting()).json(), { actions: [{ ...startGame, id: 'start-r' }] });
    assert.deepEqual(await (await waiting(['start-r'])).json(), { actions: [] });
    await sync('test-sync');
    assert.equal((await send(startGame)).status, 400);
    assert.equal((await send(first)).status, 400, 'completed setups reject first-game');
  } finally {
    await mf.dispose();
  }
});
