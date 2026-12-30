// Networkless local game process. Host owns sockets and per-project storage.
import { createInterface } from 'node:readline';
const game = await import('file:///source/server.mjs');
process.stdout.write('ready\n');
for await (const line of createInterface({ input: process.stdin })) {
  try {
    const { op, state, input, player } = JSON.parse(line);
    const data = JSON.stringify(game[op](state, input, player));
    if (!data || Buffer.byteLength(data) > 65000) throw Error();
    process.stdout.write(data + '\n');
  } catch {
    process.stdout.write('!\n');
  }
}
