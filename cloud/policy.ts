export type Platform = 'discord' | 'telegram';
export interface Link {
  platform: Platform;
  channel: string;
  guild?: string;
}
export interface AccessRoom {
  id: string;
  language: string;
  links: Link[];
  owners: string[];
  interval: number;
}
export interface Access {
  admins: string[];
  rooms: AccessRoom[];
  setupRoom?: string;
  setupError?: string;
}
export interface User {
  platform: Platform;
  id: string;
}
export type Bots = Record<Platform, string>;
export type Login = Record<Platform, { client: string; secret: string }>;
export interface Job {
  id: number;
  ended: number;
}
export interface Snapshot {
  rooms: Array<{
    id: string;
    projects: Array<{ id: string; jobs?: Job[] }>;
    waiting?: {
      since: number;
      count: number;
      hours?: Record<string, number>;
      error?: string;
      queued?: boolean;
    };
  }>;
  health: unknown;
}
export interface State {
  snapshot: string;
  access: string;
  seen: number;
  history: string | null;
}

interface Permissions {
  id: string;
  permissions: string;
}
interface Overwrite {
  id: string;
  type: number;
  allow: string;
  deny: string;
}
export function canRead(
  user: string,
  roles: string[],
  guild: { id: string; owner_id: string; roles: Permissions[] },
  overrides: Overwrite[],
): boolean {
  if (user === guild.owner_id) return true;
  let permissions = 0n;
  for (const role of guild.roles)
    if (role.id === guild.id || roles.includes(role.id)) permissions |= BigInt(role.permissions);
  if (permissions & 8n) return true;
  const apply = (group: Overwrite[]) => {
    let allow = 0n,
      deny = 0n;
    for (const o of group) {
      allow |= BigInt(o.allow);
      deny |= BigInt(o.deny);
    }
    permissions = (permissions & ~deny) | allow;
  };
  apply(overrides.filter((o) => o.type === 0 && o.id === guild.id));
  apply(overrides.filter((o) => o.type === 0 && roles.includes(o.id)));
  apply(overrides.filter((o) => o.type === 1 && user === o.id));
  return Boolean(permissions & 1024n);
}

export function monitorEvent(now: number, last: number, notified: number, interval: number) {
  if (now - last < 90) return notified ? 'up' : null;
  if (!notified || now - notified >= Math.max(20, interval) * 60) return 'down';
  return null;
}

const shortName = (v: unknown) =>
  typeof v === 'string' &&
  !!v.trim() &&
  v === v.trim() &&
  [...v].length <= 48 &&
  !/[[\]\r\n\t|/\\]/u.test(v);
const rules = (v: unknown) => typeof v === 'string' && [...v].length <= 4000;
const integer = (v: unknown, max: number): v is number =>
  typeof v === 'number' && Number.isInteger(v) && v >= 1 && v <= max;

// The browser may choose game content and collection limits only. The Worker
// supplies the paired account digest from the authenticated session.
export function allowedSetup(v: Record<string, unknown>, room: string) {
  if (v.kind === 'room-only')
    return (
      v.room === room &&
      shortName(v.roomName) &&
      rules(v.roomRules) &&
      Object.keys(v).every((k) => ['kind', 'room', 'roomName', 'roomRules'].includes(k))
    );
  if (
    v.kind !== 'first-game' ||
    v.room !== room ||
    !shortName(v.value) ||
    !shortName(v.roomName) ||
    !rules(v.roomRules) ||
    !v.settings ||
    typeof v.settings !== 'object' ||
    !Object.keys(v).every((k) =>
      ['kind', 'room', 'value', 'roomName', 'roomRules', 'settings'].includes(k),
    )
  )
    return false;
  const s = v.settings as Record<string, unknown>;
  return (
    Object.keys(s).every((k) =>
      ['schedule', 'limit', 'length', 'daily', 'images', 'rules'].includes(k),
    ) &&
    integer(s.schedule, 120) &&
    s.schedule % 20 === 0 &&
    integer(s.limit, 200) &&
    integer(s.length, 4000) &&
    typeof s.daily === 'boolean' &&
    typeof s.images === 'boolean' &&
    rules(s.rules)
  );
}

export function allowedCommand(v: Record<string, unknown>, room: Snapshot['rooms'][number]) {
  if (v.room !== room.id || typeof v.kind !== 'string') return false;
  if (v.kind === 'start-game') {
    if (
      !room.waiting ||
      room.projects.length ||
      !shortName(v.value) ||
      !v.settings ||
      typeof v.settings !== 'object' ||
      !rules((v.settings as { rules?: unknown }).rules) ||
      !Object.keys(v.settings).every((k) => k === 'rules') ||
      !v.window ||
      typeof v.window !== 'object' ||
      !Object.keys(v.window).every((k) => k === 'unit' || k === 'amount') ||
      !Object.keys(v).every((k) => ['kind', 'room', 'value', 'window', 'settings'].includes(k))
    )
      return false;
    const { unit, amount } = v.window as { unit: unknown; amount?: unknown };
    if (unit === 'new' || unit === 'all') return amount === undefined;
    return (unit === 'hours' || unit === 'days') && integer(amount, Number.MAX_SAFE_INTEGER);
  }
  if (room.waiting && v.kind === 'create') return false;
  if (
    !['pause', 'resume', 'create', 'restore', 'settings', 'default', 'room-rules', 'rules'].includes(
      v.kind,
    )
  )
    return false;
  if (v.kind !== 'create' && v.kind !== 'room-rules' && !room.projects.some((p) => p.id === v.project))
    return false;
  if ('value' in v && typeof v.value !== 'string') return false;
  if (v.settings !== undefined) {
    if (!v.settings || typeof v.settings !== 'object') return false;
    if (
      Object.keys(v.settings).some(
        (k) => !['schedule', 'limit', 'length', 'images', 'daily', 'rules'].includes(k),
      )
    )
      return false;
  }
  return Object.keys(v).every((k) => ['room', 'kind', 'project', 'value', 'settings'].includes(k));
}
