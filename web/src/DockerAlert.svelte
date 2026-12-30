<script lang="ts">
  import { ArrowUpRight, Download, RefreshCw, TriangleAlert } from '@lucide/svelte';
  import { api, label, perform, prepareRunner, refresh, tr, ui } from './model.svelte';

  let {
    status,
    setup = false,
    preview = false,
  }: {
    status?: string;
    setup?: boolean;
    preview?: boolean;
  } = $props();

  function advice(code: string) {
    switch (code) {
      case 'docker-missing':
        return tr(
          '서버에 Docker를 설치하세요. 이미 설치했다면 실행 계정의 PATH를 확인하고 심연빌더를 다시 시작하세요.',
          'Install Docker on the host. If installed, check the service account’s PATH and restart ACOGB.',
        );
      case 'docker-offline':
        return tr(
          '서버에서 Docker Desktop 또는 Docker Engine을 시작하세요. docker info로 연결을 확인하세요.',
          'Start Docker Desktop or Docker Engine on the host. Check the connection with docker info.',
        );
      case 'docker-denied':
        return tr(
          '심연빌더 실행 계정에 Docker 사용 권한이 있는지 확인하고 같은 계정에서 docker info를 실행하세요.',
          'Check the ACOGB service account’s Docker permissions. Run docker info as that account.',
        );
      case 'docker-timeout':
        return tr(
          '서버에서 Docker 시작이 끝날 때까지 기다린 뒤 docker info가 응답하는지 확인하세요.',
          'Wait for Docker to finish starting on the host and verify that docker info responds.',
        );
      case 'docker-platform':
        return tr(
          'Docker를 Linux 컨테이너 모드로 전환하고 Linux용 이미지를 준비하세요.',
          'Switch Docker to Linux containers and prepare a Linux runner image.',
        );
      case 'runner-missing':
        return tr(
          '서버에서 실행 이미지 준비를 누르거나 터미널에서 acogb prepare를 실행하세요. 첫 준비에는 인터넷 연결이 필요합니다.',
          'On the host, select Prepare runner or run acogb prepare in a terminal. The first build needs internet access.',
        );
      case 'custom-runner-missing':
        return tr(
          '서버 설정 → AI 에이전트에서 이미지 이름과 태그를 확인하고 해당 이미지를 서버에 준비하세요.',
          'Verify the image name and tag under Server setup → AI agents and make the image available on the host.',
        );
      default:
        return tr(
          '서버에서 docker info와 docker image ls를 확인하고 다시 검사하세요.',
          'Check docker info and docker image ls on the host, then retry.',
        );
    }
  }

  function recheck() {
    void perform(
      tr('서버 상태 확인 중', 'Checking host'),
      async () => {
        await api('check', {});
        await refresh();
      },
      tr('서버 상태를 갱신했습니다.', 'Host status updated.'),
    );
  }

  function prepare() {
    void perform(
      tr(
        '실행 이미지 준비 중 · 몇 분 걸릴 수 있습니다',
        'Preparing runner · this can take several minutes',
      ),
      async () => {
        await prepareRunner();
        await refresh();
      },
      tr(
        '이미지를 준비했습니다. 서버 상태를 다시 확인합니다.',
        'Runner prepared. Rechecking host status.',
      ),
    );
  }
</script>

{#if status && status !== 'ok'}
  <div class="dockerAlert" role="alert">
    <TriangleAlert size={21} aria-hidden="true" />
    <div>
      <strong>{label(status)}</strong>
      <p>
        {#if setup || preview}
          {tr(
            '방 연결과 대화 수집은 진행할 수 있습니다. 게임 개발은 Docker가 준비될 때까지 대기합니다.',
            'You can connect the chat and collect messages. Development will wait for Docker.',
          )}
        {:else if ui.state?.online}
          {tr(
            'AI 작업과 게임 테스트를 격리할 수 없어 개발을 보류했습니다. 참여한 분들의 대화는 계속 모읍니다. 복구되면 대기 작업을 자동으로 재개합니다.',
            'Development is on hold until Docker can isolate AI tasks and game tests. Opted-in messages are still collected. Queued work resumes automatically after recovery.',
          )}
        {:else}
          {tr('서버가 마지막으로 보고한 상태입니다.', 'Last status reported by the host.')}
        {/if}
      </p>
      <p class="action"><b>{tr('서버 관리자', 'Host administrator')}</b> · {advice(status)}</p>
      {#if status === 'docker-missing' || (ui.local && !setup)}
        <div class="actions">
          {#if status === 'docker-missing'}
            <a
              class="reference"
              href="https://docs.docker.com/get-docker/"
              target="_blank"
              rel="noreferrer"
            >
              {tr('Docker 설치 안내', 'Docker installation guide')}<ArrowUpRight size={15} />
            </a>
          {/if}
          {#if ui.local && !setup}
            {#if status === 'runner-missing'}
              <button class="button" type="button" disabled={!!ui.busy} onclick={prepare}>
                <Download size={16} />{tr('실행 이미지 준비', 'Prepare runner')}
              </button>
            {/if}
            <button class="bare" type="button" disabled={!!ui.busy} onclick={recheck}>
              <RefreshCw size={15} />{tr('다시 검사', 'Check again')}
            </button>
          {/if}
        </div>
      {/if}
    </div>
  </div>
{/if}

<style>
  .dockerAlert {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    align-items: start;
    gap: 12px;
    margin: 18px 0 24px;
    padding: 18px 20px;
    background: #28251f;
    border: 1px solid #655036;
    border-radius: 12px;
    color: var(--gold);
    overflow-wrap: anywhere;
  }
  strong {
    font-size: 17px;
  }
  p {
    margin-top: 4px;
    color: var(--text);
  }
  .action {
    font-size: 14px;
    color: #d9cdb9;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 16px;
    margin-top: 10px;
  }
  .actions .reference {
    min-height: 40px;
  }
  @media (max-width: 500px) {
    .dockerAlert {
      gap: 9px;
      padding: 14px 12px;
    }
  }
</style>
