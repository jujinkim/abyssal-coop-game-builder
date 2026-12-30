<script lang="ts">
  import {
    Activity,
    ArrowUpRight,
    ChevronDown,
    Clock3,
    CodeXml,
    Gamepad2,
    History,
    MessagesSquare,
    Plus,
    Radio,
    RotateCcw,
    Send,
    Settings2,
    Star,
    Timer,
    UsersRound,
  } from '@lucide/svelte';
  import { ui, tr, api, perform, clock, date, label, sendAction, type Job } from './model.svelte';
  import Sea from './Sea.svelte';
  import Manage from './Manage.svelte';
  import WaitingRoom from './WaitingRoom.svelte';
  import DockerAlert from './DockerAlert.svelte';
  const snapshot = $derived(ui.state!);
  const room = $derived(snapshot.rooms.find((r) => r.id === ui.selectedRoom));
  const game = $derived(room?.projects.find((p) => p.id === ui.selectedProject));
  const health = $derived(snapshot.health);
  const dockerBlocked = $derived(!!health.docker && health.docker !== 'ok');
  const owner = $derived((room?.role ?? 0) >= 2);
  const active = $derived(
    game?.jobs.find((j) => j.state === 'running') ?? game?.jobs.find((j) => j.state === 'queued'),
  );
  let manage = $state(''),
    versions = $state(false),
    more = $state<Job[]>([]),
    end = $state(false);
  const history = $derived(
    [...(game?.jobs ?? []), ...more]
      .filter((j, i, a) => a.findIndex((x) => x.id === j.id) === i)
      .filter((j) => !versions || j.commit),
  );
  function select(id: string) {
    ui.selectedProject = id;
    more = [];
    end = false;
    versions = false;
  }
  function restore(commit: string) {
    if (
      !confirm(
        tr(
          '이 버전을 현재 규칙으로 검증하고 다시 배포할까요?',
          'Validate this version against the current rules and redeploy it?',
        ),
      )
    )
      return;
    void perform(
      tr('복원 예약 중', 'Queueing restore'),
      () => sendAction({ kind: 'restore', room: room?.id, project: game?.id, value: commit }),
      tr('복원을 예약했습니다.', 'Restore queued.'),
    );
  }
  function invite() {
    if (
      !confirm(
        tr(
          '연결된 모든 채널에 참여와 철회 안내를 보낼까요?',
          'Send opt-in and withdrawal instructions to all linked chats?',
        ),
      )
    )
      return;
    void perform(
      tr('안내 전송 중', 'Sending'),
      () => api('invite', { room: room?.id }),
      tr('참여 안내를 보냈습니다.', 'Invitation sent.'),
    );
  }
  async function loadMore() {
    const before = more.at(-1)?.id ?? game?.jobs.at(-1)?.id ?? 0;
    const items = await api<Job[]>('history?project=' + game?.id + '&before=' + before);
    more = [...more, ...items];
    end = items.length < 50;
  }
</script>

