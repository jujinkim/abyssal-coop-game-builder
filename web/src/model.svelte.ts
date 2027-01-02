export type Language = 'ko' | 'en';
export type Platform = 'discord' | 'telegram';
export type Link = {
  platform: Platform | 'bridge';
  channel: string;
  guild?: string;
  telegramApproved?: boolean;
};
export type Agent = { provider: string; model: string; effort: string; fallback: string };
export type Settings = {
  language: Language;
  step: number;
  enabled: boolean;
  concurrent: number;
  minutes: number;
  agent: Agent;
  account: string;
  dashboard: string;
  discordClient: string;
  telegramClient: string;
  runnerImage?: string;
  bridgePort: number;
};
export type Config = {
  settings: Settings;
  handoff?: Platform | '';
  configured: Record<string, boolean>;
  adminCount: number;
  instance: string;
};
export type Room = {
  id: string;
  name: string;
  language: Language;
  default: string;
  rules: string;
  links?: Link[];
};
export type Waiting = {
  since: number;
  count: number;
  hours?: Record<string, number>;
  queued?: boolean;
  error?: string;
};
export type RoomState = Room & { projects: ProjectState[]; role: number; waiting?: Waiting };
export type Project = {
  id: string;
  room: string;
  name: string;
  rules: string;
  schedule: number;
  limit: number;
  length: number;
  daily: boolean;
  images: boolean;
  paused: boolean;
  agent: Agent;
  hosting: 'workers' | 'tunnel';
  host?: string;
  port?: number;
  backup?: string;
};
export type ProjectState = Project & {
  next: number;
  count: number;
  cycles: number;
  live: string;
  url: string;
  jobs: Job[];
  imageCount?: number;
  poll?: { prompt: string; options: string[]; counts: number[]; recommend: number; until: number };
};
export type Job = {
  id: number;
  state: string;
  stage: string;
  started: number;
  ended: number;
  code?: string;
  commit?: string;
  url?: string;
  result: {
    tokens?: number;
    summary: string;
    decisions?: { kind: string; change: string; reason: string }[];
  };
};
export type Health = {
  cpu: number | null;
  ram: number | null;
  docker?: string;
  agent: string;
  chat: string;
  deployment: string;
};
export type Status = {
  setup?: { platform: Platform; error?: string; queued: boolean };
  rooms: RoomState[];
  health: Health;
  seen: number;
  online: boolean;
  lastSync?: number;
};
export type Pair = { platform: Platform; link?: Link; code: string; expires: number };
export type Environment = {
  os: string;
  arch: string;
  runner: boolean;
  git: boolean;
  engine: boolean;
  docker: boolean;
  dockerStatus?: string;
  wrangler: boolean;
  autostart: boolean;
  cloudflared: boolean;
  gh: boolean;
  image: string;
  codexLogin: boolean;
  claudeLogin: boolean;
  codex: Availability;
  claude: Availability;
};
// Matches the definitions in internal/agent.
export const agents = [
  {
    id: 'codex',
    label: 'Codex',
    key: 'OpenAI API key',
    keyURL: 'https://platform.openai.com/api-keys',
    login: 'codexLogin',
    efforts: ['low', 'medium', 'high', 'xhigh'],
  },
  {
    id: 'claude',
    label: 'Claude Code',
    key: 'Anthropic API key',
    keyURL: 'https://platform.claude.com/settings/keys',
    login: 'claudeLogin',
    efforts: ['low', 'medium', 'high', 'max'],
  },
] as const;
type Availability = { installed: boolean; authenticated: boolean; version?: string };
export const emptyAgent = (): Agent => ({ provider: '', model: '', effort: '', fallback: '' });
export const newProject = (room = ''): Project => ({
  room,
  id: '',
  name: '',
  rules: '',
  schedule: 20,
  limit: 10,
  length: 500,
  daily: true,
  images: false,
  paused: false,
  hosting: 'workers',
  agent: emptyAgent(),
});
export const newRoom = (): Room => ({
  id: '',
  name: '',
  default: '',
  language: ui.lang,
  rules: '',
  links: [],
});
export function roomInput(r: Room): Room {
  return {
    id: r.id,
    name: r.name,
    default: r.default,
    language: r.language,
    rules: r.rules,
    links: structuredClone($state.snapshot(r.links ?? [])),
  };
}
export function projectInput(p: Project): Project {
  const {
    id,
    room,
    name,
    rules,
    schedule,
    limit,
    length,
    daily,
    images,
    paused,
    agent,
    hosting,
    host,
    port,
    backup,
  } = p;
  return {
    id,
    room,
    name,
    rules,
    schedule,
    limit,
    length,
    daily,
    images,
    paused,
    agent: { ...agent },
    hosting,
    host,
    port,
    backup,
  };
}
export function collectSettings(p: Project) {
  return {
    rules: p.rules,
    schedule: p.schedule,
    limit: p.limit,
    length: p.length,
    daily: p.daily,
    images: p.images,
  };
}
export const ui = $state({
  lang: (localStorage.getItem('acogb-lang') === 'en' ? 'en' : 'ko') as Language,
  local: false,
  booting: true,
  locked: '',
  busy: '',
  error: '',
  notice: '',
  setup: false,
  config: null as Config | null,
  state: null as Status | null,
  environment: null as Environment | null,
  platforms: [] as Platform[],
  now: Date.now(),
  secrets: {} as Record<string, string>,
  clear: [] as string[],
  selectedRoom: '',
  selectedProject: '',
});
export const tr = (ko: string, en: string) => (ui.lang === 'ko' ? ko : en);
export function label(code?: string) {
  const words: Record<string, [string, string]> = {
    ok: ['정상', 'Online'],
    waiting: ['게임 시작 대기', 'Waiting for first game'],
    unconfigured: ['설정 필요', 'Setup required'],
    'wrangler-missing': ['Wrangler를 설치하세요', 'Install Wrangler'],
    offline: ['오프라인', 'Offline'],
    unavailable: ['연결을 확인하세요', 'Check connection'],
    bridge: ['외부 봇 연결 대기', 'Waiting for external bot'],
    auth: ['인증을 확인하세요', 'Check credentials'],
    expired: ['시간 만료', 'Expired'],
    source: ['Git 저장 실패', 'Git failed'],
    sandbox: ['Docker 실행 환경을 확인하세요', 'Check Docker and runner image'],
    recover: ['공개 버전 확인', 'Checking the live version'],
    'runner-wait': ['Docker 복구 대기', 'Waiting for Docker'],
    'runner-prepare': [
      '이미지 준비에 실패했습니다. Docker 연결, 인터넷 연결과 디스크 여유 공간을 확인하세요.',
      'Runner preparation failed. Check Docker, internet access and free disk space.',
    ],
    'docker-missing': ['서버에서 Docker를 찾을 수 없습니다', 'Docker not found on the host'],
    'docker-offline': ['Docker에 연결할 수 없습니다', 'Cannot connect to Docker'],
    'docker-denied': ['Docker 접근이 거부됐습니다', 'Docker access denied'],
    'docker-timeout': ['Docker 응답 시간을 초과했습니다', 'Docker timed out'],
    'docker-platform': ['Linux 컨테이너가 필요합니다', 'Linux containers required'],
    'docker-error': ['Docker 실행 환경을 확인할 수 없습니다', 'Cannot verify the Docker runner'],
    'runner-missing': ['게임 개발용 Docker 이미지가 없습니다', 'Docker runner image missing'],
    'custom-runner-missing': ['지정한 Docker 이미지가 없습니다', 'Custom Docker image missing'],
    deployment: ['배포', 'Deployment'],
    deploy: ['배포 실패', 'Deploy failed'],
    rollback: ['배포 되돌리기 실패', 'Rollback failed'],
    invalid: ['입력값과 중복 이름을 확인하세요', 'Check fields and duplicate names'],
    empty: ['선택한 기간에 대화가 없습니다.', 'No messages in this range.'],
    changed: ['상태가 바뀌었습니다. 다시 확인하세요.', 'State changed. Refresh and try again.'],
    unknown: ['확인 불가', 'Unknown'],
    denied: ['권한이나 연결을 확인하세요', 'Check permissions and connection'],
    internal: ['처리 중 오류가 발생했습니다', 'Operation failed'],
    timeout: ['작업 시간 초과', 'Time limit exceeded'],
    agent: ['에이전트 응답 오류', 'Agent failure'],
    build: ['빌드 또는 테스트 실패', 'Build or test failed'],
    rules: ['규칙 검증 실패', 'Rule check failed'],
    heartbeat: ['상태 전송 실패', 'Heartbeat failed'],
    applied: ['반영', 'Applied'],
    merged: ['통합', 'Merged'],
    discarded: ['폐기', 'Discarded'],
    deferred: ['보류', 'Deferred'],
    analyze: ['대화 분석', 'Analyzing'],
    planning: ['계획 수립', 'Planning'],
    plan: ['계획 수립', 'Planning'],
    develop: ['개발 중', 'Developing'],
    test: ['테스트 중', 'Testing'],
    repair: ['자동 수정', 'Repairing'],
    review: ['규칙 검증', 'Checking rules'],
    save: ['버전 저장', 'Saving version'],
    queued: ['대기 중', 'Queued'],
    success: ['완료', 'Completed'],
    failed: ['실패', 'Failed'],
    running: ['작업 중', 'Running'],
    published: ['배포 완료', 'Published'],
  };
  if (!code) return tr('확인 전', 'Not checked');
  const word = words[code];
  return word ? tr(...word) : code;
}
export async function api<T>(path: string, body?: unknown): Promise<T> {
  const response = await fetch(
    '/api/' + path,
    body === undefined
      ? { cache: 'no-store' }
      : { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) },
  );
  const data = await response.json().catch(() => ({ error: 'unavailable' }));
  if (!response.ok) throw Error(data.error || 'unavailable');
  return data;
}
export async function perform(message: string, task: () => Promise<unknown>, success = '') {
  if (ui.busy) return;
  ui.error = '';
  ui.notice = '';
  ui.busy = message;
  try {
    await task();
    ui.notice = success;
  } catch (e) {
    ui.error = label(e instanceof Error && /^[a-z-]+$/.test(e.message) ? e.message : 'unavailable');
  } finally {
    ui.busy = '';
  }
}
export function setLang(l: Language) {
  ui.lang = l;
  localStorage.setItem('acogb-lang', l);
  document.documentElement.lang = l;
  document.title = tr('심연빌더 · ACOGB', 'ACOGB · Abyssal Co-op Game Builder');
  if (ui.config) ui.config.settings.language = l;
}
export async function refresh() {
  if (ui.local && ui.config?.handoff) {
    const config = await api<Config>('config');
    if (!config.handoff) {
      ui.config = config;
      ui.setup = !config.settings.enabled;
      if (ui.setup) await inspect();
    }
  }
  const data = await api<Status>('state');
  if (
    ui.state?.health?.docker &&
    ui.state.health.docker !== 'ok' &&
    data.health?.docker === 'ok' &&
    data.online &&
    !data.setup &&
    !ui.config?.handoff &&
    !ui.busy
  ) {
    ui.notice = tr(
      'Docker가 복구됐습니다. 대기 작업을 자동으로 재개합니다.',
      'Docker recovered. Queued work resumes automatically.',
    );
  }
  if (
    ui.state?.setup &&
    !data.setup &&
    data.rooms.some((r) => r.id === ui.selectedRoom && (r.default || r.waiting))
  ) {
    const join = ui.state.setup.platform === 'discord' ? '!join' : '/join';
    ui.notice = tr(
      '서버가 시작됐습니다. 채널에서 ' + join + ' 명령으로 참여 안내를 보내세요.',
      'Server started. Send ' + join + ' in the chat to share opt-in instructions.',
    );
  }
  ui.state = data;
  if (!data.rooms.some((r) => r.id === ui.selectedRoom)) ui.selectedRoom = data.rooms[0]?.id ?? '';
  const room = data.rooms.find((r) => r.id === ui.selectedRoom);
  if (!room?.projects.some((p) => p.id === ui.selectedProject))
    ui.selectedProject = room?.default || room?.projects[0]?.id || '';
}
export async function saveSettings() {
  if (!ui.config) return;
  ui.config = await api<Config>('config', {
    settings: ui.config.settings,
    secrets: ui.secrets,
    clear: ui.clear,
  });
  ui.secrets = {};
  ui.clear = [];
}
export async function inspect() {
  ui.environment = await api<Environment>('environment');
}
export async function prepareRunner() {
  try {
    await api('prepare', {});
  } catch (err) {
    if (err instanceof Error && err.message === 'sandbox') throw Error('runner-prepare');
    throw err;
  }
}
export async function boot() {
  ui.booting = true;
  ui.locked = '';
  try {
    const key = new URLSearchParams(location.hash.slice(1)).get('key');
    if (key) history.replaceState(null, '', location.pathname);
    const mode = await api<{ local: boolean; platforms?: Platform[] }>('mode');
    ui.local = mode.local;
    ui.platforms = mode.platforms ?? [];
    if (mode.local) {
      if (key) await api('session', { key });
      ui.config = await api<Config>('config');
      ui.setup = !ui.config.settings.enabled;
      setLang(ui.config.settings.language);
      if (ui.setup && !ui.config.handoff)
        inspect().catch(() => {
          ui.error = label('unavailable');
        });
    } else setLang(ui.lang);
    await refresh();
  } catch (e) {
    ui.locked = e instanceof Error ? e.message : 'unavailable';
  } finally {
    ui.booting = false;
  }
}
export function clock(at: number) {
  const s = Math.max(0, Math.ceil((at - ui.now) / 1000));
  return [Math.floor(s / 3600) || null, Math.floor(s / 60) % 60, s % 60]
    .filter((x) => x !== null)
    .map((n) => String(n).padStart(2, '0'))
    .join(':');
}
export function date(sec: number) {
  return new Date(sec * 1000).toLocaleString(ui.lang === 'ko' ? 'ko-KR' : 'en-GB', {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}
export async function sendAction(body: Record<string, unknown>) {
  await api('action', body);
  await refresh();
}
