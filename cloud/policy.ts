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
}
export interface User {
  platform: Platform;
  id: string;
}
export type Bots = Record<Platform, string>;
export type Login = Record<Platform, { client: string; secret: string }>;
export interface Snapshot {
  rooms: Array<{ id: string; projects: Array<{ id: string }> }>;
  health: unknown;
}
export interface State {
  snapshot: string;
  access: string;
  seen: number;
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

export function allowedCommand(v: Record<string, unknown>, room: Snapshot['rooms'][number]) {
  if (v.room !== room.id || typeof v.kind !== 'string') return false;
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