<div class="dashboard">
  {#if room}
    <div class="roomhead">
      <UsersRound size={19} />
      <select
        class="roomSelect"
        aria-label={tr('방 선택', 'Room')}
        value={room.id}
        onchange={(e) => {
          ui.selectedRoom = e.currentTarget.value;
          select(snapshot.rooms.find((r) => r.id === ui.selectedRoom)?.default ?? '');
        }}
      >
        {#each snapshot.rooms as r}<option value={r.id}>{r.name}</option>{/each}
      </select>
      <div class="grow"></div>
      {#if ui.local && snapshot.online}<button class="bare" onclick={invite}>
          <Send size={16} />{tr('참여 안내 보내기', 'Send invitation')}
        </button>{/if}
      {#if owner}<button class="bare" onclick={() => (manage = 'room')}>
          <Settings2 size={16} />{tr('방 설정', 'Room settings')}
        </button>{/if}
      {#if ui.local}<button class="bare" onclick={() => (manage = 'newRoom')}>
          <Plus size={16} />{tr('새 방', 'New room')}
        </button>{/if}
    </div>
    {#if !room.waiting}
      <nav class="projects" aria-label={tr('게임 프로젝트', 'Projects')}>
        {#each room.projects as p}
          <button
            class={{ chosen: p.id === game?.id }}
            aria-current={p.id === game?.id ? 'page' : undefined}
            onclick={() => select(p.id)}
          >
            {#if p.id === room.default}<Star
                size={13}
                fill="currentColor"
              />{/if}{p.name}{#if p.paused}<span>Ⅱ</span>{/if}
          </button>
        {/each}
        {#if owner}<button class="bare" onclick={() => (manage = 'create')}>
            <Plus size={16} />{tr('새 게임', 'New game')}
          </button>{/if}
      </nav>
    {/if}
    {#if !snapshot.online}<p class="hint warn">
        {tr('서버가 응답하지 않거나 중지되어 있습니다.', 'Server stopped or unavailable.')}
        {date(snapshot.seen)}
      </p>{/if}
    <DockerAlert status={health.docker} />
    {#if room.waiting}
      {#key room.id}
        <WaitingRoom room={room.id} waiting={room.waiting} {owner} />
      {/key}
    {:else if game}
      <div class="gameGrid">
        <section>
          <div class="preview">
            {#if game.url && game.url.startsWith('https://')}
              <iframe
                title={game.name}
                sandbox="allow-scripts"
                referrerpolicy="no-referrer"
                src={game.url}
              ></iframe>
            {:else}
              <Sea />
              <div class="waiting">
                <Gamepad2 size={32} />
                <h1>{game.name}</h1>
                <p>{tr('첫 번째 게임을 기다리고 있어요.', 'Waiting for the first build.')}</p>
              </div>
            {/if}
          </div>
          <div class="gameTitle">
            <div class="grow">
              <h2>{game.name}</h2>
              <span class="muted">
                {game.hosting === 'workers' ? 'Cloudflare Workers' : 'Cloudflare Tunnel'}{game.live
                  ? ' · ' + game.live.slice(0, 8)
                  : ''}
              </span>
            </div>
            {#if owner}<button
                aria-label={tr('게임 설정', 'Game settings')}
                class="button"
                onclick={() => (manage = 'project')}
              >
                <Settings2 size={17} />
              </button>{/if}
            {#if game.url?.startsWith('https://')}<a
                class="button primary"
                href={game.url}
                target="_blank"
                rel="noreferrer"
              >
                {tr('바로 플레이', 'Play now')}<ArrowUpRight size={17} />
              </a>{/if}
          </div>
        </section>
        <section class="current">
          <h3><Timer size={18} />{tr('다음 수집', 'Next collection')}</h3>
          <div class="time">
            {game.paused ? tr('중지됨', 'Paused') : snapshot.online ? clock(game.next * 1000) : '—'}
          </div>
          <div class="meter">
            <i
              style:width={Math.min(
                100,
                Math.max(0, 100 - (game.next * 1000 - ui.now) / game.schedule / 600),
              ) + '%'}
            ></i>
          </div>
          <div class="between">
            <span>
              <MessagesSquare size={15} />{game.count}{tr('개 대화', ' messages')}{game.imageCount
                ? ' · ' + game.imageCount + tr('개 이미지', ' images')
                : ''}
            </span><span>{game.schedule}{tr('분 간격', ' min')}</span>
          </div>
          <div class="section">
            <h3><CodeXml size={18} />{tr('개발 상태', 'Development')}</h3>
            <p>
              {active?.state === 'queued' && dockerBlocked
                ? label('runner-wait')
                : active
                  ? active.stage === 'deploy'
                    ? tr('배포 중', 'Deploying')
                    : label(active.stage || active.state)
                  : game.paused
                    ? tr('중지됨', 'Paused')
                    : tr('아이디어 수집 중', 'Collecting ideas')}
            </p>
            {#if !game.live && !active}<p>
                {tr('참여 후 채팅에', 'After joining, add')} <code>[{game.name}]</code>
                {tr('태그를 넣어 게임을 지정하세요.', 'to target this game.')}
              </p>{/if}
          </div>
          {#if game.poll}
            <div class="section">
              <h3><Radio size={18} />{tr('투표 중', 'Voting')} · {clock(game.poll.until)}</h3>
              <p>{game.poll.prompt}</p>
              {#each game.poll.options as option, i}<div class="between">
                  <span>{option}{game.poll.recommend === i ? ' ★' : ''}</span><b>
                    {game.poll.counts[i]}
                  </b>
                </div>{/each}
              <p>{tr('연결된 채팅에서 투표하세요.', 'Vote in the linked chat.')}</p>
            </div>
          {/if}
        </section>
      </div>
      <div class="lower">
        <section>
          <div class="titleRow">
            <h2><History size={20} />{tr('업데이트 기록', 'Updates')}</h2>
            <button class="bare" onclick={() => (versions = !versions)}>
              {versions ? tr('전체 기록', 'All updates') : tr('버전만 보기', 'Versions')}<ChevronDown
                size={14}
              />
            </button>
          </div>
          <div class="timeline">
            {#each history as job (job.id)}
              <article>
                <div class="between">
                  <strong>{job.commit ? job.commit.slice(0, 8) : label(job.state)}</strong><span>
                    {job.ended || job.started ? date(job.ended || job.started) : ''}
                  </span>
                </div>
                <p>
                  {job.state === 'queued' && dockerBlocked
                    ? label('runner-wait')
                    : job.result.summary || label(job.code ?? job.state)}
                </p>
                {#each job.result.decisions ?? [] as d}
                  <div class="decision">
                    <span class={{ muted: d.kind === 'discarded' }}>{label(d.kind)}</span>
                    <div>{d.change}<small>{d.reason}</small></div>
                  </div>
                {/each}
                {#if job.commit && job.commit !== game.live && owner}
                  <button class="bare" onclick={() => restore(job.commit!)}>
                    <RotateCcw size={14} />{tr('이 버전 복원', 'Restore version')}
                  </button>
                {/if}
              </article>
            {:else}
              <div class="empty">
                <Clock3 size={19} />{tr(
                  '개발이 시작되면 여기에 기록됩니다.',
                  'Builds will appear here.',
                )}
              </div>
            {/each}
          </div>
          {#if ui.local && !end && game.jobs.length >= 30}<button
              class="bare"
              onclick={() => perform(tr('불러오는 중', 'Loading'), loadMore)}
            >
              {tr('이전 기록', 'Load older')}
            </button>{/if}
        </section>
        <section class="health">
          <h2><Activity size={19} />{tr('서버 상태', 'Server health')}</h2>
          <div class="between">
            <span>PC</span><b>
              CPU {health.cpu === null ? '—' : health.cpu + '%'} · RAM {health.ram === null
                ? '—'
                : health.ram + '%'}
            </b>
          </div>
          {#each [['Docker', health.docker], ['AI', dockerBlocked ? 'runner-wait' : health.agent], [tr('배포', 'Hosting'), health.deployment], [tr('채팅', 'Chat'), health.chat]] as [name, value]}
            <div class="between">
              <span>{name}</span><span class={{ good: value === 'ok' }}>{label(value)}</span>
            </div>
          {/each}
          <div class="between"><span>{tr('계정 잔량', 'Balance')}</span>{label('unknown')}</div>
          {#if game.jobs[0]?.result.tokens}<div class="between">
              <span>
                {tr('최근 사용량', 'Last usage')}
              </span>{game.jobs[0].result.tokens.toLocaleString()} tokens
            </div>{/if}
          {#if ui.local && ui.config?.settings.dashboard}<a
              class="reference"
              href={ui.config.settings.dashboard}
              target="_blank"
              rel="noreferrer"
            >
              {tr('멤버 대시보드', 'Member view')} ↗
            </a>{/if}
        </section>
      </div>
    {:else}<div class="empty">{tr('첫 게임을 추가하세요.', 'Add a first game.')}</div>{/if}
    {#if manage}<Manage
        {room}
        {game}
        kind={manage}
        close={() => {
          manage = '';
        }}
      />{/if}
  {/if}
</div>
