<script lang="ts">
  import { onMount } from 'svelte';
  import {
    Check,
    ArrowRight,
    ArrowLeft,
    Server,
    ArrowUpRight,
    Download,
    CheckCheck,
    BookOpen,
    Radio,
    ChevronRight,
  } from '@lucide/svelte';
  import {
    ui,
    tr,
    api,
    perform,
    refresh,
    saveSettings,
    prepareRunner,
    inspect,
    newRoom,
    newProject,
    roomInput,
    projectInput,
    label,
    type Health,
    type Room,
    type Project,
    type Platform,
    type Config,
  } from './model.svelte';
  import Secret from './Secret.svelte';
  import AgentFields from './AgentFields.svelte';
  import ProjectFields from './ProjectFields.svelte';
  import StartMode from './StartMode.svelte';
  import RoomFields from './RoomFields.svelte';
  import Start from './Start.svelte';
  import Connect from './Connect.svelte';
  import DockerAlert from './DockerAlert.svelte';
  import BridgeKey from './BridgeKey.svelte';
  const cfg = $derived(ui.config!);
  const set = $derived(cfg.settings);
  const step = $derived(set.step);
  const env = $derived(ui.environment);
  const titles = $derived([
    tr('시작하기', 'Get started'),
    tr('AI 에이전트', 'AI agents'),
    tr('봇 연결', 'Chat bots'),
    tr('Cloudflare 계정', 'Cloudflare account'),
    tr('대시보드와 감시', 'Dashboard and alerts'),
    tr('방과 첫 게임', 'Room and first game'),
    tr('연결 확인과 시작', 'Check and start'),
  ]);
  let room = $state<Room>(newRoom()),
    project = $state<Project>(newProject());
  let owner = $state(''),
    ownerPlatform = $state<Platform>('discord'),
    clearOwners = $state(false),
    pairCodes = $state<Record<string, string>>({});
  let accounts = $state<{ id: string; name: string }[]>([]);
  let health = $state<Health | null>(null);
  let autostart = $state(false);
  let later = $state(false);
  let adminPlatform = $state<Platform>('discord'),
    adminID = $state('');
  function assignAdmin(grant: boolean) {
    void perform(
      tr('권한 저장 중', 'Updating access'),
      async () => {
        await saveSettings();
        ui.config = await api<Config>('admin', {
          platform: adminPlatform,
          account: adminID.trim(),
          grant,
        });
        adminID = '';
      },
      tr('관리자 권한을 변경했습니다.', 'Administrator access updated.'),
    );
  }
  let existing = $derived(ui.state?.rooms.find((r) => r.id === room.id));
  let canStart = $derived(
    !!ui.state?.rooms.length &&
      ui.state.rooms.every(
        (r) => (r.default || r.waiting || (later && r.id === room.id)) && r.links?.length,
      ),
  );
  const busy = $derived(!!ui.busy);
  onMount(() => {
    const r = ui.state?.rooms.find((r) => r.id === ui.selectedRoom);
    if (r) {
      room = roomInput(r);
      later = !!r.waiting || (!r.default && set.step === 6);
      const p = r.projects.find((p) => p.id === ui.selectedProject) ?? r.projects[0];
      if (p) project = projectInput(p);
    }
  });
  async function saveRoom() {
    room.language = room.language || ui.lang;
    room = await api<Room>('room', { room, pairCodes, owner, ownerPlatform, clearOwners });
    owner = '';
    pairCodes = {};
    clearOwners = false;
    ui.selectedRoom = room.id;
    if (!later && project.name.trim()) {
      project.room = room.id;
      project = await api<Project>('project', project);
      ui.selectedProject = project.id;
    }
    await refresh();
    room.default = existing?.default ?? room.default;
  }
  function goto(target: number) {
    void perform(tr('설정 저장 중', 'Saving settings'), async () => {
      if (step === 5 && target === 6) {
        if (!room.name.trim() || (!later && !project.name.trim()) || !room.links?.length)
          throw Error('invalid');
        await saveRoom();
      }
      const old = set.step;
      set.step = target;
      set.language = ui.lang;
      try {
        await saveSettings();
      } catch (e) {
        set.step = old;
        throw e;
      }
      window.scrollTo({ top: 0 });
    });
  }
  function prepare() {
    void perform(
      tr(
        '격리 이미지 준비 중 · 첫 설치는 몇 분 걸립니다',
        'Preparing runner · first install can take several minutes',
      ),
      async () => {
        await saveSettings();
        try {
          await prepareRunner();
        } finally {
          await inspect();
          health = null;
        }
      },
      tr('격리 실행 환경 준비 완료', 'Runner ready'),
    );
  }
  function accountList(login: boolean) {
    void perform(
      login
        ? tr('브라우저에서 Cloudflare에 로그인하세요', 'Sign in to Cloudflare in your browser')
        : tr('계정 확인 중', 'Checking accounts'),
      async () => {
        await saveSettings();
        if (login) await api('login', {});
        accounts = await api('accounts', {});
        if (accounts.length === 1) set.account = accounts[0].id;
        await saveSettings();
      },
      tr('계정 목록을 불러왔습니다.', 'Accounts loaded.'),
    );
  }
  function provision() {
    void perform(
      tr('D1과 두 Worker를 구성하고 있습니다', 'Provisioning D1 and two Workers'),
      async () => {
        await saveSettings();
        await api('provision', {});
        ui.config = await api<Config>('config');
      },
      tr(
        '구성이 완료되었습니다. 아래 로그인 주소를 등록하세요.',
        'Provisioned. Register the callback URLs below.',
      ),
    );
  }
  function start() {
    void perform(
      tr('서버 시작 중', 'Starting server'),
      async () => {
        await saveSettings();
        if (autostart && !env?.autostart) await api('service', { action: 'install' });
        await api('enable', { enabled: true, waitingRoom: later ? room.id : undefined });
        ui.config = await api<Config>('config');
        await refresh();
        ui.setup = false;
      },
      tr(
        '서버가 시작되었습니다. 방에 참여 안내를 보낼 수 있습니다.',
        'Server started. You can now send the invitation.',
      ),
    );
  }
