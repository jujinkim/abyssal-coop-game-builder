import { account, begin, callback, cookie, equal, member, read } from './auth.ts';
import { allowedCommand, allowedSetup } from './policy.ts';
import type { Lookups } from './auth.ts';
import type { Access, Bots, Job, Login, Snapshot, State, User } from './policy.ts';

const respond = (data: unknown, status = 200) =>
  Response.json(data, {
    status,
    headers: {
      'Cache-Control': 'no-store',
      'Referrer-Policy': 'no-referrer',
      'X-Content-Type-Options': 'nosniff',
    },
  });
const fail = (status: number, error: string) => respond({ error }, status);
async function parse<T>(req: Request, max: number): Promise<T> {
  if (!req.body || !req.headers.get('content-type')?.startsWith('application/json'))
    throw Error('body');
  const stream = req.body.getReader();
  const decoder = new TextDecoder();
  let body = '',
    length = 0;
  for (;;) {
    const { value, done } = await stream.read();
    if (done) break;
    if ((length += value.byteLength) > max) {
      await stream.cancel();
      throw Error('limit');
    }
    body += decoder.decode(value, { stream: true });
  }
  return JSON.parse(body + decoder.decode());
}
// Ended jobs never change but make up nearly all of the state. They are kept in
// their own row, so the host can leave them out until another job ends.
function takeEnded(snapshot: Snapshot) {
  const ended: Record<string, Job[]> = {};
  for (const room of snapshot.rooms)
    for (const project of room.projects) {
      const jobs = project.jobs ?? [];
      ended[project.id] = jobs.filter((job) => job.ended > 0);
      project.jobs = jobs.filter((job) => !(job.ended > 0));
    }
  return ended;
}
function restoreEnded(rooms: Snapshot['rooms'], history: string | null) {
  const ended = JSON.parse(history ?? '{}') as Record<string, Job[]>;
  for (const room of rooms)
    for (const project of room.projects)
      project.jobs = [...(project.jobs ?? []), ...(ended[project.id] ?? [])].sort(
        (a, b) => b.id - a.id,
      );
}
async function sync(req: Request, env: Env, now: number) {
  if (
    !env.SYNC_TOKEN ||
    !(await equal(req.headers.get('authorization') || '', 'Bearer ' + env.SYNC_TOKEN))
  )
    return fail(401, 'auth');
  const data = await parse<{
    snapshot: Snapshot;
    access: Access;
    ack: string[];
    history?: string;
    partial?: boolean;
  }>(req, 1500000);
  if (
    !Array.isArray(data.snapshot?.rooms) ||
    !Array.isArray(data.access?.rooms) ||
    !Array.isArray(data.ack) ||
    data.ack.length > 50 ||
    (data.partial && !data.history)
  )
    return fail(400, 'invalid');
  const db = env.DB;
  const ended = data.partial ? undefined : takeEnded(data.snapshot);
  const state = [now, JSON.stringify(data.snapshot), JSON.stringify(data.access)];
  const statements = ended
    ? [
        db
          .prepare('INSERT OR REPLACE INTO current_state (id,seen,snapshot,access) VALUES (1,?,?,?)')
          .bind(...state),
        db
          .prepare('INSERT OR REPLACE INTO history (id,version,jobs) VALUES (1,?,?)')
          .bind(data.history ?? '', JSON.stringify(ended)),
      ]
    : [
        db
          .prepare(
            'UPDATE current_state SET seen=?,snapshot=?,access=? WHERE id=1 AND EXISTS (SELECT 1 FROM history WHERE version=?)',
          )
          .bind(...state, data.history),
      ];
  statements.push(db.prepare('DELETE FROM commands WHERE expires<=?').bind(now));
  if (data.ack.length)
    statements.push(
      db
        .prepare('DELETE FROM commands WHERE id IN (' + data.ack.map(() => '?').join(',') + ')')
        .bind(...data.ack),
    );
  const [stored] = await db.batch(statements);
  // Without the ended jobs this state is incomplete. The host sends it whole.
  if (!stored.meta.changes) return respond({ actions: [], history: '' });
  const commands = await db
    .prepare('SELECT value FROM commands WHERE expires>? ORDER BY rowid LIMIT 50')
    .bind(now)
    .all<{ value: string }>();
  return respond({
    actions: commands.results.map((row) => JSON.parse(row.value)),
    history: data.history,
  });
}
async function handle(req: Request, env: Env) {
  const url = new URL(req.url);
  const path = url.pathname;
  if (!path.startsWith('/api/')) return env.ASSETS.fetch(req);
  const now = Math.floor(Date.now() / 1000);
  if (path === '/api/sync' && req.method === 'POST') return sync(req, env, now);
  if (req.method !== 'GET' && (req.method !== 'POST' || req.headers.get('origin') !== url.origin))
    return fail(403, 'denied');
  const match = path.match(/^\/api\/(login|callback)\/(discord|telegram)$/);
  if (match && req.method === 'GET') {
    const platform = match[2] === 'telegram' ? 'telegram' : 'discord';
    return match[1] === 'login' ? begin(env, url, platform) : callback(req, env, url, platform);
  }
  const login = JSON.parse(env.LOGIN) as Login;
  const platforms = Object.entries(login)
    .filter(([, v]) => v.client && v.secret)
    .map(([k]) => k);
  if (path === '/api/mode') return respond({ local: false, platforms });
  if (path === '/api/logout' && req.method === 'POST') {
    const res = respond({ ok: true });
    res.headers.set('Set-Cookie', await cookie(env, 'session', {}, 0));
    return res;
  }
  const user = await read<User>(req, env, 'session');
  if (!user) return fail(401, 'auth');
  const state = await env.DB.prepare(
    'SELECT snapshot,access,seen,(SELECT jobs FROM history WHERE id=1) AS history FROM current_state WHERE id=1',
  ).first<State>();
  if (!state) return fail(503, 'unavailable');
  const access = JSON.parse(state.access) as Access;
  const snapshot = JSON.parse(state.snapshot) as Snapshot;
  const bots = JSON.parse(env.BOT_KEYS) as Bots;
  const id = await account(user, env.ACCOUNT_KEY);
  if (access.setupRoom && !access.admins?.includes(id)) return fail(403, 'denied');
  const lookups: Lookups = new Map();
  const joined = await Promise.all(
    access.rooms.map(async (room) => {
      if (access.setupRoom && room.id !== access.setupRoom) return;
      const info = snapshot.rooms.find((r) => r.id === room.id);
      if (info && (await member(user, room, bots, lookups))) return { room, info };
    }),
  );
  const visible = [];
  for (const { room, info } of joined.filter((v) => !!v)) {
    const role = access.admins?.includes(id) ? 3 : room.owners?.includes(id) ? 2 : 0;
    if (info.waiting && role < 2) {
      info.waiting = { since: info.waiting.since, count: info.waiting.count };
    }
    visible.push({ ...info, role });
  }
  if (!visible.length) return fail(403, 'denied');
  if (req.method === 'GET' && path === '/api/state') {
    restoreEnded(visible, state.history);
    const waiting = visible.filter((r) => r.waiting && r.role >= 2);
    if (waiting.length) {
      const requests = await env.DB.prepare(
        "SELECT id FROM commands WHERE id LIKE 'start-%' AND expires>?",
      )
        .bind(now)
        .all<{ id: string }>();
      const ids = new Set(requests.results.map((row) => row.id));
      for (const room of waiting) room.waiting!.queued = ids.has('start-' + room.id);
    }
    const setup = access.setupRoom
      ? {
          platform: user.platform,
          error: access.setupError,
          queued: !!(await env.DB.prepare('SELECT 1 FROM commands WHERE id=? AND expires>?')
            .bind('first-' + access.setupRoom, now)
            .first()),
        }
      : undefined;
    return respond({
      rooms: visible,
      health: snapshot.health,
      seen: state.seen,
      online: now - state.seen < 90,
      setup,
    });
  }
  if (req.method === 'POST' && path === '/api/action') {
    if (now - state.seen >= 90) return fail(503, 'offline');
    const action = await parse<Record<string, unknown>>(req, access.setupRoom ? 40000 : 20000);
    const room = visible.find((r) => r.id === action.room);
    if (!room || room.role < 2) return fail(403, 'denied');
    if (
      access.setupRoom
        ? room.role !== 3 || !allowedSetup(action, access.setupRoom)
        : !allowedCommand(action, room)
    )
      return fail(400, 'invalid');
    if (access.setupRoom || action.kind === 'start-game') {
      const key = (access.setupRoom ? 'first-' : 'start-') + room.id;
      const value = JSON.stringify({ ...action, actor: access.setupRoom ? id : undefined, id: key });
      await env.DB.prepare(
        'INSERT INTO commands(id,value,expires) SELECT ?,?,? FROM current_state WHERE id=1 AND access=? ON CONFLICT(id) DO UPDATE SET value=excluded.value, expires=excluded.expires WHERE commands.expires<=?',
      )
        .bind(key, value, now + 300, state.access, now)
        .run();
      return respond({ queued: true }, 202);
    }
    const commandID = crypto.randomUUID();
    await env.DB.prepare('INSERT INTO commands(id,value,expires) VALUES(?,?,?)')
      .bind(commandID, JSON.stringify({ ...action, id: commandID }), now + 300)
      .run();
    return respond({ queued: true }, 202);
  }
  return fail(404, 'unknown');
}
export default {
  async fetch(req: Request, env: Env) {
    try {
      return await handle(req, env);
    } catch {
      return fail(400, 'invalid');
    }
  },
} satisfies ExportedHandler<Env>;
