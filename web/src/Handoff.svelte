<script lang="ts">
  import { ArrowUpRight, Gamepad2, UsersRound, Radio, LoaderCircle } from '@lucide/svelte';
  import {
    api,
    boot,
    collectSettings,
    label,
    newProject,
    perform,
    refresh,
    tr,
    ui,
  } from './model.svelte';
  import ProjectFields from './ProjectFields.svelte';
  import StartMode from './StartMode.svelte';
  import Sea from './Sea.svelte';
  import DockerAlert from './DockerAlert.svelte';

  const setup = $derived(ui.state?.setup);
  const platform = $derived(ui.config?.handoff || setup?.platform);
  const service = $derived(platform === 'discord' ? 'Discord' : 'Telegram');
  const join = $derived(platform === 'discord' ? '!join' : '/join');
  let later = $state(false);
  let roomName = $state(''),
    roomRules = $state(''),
    project = $state(newProject());
  const ready = $derived(
    !!roomName.trim() &&
      (later || !!project.name.trim()) &&
      !!ui.state?.online &&
      !setup?.queued &&
      !ui.busy,
  );

  function start(event: SubmitEvent) {
    event.preventDefault();
    if (!ready || !setup) return;
    void perform(tr('시작 요청 중', 'Requesting start'), async () => {
      await api('action', {
        kind: later ? 'room-only' : 'first-game',
        room: ui.selectedRoom,
        roomName: roomName.trim(),
        roomRules: roomRules.trim(),
        value: later ? undefined : project.name.trim(),
        settings: later ? undefined : { ...collectSettings(project), rules: project.rules.trim() },
      });
      if (ui.state?.setup) ui.state.setup.queued = true;
      await refresh();
    });
  }
  function cancel() {
    if (
      !confirm(
        tr(
          '이관을 취소하고 로컬에서 계속할까요? 저장된 키와 Cloudflare 자원은 유지됩니다.',
          'Cancel handoff and continue locally? Saved keys and Cloudflare resources will be kept.',
        ),
      )
    )
      return;
    void perform(tr('이관 취소 중', 'Cancelling handoff'), async () => {
      await api('handoff/cancel', {});
      await boot();
    });
  }
</script>

{#if ui.local && ui.config?.handoff}
  <section class="login">
    <div class="scene"><Sea /></div>
    <div class="pad">
      <em>{service} · {tr('연결 완료', 'Linked')}</em>
      <h1>{tr('대시보드에서 이어서 설정', 'Continue in the dashboard')}</h1>
      <DockerAlert status={ui.state?.health?.docker} preview />
      <p>
        {tr(
          '연결 명령을 보낸 계정으로 로그인하세요. 방만 초기화하거나 게임을 바로 만들 수 있습니다.',
          'Sign in with the account that sent the link command. Set up the room alone or create the first game now.',
        )}
      </p>
      <a
        class="button primary"
        href={ui.config.settings.dashboard}
        target="_blank"
        rel="noopener noreferrer"
      >
        {tr('대시보드 열기', 'Open dashboard')}
        <ArrowUpRight size={18} />
      </a>
      <details>
        <summary>{tr('로그인 콜백 주소', 'Sign-in callback URL')}</summary>
        <pre>{ui.config.settings.dashboard}/api/callback/{ui.config.handoff}</pre>
      </details>
      <button class="bare" disabled={!!ui.busy} onclick={cancel}>
        {tr('이관 취소', 'Cancel handoff')}
      </button>
    </div>
  </section>
{:else if setup}
  <form class="first" onsubmit={start}>
    <div class="titleRow"><em><Radio size={16} /> {service} · {tr('관리자', 'Administrator')}</em></div>
    <h1>{tr('방 초기 설정', 'Set up your room')}</h1>
    <DockerAlert status={ui.state?.health?.docker} preview />
    <p>
      {tr(
        '방 이름을 정하고 첫 게임을 언제 만들지 선택하세요.',
        'Name the room and choose when to create your first game.',
      )}
    </p>
    <fieldset disabled={setup.queued || !!ui.busy}>
      <section class="section">
        <h2><UsersRound size={19} />{tr('연결한 방', 'Linked room')}</h2>
        <label class="field">
          {tr('방 이름', 'Room name')}
          <input
            required
            maxlength="48"
            placeholder={tr('예) 심해 탐험대', 'e.g. Deep Divers')}
            bind:value={roomName}
          />
        </label>
        <label class="field">
          {tr('방 공통 규칙', 'Room rules')}
          <textarea
            rows="2"
            maxlength="4000"
            placeholder={tr('모든 게임에 적용할 규칙 · 선택', 'Apply to every game · optional')}
            bind:value={roomRules}></textarea>
        </label>
      </section>
      <section class="section">
        <h2><Gamepad2 size={20} />{tr('첫 게임', 'First game')}</h2>
        <StartMode bind:later />
        {#if !later}<ProjectFields bind:project creating />{/if}
      </section>
    </fieldset>
    <div class="hint">
      <p>
        {tr(
          '참여에 동의한 사람의 대화만 반영합니다. 시작 후 채널에서',
          'Only messages from participants who opt in are used. After starting, send',
        )} <code>{join}</code>
        {tr('명령으로 참여 안내를 보내세요.', 'in the chat to share opt-in instructions.')}
      </p>
      <p>
        {tr(
          '게임 개발을 시작하면 결과는 Cloudflare Workers에 공개됩니다. AI와 호스팅 사용료가 발생할 수 있습니다.',
          'When development starts, the game is published on Cloudflare Workers. AI and hosting charges may apply.',
        )}
      </p>
    </div>
    <div role="status" aria-live="polite">
      {#if !ui.state?.online}
        <p class="issue">
          {tr(
            '서버 연결을 기다리고 있습니다. 서버에서 acogb setup을 다시 실행해 상태를 확인하세요.',
            'Waiting for the host. Run acogb setup again on the server to check its status.',
          )}
        </p>
      {:else if setup.queued}
        <p>
          <LoaderCircle size={18} class="spin" />
          {tr(
            '서버의 시작 확인을 기다립니다. 보통 30초 안에 대시보드로 이동합니다.',
            'Waiting for the host to start. The dashboard normally opens within 30 seconds.',
          )}
        </p>
      {:else if setup.error}
        <p class="issue">{label(setup.error)}</p>
      {/if}
    </div>
    <div class="line">
      <button type="submit" class="button primary" disabled={!ready}>
        {later
          ? tr('방 초기화 및 수집 시작', 'Set up room and collect')
          : tr('첫 게임 시작', 'Start first game')}
      </button>
      <button
        type="button"
        class="bare"
        disabled={!!ui.busy}
        onclick={() => perform(tr('상태 확인 중', 'Checking status'), refresh)}
      >
        {tr('상태 확인', 'Check status')}
      </button>
    </div>
  </form>
{/if}

<style>
  .first {
    width: min(680px, calc(100% - 36px));
    margin: clamp(24px, 5vh, 54px) auto 84px;
  }
  fieldset {
    border: 0;
    padding: 0;
    margin: 0;
    min-width: 0;
  }
  .hint code {
    display: inline;
    font-size: inherit;
  }
  .issue {
    color: var(--err);
  }
</style>
