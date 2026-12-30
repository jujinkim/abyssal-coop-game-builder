import { DurableObject } from 'cloudflare:workers';
// __ACOGB_GAME__
const release = '__ACOGB_RELEASE__';
const bytes = (value) => new TextEncoder().encode(value).length;
const reject = (status) => new Response(null, { status });
const empty = () => ({});

export class GameSession extends DurableObject {
  state() {
    return this.ctx.storage.kv.get('state') ?? empty();
  }
  async fetch(request) {
    if (request.headers.get('Upgrade')?.toLowerCase() !== 'websocket') return reject(426);
    if (this.ctx.getWebSockets().length >= 64) return reject(429);
    const [client, socket] = Object.values(new WebSocketPair());
    const you = crypto.randomUUID();
    this.ctx.acceptWebSocket(socket);
    socket.serializeAttachment(you);
    socket.send(JSON.stringify({ state: this.state(), you }));
    return new Response(null, { status: 101, webSocket: client });
  }
  webSocketMessage(socket, message) {
    if (typeof message !== 'string' || bytes(message) > 8192) return socket.close(1009, 'Too large');
    try {
      const player = socket.deserializeAttachment();
      const next = game.update(this.state(), JSON.parse(message), player);
      const packet = JSON.stringify({ state: next, player });
      if (next === undefined || bytes(packet) > 65536) throw Error();
      this.ctx.storage.kv.put('state', next);
      for (const peer of this.ctx.getWebSockets()) {
        try {
          peer.send(packet);
        } catch {
          peer.close(1011, 'Unavailable');
        }
      }
    } catch {
      socket.close(1008, 'Invalid input');
    }
  }
  async invoke(input) {
    const output = JSON.stringify(game.api(this.state(), input));
    if (!output || bytes(output) > 65536) throw Error();
    return output;
  }
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === '/__acogb/status')
      return new Response(release, { headers: { 'cache-control': 'no-store' } });
    if (request.headers.has('origin') && request.headers.get('origin') !== url.origin)
      return reject(403);
    const match = url.pathname.match(/^\/ws\/([A-Za-z0-9_-]{1,48})$/);
    if (match && typeof game.update === 'function') return env.GAMES.getByName(match[1]).fetch(request);
    if (url.pathname === '/api' && request.method === 'POST' && typeof game.api === 'function') {
      const length = Number(request.headers.get('Content-Length'));
      if (!length || length > 8192) return reject(413);
      try {
        const input = await request.json();
        return new Response(await env.GAMES.getByName('main').invoke(input), {
          headers: { 'content-type': 'application/json' },
        });
      } catch {
        return reject(400);
      }
    }
    return env.ASSETS.fetch(request);
  },
};
