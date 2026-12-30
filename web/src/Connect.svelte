<script lang="ts">
  import { ArrowUpRight, Check, KeyRound } from '@lucide/svelte';
  import { ui, tr, api, perform, saveSettings, type Platform } from './model.svelte';
  import Secret from './Secret.svelte';
  let tab = $state<Platform | 'bridge'>('discord');
  let application = $state('');
  const invite = $derived(
    /^[1-9][0-9]{15,21}$/.test(application.trim())
      ? 'https://discord.com/oauth2/authorize?client_id=' +
          application.trim() +
          '&scope=bot&permissions=3072&integration_type=0'
      : '',
  );
  const verified = $state<Record<string, { id: string; invite: string }>>({});
  function verify(platform: Platform | 'bridge') {
    if (platform === 'bridge') return;
    void perform(
      tr('봇 인증 확인 중', 'Checking bot'),
      async () => {
        await saveSettings();
        const info = await api<{ id: string; invite: string }>('link', { platform, channel: '' });
        verified[platform] = info;
        if (platform === 'discord' && ui.config) {
          ui.config.settings.discordClient = info.id;
          await saveSettings();
        }
      },
      tr('봇 인증 완료', 'Bot verified'),
    );
  }
</script>

<p>
  {tr(
    '한 플랫폼만 연결해도 시작할 수 있습니다. 기존 서버나 그룹을 사용해도 됩니다.',
    'One platform is enough. You can use an existing server or group.',
  )}
