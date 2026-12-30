<script lang="ts">
  import { onMount } from 'svelte';
  import { Copy, Link2, Trash2, Check, Radio } from '@lucide/svelte';
  import BridgeKey from './BridgeKey.svelte';
  import {
    ui,
    tr,
    api,
    perform,
    clock,
    saveSettings,
    type Room,
    type Platform,
    type Pair,
  } from './model.svelte';
  let {
    room = $bindable(),
    pairCodes = $bindable<Record<string, string>>({}),
    owner = $bindable(''),
    ownerPlatform = $bindable('discord'),
    clearOwners = $bindable(false),
  }: {
    room: Room;
    pairCodes?: Record<string, string>;
    owner?: string;
    ownerPlatform?: Platform;
    clearOwners?: boolean;
  } = $props();
  let pair = $state<Pair | null>(null);
  let platform = $state<Platform | 'bridge'>('discord');
  let alias = $state('');
  const validAlias = $derived(
    /^[a-z0-9][a-z0-9-]{0,39}$/.test(alias) &&
      !room.links?.some((l) => l.platform === 'bridge' && l.channel === alias),
  );
  let manual = $state({ channel: '', guild: '' });
  function link() {
    void perform(tr('연결 준비 중', 'Starting pairing'), async () => {
      await saveSettings();
      pair = await api<Pair>('pair', { platform });
    });
  }
  let copied = $state(false);
  let command = $derived((platform === 'discord' ? '!link ' : '/link ') + (pair?.code ?? ''));
  onMount(() => {
    if (!ui.config?.configured.discord && ui.config?.configured.telegram) platform = 'telegram';
    const update = async () => {
      if (!pair || pair.link || pair.expires * 1000 <= Date.now()) return;
      const next = await api<Pair>('pair');
      if (next.code !== pair?.code) return;
      if (next.link) {
        pair = next;
        pairCodes[next.link.platform + ':' + next.link.channel] = next.code;
        if (!room.links?.some((l) => l.platform === next.platform && l.channel === next.link?.channel))
          room.links = [...(room.links ?? []), next.link];
      }
    };
    const timer = setInterval(() => {
      update().catch(() => {});
    }, 1800);
    return () => clearInterval(timer);
  });
</script>

<div class="grid roomname">
  <label class="field">
    {tr('방 이름', 'Room name')}<input
      bind:value={room.name}
      maxlength="48"
      placeholder={tr('예) 심해 탐험대', 'e.g. Deep Divers')}
    />
  </label>
  <label class="field">
    {tr('공지 언어', 'Chat language')}<select bind:value={room.language}>
      <option value="ko">한국어</option><option value="en">English</option>
    </select>
  </label>
</div>
<label class="field">
  {tr('방 규칙', 'Room rules')}
  <textarea
    rows="2"
    placeholder={tr('모든 게임에 공통으로 적용할 규칙', 'Shared by every game in this room')}
    bind:value={room.rules}></textarea>
