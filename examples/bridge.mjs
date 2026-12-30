// Node.js 22+. One local client per approved chat. No platform SDK needed.
import { readFile } from 'node:fs/promises';
import { setTimeout as delay } from 'node:timers/promises';

export async function openBridge(file) {
  let credential;
  try {
    credential = JSON.parse(await readFile(file, 'utf8'));
  } catch {
    throw Error('Cannot read bridge credential file');
  }
  const { url, token } = credential ?? {};
  const port = typeof url === 'string' && /^http:\/\/127\.0\.0\.1:(\d{4,5})\/v1$/.exec(url)?.[1];
  if (
    !port ||
    Number(port) < 1024 ||
    Number(port) > 65535 ||
    typeof token !== 'string' ||
    !/^acogb_bridge_[a-f0-9]{64}$/.test(token)
  ) {
    throw Error('Invalid bridge credential file');
  }

  async function post(path, data, signal) {
    const timeout = AbortSignal.timeout(15_000);
    const response = await fetch(url + path, {
      method: 'POST',
      redirect: 'error',
      headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json' },
      body: JSON.stringify(data),
      signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    });
    if (!response.ok) {
      await response.body?.cancel();
      throw Object.assign(Error('Bridge HTTP ' + response.status), { status: response.status });
    }
    return response.json();
  }

  // Keep id and at unchanged if retrying an event. Never forward bot output.
  const event = (message, signal) => post('/events', message, signal);
  const poll = async (ack = [], signal) => (await post('/poll', { ack }, signal)).notices;

  async function pause(signal) {
    try {
      await delay(3000, undefined, { signal });
    } catch (err) {
      if (!signal?.aborted) throw err;
    }
  }

  // deliver must resolve only after delivery. Use notice.id for durable
  // deduplication if your platform can receive repeats after a restart.
  async function relay(deliver, signal) {
    let ack = [];
    while (!signal?.aborted) {
      let notices;
      try {
        notices = await poll(ack, signal);
      } catch (err) {
        if (signal?.aborted) return;
        if (err.status && err.status < 500) throw err;
        await pause(signal);
        continue;
      }
      ack = [];
      for (const notice of notices) {
        if (signal?.aborted) return;
        if (!notice.until || notice.until > Date.now()) await deliver(notice);
        ack.push(notice.id);
      }
      if (!notices.length) await pause(signal);
    }
  }

  return { event, poll, relay };
}