</p>
<div class="tabs">
  {#each ['discord', 'telegram'] as p}<button
      class={{ chosen: tab === p }}
      onclick={() => (tab = p as Platform)}
    >
      {p === 'discord' ? 'Discord' : 'Telegram'}{#if ui.config?.configured[p]}<Check size={15} />{/if}
    </button>{/each}
  <button class={{ chosen: tab === 'bridge' }} onclick={() => (tab = 'bridge')}>
    {tr('외부 봇 API', 'Bot API')}
  </button>
</div>
{#if tab === 'bridge' && ui.config}
  <h2>{tr('내 봇 연결하기', 'Connect your own bot')}</h2>
  <p>
    {tr(
      'Slack이나 카카오톡 등에서 동작하는 봇을 직접 연결할 수 있습니다. 플랫폼 로그인과 채팅 송수신은 외부 봇이 담당합니다.',
      'Connect your own chat bot. The bot handles platform sign-in and message delivery.',
    )}
  </p>
  <ol class="guide">
    <li>
      {tr(
        '6단계에서 플랫폼을 외부 봇 API로 선택하고 채팅방별 별칭을 추가하세요.',
        'In step 6, select Bot API and add one alias per chat.',
      )}
    </li>
    <li>
      {tr(
        '7단계에서 연결 파일을 발급하고 서버를 시작하세요.',
        'In step 7, download the connection file and start the server.',
      )}
    </li>
    <li>
      {tr(
        '같은 PC의 봇에서 파일을 읽고 공지 수신을 시작하세요.',
        'Load the file in the bot on this PC and start polling for notices.',
      )}
    </li>
  </ol>
  <label class="field">
    {tr('로컬 API 포트', 'Local API port')}
    <input
      type="number"
      min="1024"
      max="65535"
      step="1"
      required
      bind:value={ui.config.settings.bridgePort}
    />
  </label>
  <p class="hint">
    {tr(
      '전용 키가 있는 서버에서만 127.0.0.1로 열립니다. 외부 봇은 멤버 대시보드 로그인이나 관리자 권한을 제공하지 않습니다.',
      'Listens on 127.0.0.1 only when a key exists and the host is enabled. External bots do not grant dashboard or admin access.',
    )}
  </p>
  <a
    class="reference"
    target="_blank"
    rel="noreferrer"
    href="https://github.com/jujinkim/abyssal-coop-game-builder/blob/main/docs/bridge.md"
  >
    {tr('연동 규격과 예제', 'Protocol and example')} ↗
  </a>
{:else}
  {#if tab === 'discord'}
    <ol class="guide">
      <li>
        <a
          class="reference"
          href="https://discord.com/developers/applications"
          rel="noreferrer"
          target="_blank"
        >
          Discord Developer Portal <ArrowUpRight size={15} />
        </a> → New Application → Bot → Reset Token
      </li>
      <li>Bot → Privileged Gateway Intents → <b>Message Content Intent</b> → Save Changes</li>
      <li>
        {tr(
          '아래에서 토큰을 확인하고 초대 링크를 열어 서버를 선택하세요. 채널 보기와 메시지 보내기만 요청합니다.',
          'Verify the token below and use the invite link to select your server. Only View Channels and Send Messages are requested.',
        )}
      </li>
    </ol>
    <details>
      <summary>
        {tr('Default Install Settings가 안 보이나요?', 'Can’t find Default Install Settings?')}
      </summary>
      <p>
        {tr(
          'Installation → Install Link에서 Discord Provided Link를 선택하면 아래에 Default Install Settings가 나타납니다.',
          'In Installation → Install Link, select Discord Provided Link to reveal Default Install Settings.',
        )}
      </p>
      <p>
        {tr(
          '바로 초대하려면 General Information → Application ID에서 숫자만 복사하세요. 아래 칸에 봇 토큰을 넣지 마세요.',
          'Copy the number from General Information → Application ID. Paste it here to invite your bot directly. Keep your token out of this field.',
        )}
      </p>
      <label class="field">
        Application ID<input
          inputmode="numeric"
          maxlength="22"
          autocomplete="off"
          bind:value={application}
          placeholder={tr('숫자로 된 앱 ID', 'Numeric application ID')}
        />
      </label>
      {#if invite}<a class="button primary" href={invite} rel="noreferrer" target="_blank">
          {tr('기존 서버에 초대', 'Invite to server')}<ArrowUpRight size={17} />
        </a>{/if}
      <p>
        {tr(
          '서버 설치가 꺼져 있으면 Installation → Installation Contexts → Guild Install을 켜세요. 비공개 채널은 채널 편집 → 권한에서 봇을 추가하고 채널 보기와 메시지 보내기를 허용하세요.',
          'Enable Installation → Installation Contexts → Guild Install if disabled. For private channels, add the bot in Edit Channel → Permissions and allow View Channel and Send Messages.',
        )}
      </p>
    </details>
    <Secret name="discord" title={tr('Discord 봇 토큰', 'Discord bot token')} />
  {:else}
    <ol class="guide">
      <li>
        <a class="reference" href="https://t.me/BotFather" rel="noreferrer" target="_blank">
          @BotFather ↗
        </a>
        → /newbot → {tr('이름과 사용자명 입력', 'Choose a name and username')}
      </li>
      <li>
        {tr(
          '테스트 그룹에 봇을 추가하고 관리자 권한을 부여하세요. 다른 멤버의 가입 상태 확인에 필요합니다.',
          'Add the bot to a dedicated group as an administrator to verify other members.',
        )}
      </li>
      <li>
        {tr(
          '다른 웹훅이 연결된 봇은 사용할 수 없습니다. 그룹에서 AI 이용이 허용되는지 먼저 확인하세요.',
          'Use a bot without an existing webhook. Confirm AI use is allowed for the group.',
        )}
      </li>
    </ol>
    <Secret name="telegram" title={tr('Telegram 봇 토큰', 'Telegram bot token')} />
  {/if}
  <div class="line">
    <button
      class="button"
      disabled={!!ui.busy || (!ui.config?.configured[tab] && !ui.secrets[tab])}
      onclick={() => verify(tab)}
    >
      <KeyRound size={16} />{tr('저장 및 인증 확인', 'Save and verify')}
    </button>
    {#if verified[tab]}<a
        class="button primary"
        href={verified[tab].invite}
        target="_blank"
        rel="noreferrer"
      >
        {tr('봇 초대', 'Invite bot')}<ArrowUpRight size={17} />
      </a>{/if}
  </div>
  <p class="hint">
    {tr(
      '토큰은 이 PC에만 입력하세요. 채팅이나 공개 저장소에 공유하지 마세요. 봇 초대 후 6단계에서 채널을 연결합니다.',
      'Enter tokens on this PC only. Keep them out of chat and public repositories. Link the invited bot to a chat in step 6.',
    )}
  </p>
{/if}