</label>
<h3>{tr('연결 채널', 'Linked chats')}</h3>
{#each room.links ?? [] as l, i}
  <div class="line">
    <div class="grow">
      <strong>
        {l.platform === 'bridge'
          ? tr('외부 봇 API', 'Bot API')
          : l.platform === 'discord'
            ? 'Discord'
            : 'Telegram'}
      </strong> <code>{l.channel}</code>
    </div>
    {#if l.platform !== 'bridge'}
      <button
        class="bare"
        onclick={() =>
          perform(
            tr('권한 확인 중', 'Checking permissions'),
            () => api('link', l),
            tr('채널 권한 확인 완료', 'Channel permissions verified'),
          )}
      >
        {tr('확인', 'Verify')}
      </button>
    {/if}
    <button
      class="bare"
      aria-label={tr('채널 삭제', 'Remove channel')}
      onclick={() => {
        if (
          l.platform === 'bridge' &&
          room.id &&
          !confirm(
            tr(
              '저장하면 이 채널의 키와 참여 동의, 미처리 대화와 미발송 공지가 삭제됩니다. 연결을 해제할까요?',
              'Saving removes this key, consent records, pending messages and unsent notices. Unlink this chat?',
            ),
          )
        )
          return;
        room.links = room.links?.filter((_, k) => k !== i);
        delete pairCodes[l.platform + ':' + l.channel];
        pair = null;
      }}
    >
      <Trash2 size={16} />
    </button>
  </div>
  {#if l.platform === 'bridge'}
    {#if ui.state?.rooms
      .find((r) => r.id === room.id)
      ?.links?.some((v) => v.platform === 'bridge' && v.channel === l.channel)}
      {#key room.id + ':' + l.channel}<BridgeKey room={room.id} channel={l.channel} />{/key}
    {:else}
      <p class="hint">
        {tr(
          '방 저장 후 다음 단계 또는 방 설정에서 연결 파일을 발급하세요.',
          'Save the room, then get the connection file in the next step or Room settings.',
        )}
      </p>
    {/if}
  {:else if l.platform === 'telegram'}
    <label class="switch">
      <input type="checkbox" bind:checked={l.telegramApproved} />{tr(
        '이 그룹의 AI 이용 허용 조건과 참여자별 명시적 동의 절차를 확인했습니다.',
        'I verified that AI use is permitted here and individual consent is in place.',
      )}
    </label>
    <a
      class="reference"
      href="https://telegram.org/tos/content-licensing"
      target="_blank"
      rel="noreferrer"
    >
      {tr('Telegram 데이터 이용 조건', 'Telegram content terms')} ↗
    </a>
  {/if}
{/each}
<div class="line">
  <select
    aria-label={tr('플랫폼', 'Platform')}
    bind:value={platform}
    onchange={() => {
      pair = null;
      copied = false;
    }}
  >
    <option value="discord">Discord</option><option value="telegram">Telegram</option>
    <option value="bridge">{tr('외부 봇 API', 'Bot API')}</option>
  </select>
  {#if platform !== 'bridge'}
    <button class="button" disabled={!!ui.busy || !ui.config?.configured[platform]} onclick={link}>
      <Link2 size={17} />{tr('연결 코드 발급', 'Pair chat')}
    </button>
  {/if}
</div>
{#if platform === 'bridge'}
  <label class="field">
    {tr('외부 채널 별칭', 'External chat alias')}
    <input
      bind:value={alias}
      maxlength="40"
      placeholder="kakao-lounge"
      autocomplete="off"
      spellcheck="false"
    />
  </label>
  <p>
    {tr(
      '채팅방마다 다른 별칭을 사용하세요. 영문 소문자나 숫자로 시작하고 하이픈을 쓸 수 있습니다. 실제 계정 정보나 토큰을 입력하지 마세요.',
      'Use a unique alias per chat. Start with a lowercase letter or number. Hyphens are allowed. Keep account details and keys out of this field.',
    )}
  </p>
  <button
    class="button"
    disabled={!validAlias || !!ui.busy}
    onclick={() => {
      room.links = [...(room.links ?? []), { platform: 'bridge', channel: alias }];
      alias = '';
    }}
  >
    <Link2 size={17} />{tr('외부 채널 추가', 'Add external chat')}
  </button>
{:else if !ui.config?.configured[platform]}<p>
    {tr('봇 연결 단계에서 먼저 토큰을 저장하세요.', 'Save a bot token in the chat step first.')}
  </p>{/if}
{#if pair}
  {#if pair.link}<p class="good">
      <Check size={16} />{tr(
        '채널 확인됨. 저장하면 명령을 보낸 계정이 봇 관리자로 등록됩니다.',
        'Chat found. Saving makes the sending account a bot administrator.',
      )}
    </p>
  {:else if pair.expires * 1000 > ui.now}
    <div class="hint">
      <p>
        <Radio size={16} />
        {tr(
          '연결할 채널에 아래 명령을 보내세요. 이 코드를 다른 사람에게 공유하지 마세요.',
          'Send this command in the intended chat. Do not give this code to anyone else.',
        )}
      </p>
      <div class="line">
        <code class="grow">{command}</code><span class="mono">{clock(pair.expires * 1000)}</span><button
          class="bare"
          aria-label={tr('코드 복사', 'Copy code')}
          onclick={async () => {
            await navigator.clipboard.writeText(command);
            copied = true;
          }}
        >
          {#if copied}<Check size={16} />{:else}<Copy size={16} />{/if}
        </button>
      </div>
    </div>
  {:else}<p>
      {tr('코드가 만료되었습니다. 새로 발급하세요.', 'Code expired. Generate a new one.')}
    </p>{/if}
{/if}
<details>
  <summary>{tr('직접 연결·방장 지정', 'Manual link and room owner')}</summary>
  {#if platform !== 'bridge'}
    <div class="grid">
      {#if platform === 'discord'}<label class="field">
          {tr('서버 ID', 'Guild ID')}<input inputmode="numeric" bind:value={manual.guild} />
        </label>{/if}
      <label class="field">
        {platform === 'discord'
          ? tr('채널 ID', 'Channel ID')
          : tr('그룹 ID · 음수', 'Group ID · negative')}<input bind:value={manual.channel} />
      </label>
    </div>
    <button
      class="button"
      disabled={!manual.channel}
      onclick={() => {
        room.links = [
          ...(room.links ?? []),
          { platform, channel: manual.channel, guild: platform === 'discord' ? manual.guild : '' },
        ];
        manual = { channel: '', guild: '' };
      }}
    >
      {tr('채널 추가', 'Add channel')}
    </button>
  {/if}
  <div class="grid">
    <label class="field">
      {tr('방장 플랫폼', 'Owner platform')}<select bind:value={ownerPlatform}>
        <option value="discord">Discord</option><option value="telegram">Telegram</option>
      </select>
    </label>
    <label class="field">
      {tr('방장 사용자 ID · 선택', 'Owner ID · optional')}<input
        bind:value={owner}
        inputmode="numeric"
        placeholder={tr('기본값은 봇 관리자', 'Defaults to bot admin')}
      />
    </label>
  </div>
  {#if room.id}<label class="switch">
      <input type="checkbox" bind:checked={clearOwners} />{tr(
        '기존 방장 지정 해제',
        'Remove current owner assignments',
      )}
    </label>{/if}
</details>
