import { monitorEvent } from './policy.ts';
import type { Access, Bots, Link, State } from './policy.ts';

async function notify(link: Link, bots: Bots, text: string) {
  const token = bots[link.platform];
  if (!token) return false;
  const tg = link.platform === 'telegram';
  const url = tg
    ? 'https://api.telegram.org/bot' + token + '/sendMessage'
    : 'https://discord.com/api/v10/channels/' + link.channel + '/messages';
  const headers: Record<string, string> = { 'content-type': 'application/json' };
  if (!tg) headers.Authorization = 'Bot ' + token;
  try {
    const response = await fetch(url, {
      method: 'POST',
      headers,
      body: JSON.stringify(
        tg ? { chat_id: link.channel, text } : { content: text, allowed_mentions: { parse: [] } },
      ),
      signal: AbortSignal.timeout(8000),
      redirect: 'error',
    });
    await response.body?.cancel();
    return response.ok;
  } catch {
    return false;
  }
}
export async function monitor(env: MonitorEnv, now: number) {
  const row = await env.DB.prepare('SELECT seen,access FROM current_state WHERE id=1').first<State>();
  if (!row) return;
  const routes = JSON.parse(row.access) as Access;
  if (routes.setupRoom) return;
  const alerts = await env.DB.prepare('SELECT target,notified FROM alerts').all<{
    target: string;
    notified: number;
  }>();
  const active = new Map(alerts.results.map((a) => [a.target, a.notified]));
  if (now - row.seen < 90 && active.size === 0) return;
  const bots = JSON.parse(env.BOT_KEYS) as Bots;
  for (const r of routes.rooms) {
    for (const link of r.links ?? []) {
      const target = r.id + ':' + link.platform + ':' + link.channel;
      const event = monitorEvent(now, row.seen, active.get(target) ?? 0, r.interval);
      active.delete(target);
      if (!event) continue;
      const ko = r.language === 'ko';
      const text =
        event === 'down'
          ? ko
            ? '심연빌더 · 서버 응답이 90초 이상 없습니다.'
            : 'ACOGB · Server heartbeat missing for at least 90 seconds.'
          : ko
            ? '심연빌더 · 서버가 복구되었습니다.'
            : 'ACOGB · Server recovered.';
      if (!(await notify(link, bots, text))) continue;
      if (event === 'up') await env.DB.prepare('DELETE FROM alerts WHERE target=?').bind(target).run();
      else
        await env.DB.prepare('INSERT OR REPLACE INTO alerts(target,notified) VALUES(?,?)')
          .bind(target, now)
          .run();
    }
  }
  for (const key of active.keys())
    await env.DB.prepare('DELETE FROM alerts WHERE target=?').bind(key).run();
}
export default {
  async scheduled(controller, env) {
    await monitor(env, Math.floor(controller.scheduledTime / 1000));
  },
} satisfies ExportedHandler<MonitorEnv>;
