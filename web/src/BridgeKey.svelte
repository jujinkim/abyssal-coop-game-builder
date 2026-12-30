<script lang="ts">
  import { onMount } from 'svelte';
  import { Download, RefreshCw } from '@lucide/svelte';
  import { ui, tr, api, perform } from './model.svelte';

  let {
    room,
    channel,
    showName = false,
  }: { room: string; channel: string; showName?: boolean } = $props();
  type Status = { configured: boolean; connected: boolean };
  type Info = {
    url: string;
    enabled: boolean;
    listening: boolean;
    rooms: { id: string; channels: Record<string, Status> }[];
  };
  let info = $state<Info>();
  let status = $state<Status>();
  let failed = $state(false);
  async function load() {
    failed = false;
    const result = await api<Info>('bridge');
    const links = result.rooms.find((r) => r.id === room)?.channels;
    if (!links || !Object.hasOwn(links, channel)) throw Error('changed');
    status = links[channel];
    info = result;
  }
  onMount(() => {
    load().catch(() => {
      failed = true;
    });
  });
  function download() {
    if (!status) return;
    const rotate = status.configured;
    if (
      rotate &&
      !confirm(
        tr(
          '기존 키는 즉시 만료됩니다. 새 연결 파일로 교체할까요?',
          'The old key expires immediately. Replace it with a new connection file?',
        ),
      )
    )
      return;
    void perform(
      tr('연결 파일 발급 중', 'Issuing connection file'),
      async () => {
        const credential = await api<{ url: string; token: string }>('bridge/key', {
          room,
          channel,
          rotate,
        });
        status = { configured: true, connected: false };
        const url = URL.createObjectURL(
          new Blob([JSON.stringify(credential) + '\n'], { type: 'application/json' }),
        );
        const link = document.createElement('a');
        link.download = 'acogb-bridge-' + channel + '.json';
        link.href = url;
        link.click();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
      },
      tr(
        '연결 파일을 발급했습니다. 이 채널의 봇에만 전달하세요.',
        'File issued. Share it only with the bot for this chat.',
      ),
    );
  }
</script>

<div class="hint">
  {#if showName}
    <strong>{tr('외부 봇', 'External bot')} · <code>{channel}</code></strong>
  {/if}
  <div class="line">
    <span class={['grow', { good: status?.connected && info?.enabled }]}>
      {failed
        ? tr('상태 확인 실패', 'Status unavailable')
        : !status
          ? tr('확인 중', 'Checking')
          : !status.configured
            ? tr('키 미발급', 'No key')
            : !info?.enabled
              ? tr('서버 시작 대기', 'Host disabled')
              : !info.listening
                ? tr('API 시작 대기', 'Waiting for API')
                : status.connected
                  ? tr('공지 수신 연결됨', 'Polling')
                  : tr('봇 연결 대기', 'Waiting for bot')}
    </span>
    <button
      type="button"
      class="bare"
      disabled={!!ui.busy}
      onclick={() => perform(tr('연결 확인 중', 'Checking connection'), load)}
    >
      <RefreshCw size={15} />{tr('연결 확인', 'Check connection')}
    </button>
  </div>
  {#if info}<code>{info.url}</code>{/if}
  {#if info?.enabled && status?.configured && !info.listening}
    <p>
      {tr(
        '잠시 후 다시 확인하세요. 계속 대기 중이면 서버 설정 → 봇 연결 → 외부 봇 API에서 다른 포트를 지정하고 봇의 연결 주소도 바꾸세요.',
        'Check again shortly. If the API stays offline, choose a different port in Server settings → Chat bots → Bot API and update the bot URL.',
      )}
    </p>
  {/if}
  <p>
    {tr(
      '파일에는 이 채팅방의 전용 키가 들어 있습니다. 서버를 시작하고 같은 PC의 봇에서 파일을 읽어 공지를 수신하세요. 파일을 잃어버리면 키를 교체하세요.',
      'This file contains a private key for one chat. Start the host and use the file to poll from your bot on this PC. Replace the key if the file is lost.',
    )}
  </p>
  <button type="button" class="button" disabled={!status || !!ui.busy} onclick={download}>
    <Download size={16} />{status?.configured
      ? tr('키 교체 및 다운로드', 'Replace key and download')
      : tr('연결 파일 발급', 'Get connection file')}
  </button>
</div>
