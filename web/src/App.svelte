<script lang="ts">
  import { onMount } from 'svelte';
  import {
    Settings2,
    X,
    CheckCircle2,
    LoaderCircle,
    LockKeyhole,
    LogOut,
    Languages,
    LayoutDashboard,
  } from '@lucide/svelte';
  import { ui, tr, boot, refresh, setLang, inspect, api, perform } from './model.svelte';
  import Setup from './Setup.svelte';
  import Handoff from './Handoff.svelte';
  import Dashboard from './Dashboard.svelte';
  import Sea from './Sea.svelte';
  onMount(() => {
    void boot();
    let fetching = false;
    const timer = setInterval(() => {
      ui.now = Date.now();
      if (
        ui.booting ||
        ui.locked ||
        (ui.setup && !ui.config?.handoff) ||
        document.hidden ||
        fetching ||
        ui.busy
      )
        return;
      const starting = ui.state?.setup?.queued || ui.state?.rooms.some((r) => r.waiting?.queued);
      if (ui.state && ui.now - last < (ui.local || starting ? 4000 : 30000)) return;
      fetching = true;
      last = ui.now;
      refresh()
        .catch((e) => {
          if (['auth', 'denied'].includes(e.message)) {
            ui.locked = e.message;
            ui.state = null;
          } else if (ui.state) ui.state.online = false;
        })
        .finally(() => (fetching = false));
    }, 1000);
    let last = Date.now();
    return () => clearInterval(timer);
  });
  function toggle() {
    ui.setup = !ui.setup;
    ui.error = '';
    ui.notice = '';
    if (ui.setup) {
      inspect().catch(() => {});
      if (ui.config) ui.config.settings.step = 0;
    } else void refresh();
  }
</script>

<header class="top">
  <div class="bar">
    <div class="logo">
      <img alt="" src="/mark.svg" width="34" height="34" />{tr(
        '심연빌더',
        'ACOGB',
      )}{#if ui.lang === 'ko'}<span>ACOGB</span>{/if}
    </div>
    <div class="tools">
      {#if ui.local && ui.config && ui.state?.rooms.length}
        <button class="bare" disabled={!!ui.busy} onclick={toggle}>
          {#if ui.setup}<LayoutDashboard size={17} />{tr('대시보드', 'Dashboard')}{:else}<Settings2
              size={17}
            />{tr('서버 설정', 'Server setup')}{/if}
        </button>
      {/if}
      <button
        class="bare lang"
        onclick={() => setLang(ui.lang === 'ko' ? 'en' : 'ko')}
        aria-label={tr('English로 보기', '한국어로 보기')}
      >
        <Languages size={17} />{tr('한국어', 'English')}
      </button>
      {#if !ui.local && !ui.booting && !ui.locked}<button
          class="bare signout"
          aria-label={tr('로그아웃', 'Sign out')}
          onclick={() =>
            perform('', async () => {
              await api('logout', {});
              location.reload();
            })}
        >
          <LogOut size={17} />
        </button>{/if}
    </div>
  </div>
</header>
<main>
  {#if ui.booting}
    <div class="center"><LoaderCircle class="spin" />{tr('연결 중', 'Connecting')}</div>
  {:else if ui.locked}
    <section class="login">
      <div class="scene"><Sea /></div>
      <div class="pad">
        <LockKeyhole size={24} color="var(--mint)" />
        <h1>
          {ui.local
            ? tr('이 PC에서 열어 주세요', 'Open on the server PC')
            : tr('방 멤버 로그인', 'Room member sign-in')}
        </h1>
        {#if ui.local}
          <p>
            {tr(
              '심연빌더를 다시 실행하면 인증된 설정 화면이 열립니다.',
              'Relaunch ACOGB to open the authenticated console.',
            )}
          </p>
        {:else}
          <p>
            {ui.locked === 'denied'
              ? tr('연결된 채널의 멤버인지 확인하세요.', 'Check membership in a linked channel.')
              : tr(
                  '게임을 만드는 단체방 계정으로 로그인하세요.',
                  'Use the account you use in a linked chat.',
                )}
          </p>
          {#each ui.platforms as platform}<a class="button primary" href={'/api/login/' + platform}>
              {platform === 'discord' ? 'Discord' : 'Telegram'}
              {tr('로그인', 'sign-in')}
            </a>{:else}<p>{tr('로그인 설정을 확인하세요.', 'Check sign-in configuration.')}</p>{/each}
        {/if}
        <button class="bare" onclick={() => boot()}>{tr('다시 시도', 'Retry')}</button>
      </div>
    </section>
  {:else if ui.config?.handoff || ui.state?.setup}
    {#key ui.selectedRoom}
      <Handoff />
    {/key}
  {:else if ui.setup && ui.config}
    <Setup />
  {:else if ui.state}
    <Dashboard />
  {/if}
</main>
{#if ui.error || ui.busy || ui.notice}
  <div class={['toast', { failure: !!ui.error }]} role="status" aria-live="polite">
    {#if ui.busy}<LoaderCircle size={19} class="spin" />{:else if !ui.error}<CheckCircle2
        size={19}
      />{/if}
    <span>{ui.error || ui.busy || ui.notice}</span>
    {#if !ui.busy}<button
        class="bare"
        aria-label={tr('닫기', 'Close')}
        onclick={() => {
          ui.error = '';
          ui.notice = '';
        }}
      >
        <X size={16} />
      </button>{/if}
  </div>
{/if}
