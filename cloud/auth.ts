import { createRemoteJWKSet, jwtVerify } from 'jose';
import type { AccessRoom, Bots, Login, Platform, User } from './policy.ts';
import { canRead } from './policy.ts';
const text = new TextEncoder();
const data = new TextDecoder();
const telegramKeys = createRemoteJWKSet(new URL('https://oauth.telegram.org/.well-known/jwks.json'));
const discord = 'https://discord.com/api/v10';
const bytes = (s: string) => text.encode(s);
const base64 = (input: Uint8Array) =>
  btoa(String.fromCharCode(...input))
    .replaceAll('+', '-')
    .replaceAll('/', '_')
    .replace(/=+$/, '');
const unbase64 = (s: string) =>
  Uint8Array.from(atob(s.replaceAll('-', '+').replaceAll('_', '/')), (c) => c.charCodeAt(0));
const digest = (s: string) => crypto.subtle.digest('SHA-256', bytes(s));
export async function equal(a: string, b: string) {
  const [x, y] = await Promise.all([digest(a), digest(b)]);
  return crypto.subtle.timingSafeEqual(x, y);
}
export async function account(user: User, key: string) {
  const secret = await crypto.subtle.importKey(
    'raw',
    bytes(key),
    { name: 'HMAC', hash: 'SHA-256' },
    false,
    ['sign'],
  );
  const hash = await crypto.subtle.sign('HMAC', secret, bytes(user.platform + ':' + user.id));
  return Array.from(new Uint8Array(hash), (n) => n.toString(16).padStart(2, '0')).join('');
}
async function sessionKey(env: Env) {
  return crypto.subtle.importKey('raw', await digest(env.SESSION_KEY), 'AES-GCM', false, [
    'encrypt',
    'decrypt',
  ]);
}
export async function cookie(env: Env, name: string, body: object, ttl: number) {
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const encrypted = await crypto.subtle.encrypt(
    { name: 'AES-GCM', iv, additionalData: bytes(name) },
    await sessionKey(env),
    bytes(JSON.stringify({ ...body, expires: Date.now() + ttl * 1000 })),
  );
  return (
    '__Host-' +
    name +
    '=' +
    base64(new Uint8Array([...iv, ...new Uint8Array(encrypted)])) +
    '; HttpOnly; Secure; SameSite=Lax; Path=/; Max-Age=' +
    ttl
  );
}
export async function read<T>(req: Request, env: Env, name: string): Promise<T | null> {
  try {
    const start = '__Host-' + name + '=';
    const token = req.headers
      .get('cookie')
      ?.split(/;\s*/)
      .find((c) => c.startsWith(start))
      ?.slice(start.length);
    if (!token || token.length > 2048) return null;
    const value = unbase64(token);
    const body = await crypto.subtle.decrypt(
      { name: 'AES-GCM', iv: value.slice(0, 12), additionalData: bytes(name) },
      await sessionKey(env),
      value.slice(12),
    );
    const parsed = JSON.parse(data.decode(body));
    return parsed.expires > Date.now() ? parsed : null;
  } catch {
    return null;
  }
}
function bounce(target: string, secret?: string) {
  const headers = new Headers({
    Location: target,
    'Cache-Control': 'no-store',
    'Referrer-Policy': 'no-referrer',
  });
  if (secret) headers.append('Set-Cookie', secret);
  return new Response(null, { status: 302, headers });
}
export async function begin(env: Env, url: URL, platform: Platform) {
  const login = (JSON.parse(env.LOGIN) as Login)[platform];
  if (!login?.client || !login.secret) return bounce('/?auth=disabled');
  const state = crypto.randomUUID();
  const verifier = base64(crypto.getRandomValues(new Uint8Array(32)));
  const isTG = platform === 'telegram';
  const target = new URL(
    isTG ? 'https://oauth.telegram.org/auth' : 'https://discord.com/oauth2/authorize',
  );
  target.search = new URLSearchParams({
    client_id: login.client,
    response_type: 'code',
    scope: isTG ? 'openid profile' : 'identify',
    state,
    redirect_uri: url.origin + '/api/callback/' + platform,
  }).toString();
  if (isTG) {
    target.searchParams.set('code_challenge', base64(new Uint8Array(await digest(verifier))));
    target.searchParams.set('code_challenge_method', 'S256');
  }
  return bounce(target.href, await cookie(env, 'oauth', { platform, state, verifier }, 300));
}
async function json<T>(url: string, init: RequestInit = {}): Promise<T> {
  const res = await fetch(url, { ...init, redirect: 'error', signal: AbortSignal.timeout(7000) });
  if (!res.ok) throw Error('provider');
  return res.json<T>();
}
export async function callback(req: Request, env: Env, url: URL, platform: Platform) {
  const flow = await read<{ platform: Platform; state: string; verifier: string }>(req, env, 'oauth');
  const code = url.searchParams.get('code');
  if (!flow || !code || flow.platform !== platform || url.searchParams.get('state') !== flow.state)
    return bounce('/?auth=expired');
  const login = (JSON.parse(env.LOGIN) as Login)[platform];
  const form = new URLSearchParams({
    grant_type: 'authorization_code',
    code,
    client_id: login.client,
    redirect_uri: url.origin + '/api/callback/' + platform,
  });
  const headers = {
    Authorization: 'Basic ' + btoa(login.client + ':' + login.secret),
    'Content-Type': 'application/x-www-form-urlencoded',
  };
  let id: string;
  try {
    if (platform === 'telegram') {
      form.set('code_verifier', flow.verifier);
      const tokens = await json<{ id_token: string }>('https://oauth.telegram.org/token', {
        method: 'POST',
        body: form,
        headers,
      });
      const jwt = await jwtVerify(tokens.id_token, telegramKeys, {
        issuer: 'https://oauth.telegram.org',
        audience: login.client,
        requiredClaims: ['iat', 'exp', 'id'],
        maxTokenAge: '5m',
      });
      id = String(jwt.payload.id);
    } else {
      const tokens = await json<{ access_token: string }>(discord + '/oauth2/token', {
        method: 'POST',
        body: form,
        headers,
      });
      const me = await json<{ id: string }>(discord + '/users/@me', {
        headers: { Authorization: 'Bearer ' + tokens.access_token },
      });
      id = me.id;
    }
    if (!/^[1-9][0-9]{0,23}$/.test(id)) throw Error('invalid account');
    const response = bounce('/', await cookie(env, 'session', { platform, id }, 14400));
    response.headers.append('Set-Cookie', await cookie(env, 'oauth', {}, 0));
    return response;
  } catch {
    return bounce('/?auth=failed');
  }
}
// Rooms in one guild share the same lookups. Keep the map for one request only,
// so leaving a guild takes effect on the next one.
export type Lookups = Map<string, Promise<unknown>>;
export async function member(user: User, room: AccessRoom, bots: Bots, lookups: Lookups) {
  for (const link of room.links || []) {
    if (user.platform !== link.platform || !bots[link.platform]) continue;
    try {
      if (link.platform === 'telegram') {
        const chat = await json<{ ok: boolean; result: { status: string; is_member?: boolean } }>(
          'https://api.telegram.org/bot' + bots.telegram + '/getChatMember',
          {
            method: 'POST',
            headers: { 'content-type': 'application/json' },
            body: JSON.stringify({ chat_id: link.channel, user_id: Number(user.id) }),
          },
        );
        if (
          chat.ok &&
          (['member', 'administrator', 'creator'].includes(chat.result.status) ||
            (chat.result.status === 'restricted' && chat.result.is_member))
        )
          return true;
      } else {
        const get = <T>(url: string) => {
          const found =
            lookups.get(url) ?? json(url, { headers: { Authorization: 'Bot ' + bots.discord } });
          lookups.set(url, found);
          return found as Promise<T>;
        };
        const guildURL = discord + '/guilds/' + link.guild;
        const [me, guild, channel] = await Promise.all([
          get<{ roles: string[] }>(guildURL + '/members/' + user.id),
          get<Parameters<typeof canRead>[2]>(guildURL),
          get<{
            guild_id: string;
            type: number;
            permission_overwrites: Parameters<typeof canRead>[3];
          }>(discord + '/channels/' + link.channel),
        ]);
        if (
          channel.guild_id === link.guild &&
          guild.id === link.guild &&
          [0, 5].includes(channel.type) &&
          canRead(user.id, me.roles, guild, channel.permission_overwrites)
        )
          return true;
      }
    } catch {
      continue;
    }
  }
  return false;
}
