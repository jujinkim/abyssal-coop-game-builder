<script lang="ts">
  import { Gamepad2, MessagesSquare, RefreshCw, LoaderCircle } from '@lucide/svelte';
  import { api, date, label, perform, refresh, tr, ui, type Waiting } from './model.svelte';
  import Sea from './Sea.svelte';

  let { room, waiting, owner }: { room: string; waiting: Waiting; owner: boolean } = $props();
  let name = $state(''),
    rules = $state(''),
    unit = $state('all'),
    amount = $state(1);
  const timed = $derived(unit === 'hours' || unit === 'days');
  const valid = $derived(!timed || (Number.isSafeInteger(amount) && amount > 0));
  const selected = $derived.by(() => {
    if (unit === 'all') return waiting.count;
    if (unit === 'new' || !valid) return 0;
    const hours = unit === 'days' ? amount * 24 : amount;
    return Object.entries(waiting.hours ?? {}).reduce(
      (n, [age, count]) => n + (Number(age) <= hours ? count : 0),
      0,
    );
  });
  const ready = $derived(
    owner &&
      !!name.trim() &&
      valid &&
      (unit === 'new' || selected > 0) &&
      !!ui.state?.online &&
      !waiting.queued &&
      !ui.busy,
  );

  function start(event: SubmitEvent) {
    event.preventDefault();
    if (!ready) return;
    if (
      unit !== 'all' &&
      !confirm(
        unit === 'new'
          ? tr(
              '모아 둔 대화를 모두 삭제하고 새 대화부터 시작할까요?',
              'Delete all saved messages and start with new chat?',
            )
          : tr(
              '선택한 기간 밖의 대화를 삭제하고 시작할까요?',
              'Delete messages outside the selected period and start?',
            ),
      )
    )
      return;
    void perform(tr('첫 게임 준비 중', 'Preparing first game'), async () => {
      await api('action', {
        kind: 'start-game',
        room,
        value: name.trim(),
        settings: { rules: rules.trim() },
        window: timed ? { unit, amount } : { unit },
      });
      if (!ui.local) waiting.queued = true;
      await refresh();
    });
  }
</script>