</script>

<div class="wizard">
  <aside>
    <div class="overline">
      {tr('서버 설정', 'Server setup')}<span class="index">
        {String(step + 1).padStart(2, '0')} / 07
      </span>
    </div>
    <div class="meter"><i style:width={((step + 1) / 7) * 100 + '%'}></i></div>
    <nav aria-label={tr('설정 단계', 'Setup steps')}>
      {#each titles as title, i}
        <button
          class={{ active: i === step, done: i < step }}
          aria-label={String(i + 1) + '. ' + title}
          aria-current={i === step ? 'step' : undefined}
          disabled={busy}
          onclick={() => goto(i)}
        >
          <span class="number">
            {#if i < step}<Check size={14} />{:else}{i + 1}{/if}
          </span>
          <span>{title}</span>{#if i === step}<ChevronRight class="tail" size={16} />{/if}
        </button>
      {/each}
    </nav>
    <a
      href="https://github.com/jujinkim/abyssal-coop-game-builder/blob/main/docs/install.md"
      class="doc"
      target="_blank"
      rel="noreferrer"
    >
      <BookOpen size={16} />{tr('설치 가이드', 'Installation guide')}<ArrowUpRight size={14} />
    </a>
  </aside>
  <section class="panel">
    {#if step !== 0}<h1>{titles[step]}</h1>{/if}
    {#if step === 0}
      <Start />
    {:else if step === 1}
      <p>
        {tr(
          '이 PC의 로컬 관리자가 봇과 배포를 관리합니다. 6단계에서 연결한 계정이 초기 방장입니다.',
          'The local administrator manages bots and hosting. The account paired in step 6 is the initial room owner.',
        )}
      </p>
      <details>
        <summary>{tr('봇 관리자 계정', 'Bot administrator accounts')} · {cfg.adminCount}</summary>
        <p>
          {tr(
            '여기에 등록한 계정은 모든 방의 관리 권한을 갖습니다. 채널 연결로 등록한 계정도 사용자 ID로 해제할 수 있습니다.',
            'These accounts manage all rooms. You can also revoke an account added by chat pairing using its user ID.',
          )}
        </p>
        <div class="grid">
          <label class="field">
            {tr('플랫폼', 'Platform')}<select bind:value={adminPlatform}>
              <option value="discord">Discord</option><option value="telegram">Telegram</option>
            </select>
          </label>
          <label class="field">
            {tr('사용자 ID', 'User ID')}<input
              inputmode="numeric"
              bind:value={adminID}
              autocomplete="off"
            />
          </label>
        </div>
        <div class="line">
          <button class="button" disabled={busy || !adminID} onclick={() => assignAdmin(true)}>
            {tr('관리자 추가', 'Add administrator')}
          </button>
          <button class="bare" disabled={busy || !adminID} onclick={() => assignAdmin(false)}>
            {tr('관리자 해제', 'Revoke administrator')}
          </button>
        </div>
      </details>
      <AgentFields bind:agent={set.agent} />
      <div class="grid">
        <label class="field">
          {tr('최대 동시 개발 수', 'Concurrent builds')}<input
            type="number"
            min="1"
            max="16"
            bind:value={set.concurrent}
          />
        </label>
        <label class="field">
          {tr('작업 제한 시간 · 분', 'Time limit · minutes')}<input
            type="number"
            min="1"
            max="180"
            bind:value={set.minutes}
          />
        </label>
      </div>
      {#each ['codex', 'claude'] as name}
        {#if set.agent.provider === name || set.agent.fallback === name}
          <div class="section">
            <h3>{name === 'codex' ? 'Codex' : 'Claude Code'}</h3>
            <p>
              {(name === 'codex' ? env?.codex : env?.claude)?.version ??
                tr(
                  '호스트 CLI 없음 · 격리 이미지에 포함됩니다.',
                  'Host CLI missing · included in the runner.',
                )}{(name === 'codex' ? env?.codexLogin : env?.claudeLogin)
                ? tr(' · 개인 로그인 감지', ' · Personal login detected')
                : ''}
            </p>
            <p>
              {tr(
                '자동 작업에는 별도 API 키를 사용하며 제공자 요금이 발생할 수 있습니다.',
                'Automation requires an API key. Provider usage charges may apply.',
              )}
              <a
                class="reference"
                href={name === 'codex'
                  ? 'https://platform.openai.com/api-keys'
                  : 'https://platform.claude.com/settings/keys'}
                target="_blank"
                rel="noreferrer"
              >
                {tr('키 발급', 'Create API key')} ↗
              </a>
            </p>
            <Secret {name} title={name === 'codex' ? 'OpenAI API key' : 'Anthropic API key'} />
            <button
              class="button"
              disabled={busy}
              onclick={() =>
                perform(
                  tr('키 확인 중', 'Checking key'),
                  async () => {
                    await saveSettings();
                    await api('agent', { name });
                  },
                  tr('인증 성공', 'Key verified'),
                )}
            >
              {tr('저장 및 키 확인', 'Save and verify')}
            </button>
          </div>
        {/if}
      {/each}
      <details>
        <summary>{tr('외부 에이전트 이미지', 'Custom agent image')}</summary>
        <label class="field">
          {tr('로컬 Docker 이미지 · 선택', 'Local Docker image · optional')}<input
            bind:value={set.runnerImage}
            placeholder="my-runner:v1"
          />
        </label>
      </details>
      <div class="section">
        <h3>{tr('격리 실행 환경', 'Isolated runner')}</h3>
        <p>
          {tr(
            'Docker에서 Codex와 Claude Code를 네트워크 없이 실행합니다. 에이전트에는 실제 키를 전달하지 않습니다.',
            'Docker runs both CLIs without network access. The host authenticates model requests.',
          )}
        </p>
        <DockerAlert status={env?.dockerStatus} setup />
        {#if env?.dockerStatus && !env.engine}
          <button
            class="button"
            disabled={busy}
            onclick={() => perform(tr('환경 검사 중', 'Checking'), inspect)}
          >
            <CheckCheck size={16} />{tr('다시 검사', 'Check again')}
          </button>
        {:else}
          <button class="button" disabled={busy} onclick={prepare}>
            {#if env?.runner}<Check size={16} />{tr(
                '이미지 다시 준비',
                'Prepare again',
              )}{:else}<Download size={16} />{tr('실행 이미지 준비', 'Prepare runner')}{/if}
          </button>
        {/if}
      </div>
    {:else if step === 2}
      <Connect />
    {:else if step === 3}
      <p>
        {tr(
          '기본 배포 위치는 Cloudflare Workers입니다. 로그인 또는 API 토큰 중 하나를 사용하세요.',
          'Cloudflare Workers is the default host. Sign in or provide an API token.',
        )}
      </p>
      <div class="section">
        <h3>Wrangler</h3>
        <p>
          {tr(
            'Node.js 설치 후 터미널에서 아래 명령을 실행하세요.',
            'Install Node.js, then run this command in a terminal.',
          )}
        </p>
        <pre>npm install -g wrangler@4.177.0</pre>
        <div class="line">
          <button class="button" disabled={busy} onclick={() => accountList(true)}>
            Wrangler {tr('로그인', 'login')}<ArrowUpRight size={16} />
          </button>
          <button class="bare" disabled={busy} onclick={() => accountList(false)}>
            {tr('기존 로그인 확인', 'Use existing login')}
          </button>
        </div>
      </div>
      <details open={!!cfg.configured.cloudflare}>
        <summary>{tr('API 토큰 사용', 'Use API token')}</summary>
        <p>
          <a
            class="reference"
            href="https://dash.cloudflare.com/?to=/:account/api-tokens"
            target="_blank"
            rel="noreferrer"
          >
            Cloudflare → Account API tokens
          </a> → Create Token → Workers Scripts · Edit, D1 · Edit
        </p>
        <Secret name="cloudflare" title="Cloudflare API token" />
        <button class="button" disabled={busy} onclick={() => accountList(false)}>
          {tr('저장 및 계정 확인', 'Save and list accounts')}
        </button>
      </details>
      {#if accounts.length}<label class="field">
          {tr('배포할 계정', 'Target account')}<select bind:value={set.account}>
            <option value="">{tr('선택', 'Choose')}</option>{#each accounts as acc}<option
                value={acc.id}
              >
                {acc.name} · {acc.id.slice(-6)}
              </option>{/each}
          </select>
        </label>
      {:else}<label class="field">
          {tr('Cloudflare 계정 ID', 'Cloudflare account ID')}<input
            bind:value={set.account}
            placeholder={tr('로그인하여 계정을 가져오거나 직접 입력', 'Sign in or enter manually')}
          />
        </label>{/if}
      <p class="hint">
        {tr(
          'Workers & Pages에서 workers.dev 하위 도메인을 먼저 등록하세요. 자동으로 유료 플랜으로 바꾸지 않습니다.',
          'Register your workers.dev subdomain under Workers & Pages. No automatic plan changes.',
        )}
      </p>
    {:else if step === 4}
      <p>
        {tr(
          '멤버 전용 대시보드와 독립 감시 Worker를 만듭니다. 이 PC가 90초 이상 응답하지 않으면 다음 점검 때 방에 알립니다.',
          'Create a members-only dashboard and an independent Worker. An outage is reported on the first check after 90 seconds without a heartbeat.',
        )}
      </p>
      {#each ['discord', 'telegram'] as platform}
        {#if cfg.configured[platform]}
          <div class="section">
            <h3>{platform === 'discord' ? 'Discord OAuth2' : 'Telegram Login'}</h3>
            <p>
              {platform === 'discord'
                ? 'Discord Developer Portal → OAuth2 → Client Secret → Reset Secret'
                : '@BotFather → My Bots → Bot Settings → Web Login'}
            </p>
            {#if platform === 'discord'}<label class="field">
                Application ID<input bind:value={set.discordClient} />
              </label>
            {:else}<label class="field">Client ID<input bind:value={set.telegramClient} /></label>{/if}
            <Secret name={platform + 'Secret'} title="Client Secret" />
            <p>
              {platform === 'discord'
                ? 'OAuth2 → Redirects → Add Redirect'
                : 'Web Login → Allowed URLs'}
            </p>
            <pre>{set.dashboard ||
                'https://acogb-dash-' +
                  cfg.instance +
                  '.<subdomain>.workers.dev'}/api/callback/{platform}</pre>
          </div>
        {/if}
      {/each}
      <div class="hint">
        <p>
          {tr(
            '선택한 계정에 Worker 두 개와 D1 데이터베이스 하나를 생성하거나 갱신합니다. 봇·로그인 키는 Worker Secrets에 저장합니다.',
            'Creates or updates two Workers and a D1 database in the selected account. Bot and sign-in keys go into Worker Secrets.',
          )}
        </p>
        <code>acogb-dash-{cfg.instance} · acogb-watch-{cfg.instance}</code>
      </div>
      <div class="line">
        <button class="button" disabled={busy || !set.account} onclick={provision}>
          <Server size={16} />{tr('Cloudflare 구성', 'Provision Cloudflare')}
        </button>
        {#if set.dashboard}<a class="reference" href={set.dashboard} rel="noreferrer" target="_blank">
            {tr('대시보드 열기', 'Open dashboard')} ↗
          </a>{/if}
      </div>
    {:else if step === 5}
      <RoomFields bind:room bind:pairCodes bind:owner bind:ownerPlatform bind:clearOwners />
      <div class="section">
        <h2>{tr('게임 프로젝트', 'Game project')}</h2>
        {#if existing?.waiting}
          <p>
            {tr(
              '대시보드에서 수집 기간을 고르고 게임을 시작하세요.',
              'Choose a time range on the dashboard to start your game.',
            )}
          </p>
        {:else}
          {#if !existing?.default}<StartMode bind:later />{/if}
          {#if !later}<ProjectFields bind:project creating />{/if}
        {/if}
      </div>
    {:else}
      <p>
        {later
          ? tr(
              '방만 초기화합니다. 참여 후 보낸 대화를 모으고 대시보드에서 게임을 시작할 때까지 개발을 보류합니다.',
              'Collect new chat after opt-in. Development waits until you start the game from the dashboard.',
            )
          : tr(
              '게임은 참여자가 보낸 첫 메시지를 수집한 뒤 만들어집니다.',
              'The first game is created after the first collection with an opted-in message.',
            )}
      </p>
      <div class="section">
        {#each ui.state?.rooms ?? [] as r}
          <div class="line">
            <strong class="grow">{r.name}</strong>{r.links?.length ?? 0}
            {tr('채널', 'chats')} · {r.projects.length}
            {tr('게임', 'games')}
          </div>
          {#each r.links?.filter((l) => l.platform === 'bridge') ?? [] as link (link.channel)}
            <BridgeKey room={r.id} channel={link.channel} showName />
          {/each}
        {:else}
          <p>{tr('먼저 방과 프로젝트를 저장하세요.', 'Save a room and project first.')}</p>
        {/each}
      </div>
      <DockerAlert status={health?.docker ?? env?.dockerStatus} setup />
      <div class="checklist">
        {#each [[tr('봇 연결', 'Bots'), health?.chat], ['AI', health?.agent], [tr('배포', 'Hosting'), health?.deployment]] as item}
          <div class="line">
            <strong class="grow">{item[0]}</strong><span class={{ good: item[1] === 'ok' }}>
              {label(item[1])}
            </span>
          </div>
        {/each}
      </div>
      <div class="line">
        <button
          class="button"
          disabled={busy}
          onclick={() =>
            perform(tr('연결 확인 중', 'Checking connections'), async () => {
              health = await api<Health>('check', {});
            })}
        >
          <CheckCheck size={17} />{tr('연결 테스트', 'Test connections')}
        </button>
      </div>
      <label class="switch">
        <input
          type="checkbox"
          checked={env?.autostart || autostart}
          disabled={env?.autostart}
          onchange={(e) => (autostart = e.currentTarget.checked)}
        />{tr('이 PC에 로그인하면 자동으로 시작', 'Start automatically at sign-in')}
      </label>
      <p>
        {tr(
          '서버를 시작한 후 대시보드에서 참여 안내를 보내세요. 참여에 동의한 뒤 보낸 새 대화만 반영합니다.',
          'Start the server, then send the invitation from the dashboard. Only new messages after consent are eligible.',
        )}
      </p>
    {/if}
    <div class="wizardEnd">
      {#if step > 0}<button class="bare" disabled={busy} onclick={() => goto(step - 1)}>
          <ArrowLeft size={17} />{tr('이전', 'Back')}
        </button>{:else}<span class="saved">
          <Server size={15} />{tr('로컬 설정', 'Local setup')}
        </span>{/if}
      <div class="grow"></div>
      {#if step !== 0}<button
          class="bare"
          disabled={busy}
          onclick={() =>
            perform(
              tr('저장 중', 'Saving'),
              async () => {
                await saveSettings();
                if (step === 5) await saveRoom();
              },
              tr('저장했습니다.', 'Saved.'),
            )}
        >
          {tr('저장', 'Save')}
        </button>{/if}
      {#if step < 6}
        <button class="button primary" disabled={busy} onclick={() => goto(step + 1)}>
          {tr('다음 단계', 'Continue')}<ArrowRight size={17} />
        </button>
      {:else}<button class="button primary" disabled={busy || !canStart} onclick={start}>
          <Radio size={17} />{tr('서버 시작', 'Start server')}
        </button>{/if}
    </div>
  </section>
</div>
