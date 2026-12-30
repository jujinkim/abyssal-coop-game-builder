<script lang="ts">
  import {
    CircleCheck,
    CircleAlert,
    RefreshCw,
    ArrowUpRight,
    GitBranch,
    Box,
    Cloud,
    Monitor,
  } from '@lucide/svelte';
  import { ui, tr, perform, inspect, label } from './model.svelte';
  import Sea from './Sea.svelte';
  const env = $derived(ui.environment);
  const rows = $derived([
    {
      name: tr('운영체제', 'Operating system'),
      desc: env ? env.os + ' · ' + env.arch : '',
      icon: Monitor,
      ok:
        !!env &&
        ['linux', 'darwin', 'windows'].includes(env.os) &&
        ['amd64', 'arm64'].includes(env.arch),
      url: '',
    },
    {
      name: 'Git',
      desc: tr('게임 버전 저장 및 복원', 'Version history and recovery'),
      icon: GitBranch,
      ok: env?.git,
      url: 'https://git-scm.com/downloads',
    },
    {
      name: 'Docker',
      desc:
        env?.dockerStatus && env.dockerStatus !== 'ok'
          ? label(env.dockerStatus)
          : tr('AI와 게임을 격리해 실행', 'Isolate agents and games'),
      icon: Box,
      ok: env?.runner,
      url: env?.docker ? '' : 'https://docs.docker.com/get-docker/',
    },
    {
      name: 'Wrangler',
      desc: tr('Cloudflare 배포 도구', 'Cloudflare deployment CLI'),
      icon: Cloud,
      ok: env?.wrangler,
      url: 'https://developers.cloudflare.com/workers/wrangler/install-and-update/',
    },
  ]);
</script>

<div class="hero">
  <Sea />
  <div class="heroText">
    <h1>
      {tr('단체방에서 아무 말이나 하세요.', 'Bring your group chat.')}<br /><em>
        {tr('게임이 됩니다.', 'Make a game.')}
      </em>
    </h1>
    <p>
      {tr('대화에서 시작해 함께 키우는 웹 게임', 'Build a living web game from everyday conversation.')}
    </p>
  </div>
</div>
<div class="titleRow">
  <h2>{tr('서버 환경 검사', 'Server checks')}</h2>
  <button
    class="bare"
    disabled={!!ui.busy}
    onclick={() => perform(tr('환경 검사 중', 'Checking'), inspect)}
  >
    <RefreshCw size={15} />{tr('다시 검사', 'Check again')}
  </button>
</div>
<div class="checklist">
  {#each rows as row}
    <div class="checkrow">
      <div class="toolIcon"><row.icon size={20} /></div>
      <div class="grow"><strong>{row.name}</strong><span>{row.desc}</span></div>
      {#if !env}<span class="muted">{tr('확인 중', 'Checking')}</span>
      {:else if row.ok}<span class="good"><CircleCheck size={16} />{tr('준비됨', 'Ready')}</span>
      {:else if row.url}<a class="warn" href={row.url} target="_blank" rel="noreferrer">
          {tr('설치 안내', 'Install')}<ArrowUpRight size={16} />
        </a>
      {:else}<span class="warn">
          <CircleAlert size={16} />{row.name === 'Docker'
            ? tr('확인 필요', 'Check required')
            : tr('미지원', 'Unsupported')}
        </span>{/if}
    </div>
  {/each}
</div>
<p class="footnote">
  {tr(
    '봇과 AI가 계속 작동하려면 이 PC를 켜 두세요. 프로그램 설치 후에는 심연빌더를 다시 실행하세요.',
    'Keep this computer on to run the bots and agents. Restart ACOGB after installing software.',
  )}
</p>