<section class="waitingRoom">
  <div class="hero">
    <Sea />
    <div class="heroText">
      <em><MessagesSquare size={17} /> {tr('첫 게임 준비', 'Before the first game')}</em>
      <h1>{tr('모은 대화', 'Messages saved')} {waiting.count.toLocaleString()}{tr('개', '')}</h1>
      <p>{tr('수집 시작', 'Collecting since')} · {date(waiting.since)}</p>
    </div>
  </div>
  <div class="line">
    <p class="grow">
      {tr(
        '참여 후 보낸 새 대화만 모읍니다. 채널에서',
        'Collecting only new messages after opt-in. Send',
      )} <code>!join</code>
      {tr('또는', 'or')} <code>/join</code>{tr(
        '으로 참여 방법을 확인하세요.',
        ' in the chat for instructions.',
      )}
    </p>
    <button
      class="bare"
      disabled={!!ui.busy}
      onclick={() => perform(tr('상태 확인 중', 'Checking status'), refresh)}
    >
      <RefreshCw size={15} />{tr('새로고침', 'Refresh')}
    </button>
  </div>
  {#if owner}
    <form onsubmit={start} class="section">
      <h2>
        <Gamepad2 size={20} />{tr('어떤 대화로 시작할까요?', 'Which messages should start the game?')}
      </h2>
      <fieldset disabled={waiting.queued || !!ui.busy}>
        <div class="grid">
          <label class="field">
            {tr('대화 범위', 'Message range')}
            <select bind:value={unit}>
              <option value="all">{tr('지금까지', 'All so far')}</option>
              <option value="hours">{tr('최근 N시간', 'Last N hours')}</option>
              <option value="days">{tr('최근 N일', 'Last N days')}</option>
              <option value="new">{tr('새 대화부터', 'New messages only')}</option>
            </select>
          </label>
          {#if timed}
            <label class="field">
              {unit === 'hours' ? tr('시간 수', 'Hours') : tr('일 수', 'Days')}
              <input type="number" min="1" step="1" required bind:value={amount} />
            </label>
          {/if}
        </div>
        <div class="hint" aria-live="polite">
          {#if !valid}
            <p>{tr('1 이상의 정수를 입력하세요.', 'Enter a positive whole number.')}</p>
          {:else if unit === 'new'}
            <p>
              {tr(
                '모아 둔 대화를 지우고 다음 수집 주기부터 시작합니다.',
                'Saved messages will be deleted. Development starts with the next collection.',
              )}
            </p>
          {:else}
            <strong>
              {tr('반영 예정', 'Selected')} <em>{selected.toLocaleString()}{tr('개', '')}</em> / {waiting.count.toLocaleString()}{tr(
                '개',
                '',
              )}
            </strong>
            {#if !selected}<p>
                {tr(
                  '이 기간에 모인 대화가 없습니다. 범위를 넓히거나 새 대화를 기다리세요.',
                  'No messages in this range. Choose a longer period or wait for new chat.',
                )}
              </p>{/if}
            <p>
              {tr(
                '최근 동기화 기준입니다. 서버가 요청을 처리할 때 범위를 다시 계산합니다.',
                'These counts reflect the latest sync. The host checks the range again when processing your request.',
              )}
            </p>
            {#if timed}
              <p>
                {unit === 'days' ? tr('1일은 24시간입니다. ', 'One day means 24 hours. ') : ''}{tr(
                  '기간 밖의 대화는 시작할 때 삭제됩니다.',
                  'Messages outside the range are deleted when the game starts.',
                )}
              </p>
            {/if}
          {/if}
        </div>
        <label class="field">
          {tr('게임 이름', 'Game name')}<input
            required
            maxlength="48"
            bind:value={name}
            placeholder={tr('예) 좀비식당', 'e.g. Zombie Diner')}
          />
        </label>
        <label class="field">
          {tr('프로젝트 절대 규칙 · 선택', 'Absolute rules · optional')}<textarea
            maxlength="4000"
            rows="2"
            bind:value={rules}></textarea>
        </label>
      </fieldset>
      <p>
        {tr(
          '선택한 대화로 개발을 시작하면 게임은 공개됩니다. AI와 호스팅 사용료가 발생할 수 있습니다.',
          'Starting development creates a public game. AI and hosting charges may apply.',
        )}
      </p>
      <div role="status">
        {#if waiting.queued}<p>
            <LoaderCircle size={17} class="spin" />
            {tr('서버의 시작 확인을 기다립니다.', 'Waiting for the host to start.')}
          </p>
        {:else if waiting.error}<p class="error">{label(waiting.error)}</p>{/if}
      </div>
      <button class="button primary" type="submit" disabled={!ready}>
        {unit === 'new'
          ? tr('새 대화부터 시작하기', 'Start fresh')
          : tr('대화로 시작하기', 'Start from chat')}
      </button>
    </form>
  {:else}
    <p class="hint">
      {tr(
        '방장이나 관리자가 대화 범위를 고르면 게임 개발이 시작됩니다.',
        'The room owner or administrator can start the game by selecting a range.',
      )}
    </p>
  {/if}
</section>

<style>
  .waitingRoom {
    max-width: 760px;
    margin: 28px auto;
  }
  .hero h1 {
    margin-top: 8px;
  }
  fieldset {
    border: 0;
    padding: 0;
    margin: 0;
    min-width: 0;
  }
  p code {
    white-space: nowrap;
  }
  .line {
    margin-top: 16px;
  }
  .hint p {
    margin-top: 5px;
  }
  .error {
    color: var(--err);
  }
  [role='status'] p {
    margin-top: 14px;
  }
  @media (max-width: 560px) {
    .grid {
      grid-template-columns: 1fr;
    }
    .line {
      align-items: flex-start;
      flex-direction: column;
      gap: 0;
    }
  }
</style>
