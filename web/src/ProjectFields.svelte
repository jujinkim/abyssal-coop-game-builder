<script lang="ts">
  import { tr, type Project, ui } from './model.svelte';
  import AgentFields from './AgentFields.svelte';
  let { project = $bindable(), creating = false }: { project: Project; creating?: boolean } = $props();
</script>

{#if creating || ui.local}
  <label class="field">
    {tr('게임 이름', 'Game name')}<input
      placeholder={tr('예) 좀비식당', 'e.g. Zombie Diner')}
      maxlength="48"
      bind:value={project.name}
    />
  </label>
{/if}
<label class="field">
  {tr('프로젝트 절대 규칙', 'Absolute rules')}
  <textarea
    rows="3"
    maxlength="4000"
    bind:value={project.rules}
    placeholder={tr(
      '예) 한 판은 3분 안에 끝나야 한다.',
      'e.g. Each round must end within three minutes.',
    )}></textarea>
</label>
{#if !creating || ui.local || ui.state?.setup}
  <div class="grid three">
    <label class="field">
      {tr('수집 주기', 'Interval')}<select bind:value={project.schedule}>
        {#each [20, 40, 60, 80, 100, 120] as n}<option value={n}>{n}{tr('분', ' min')}</option>{/each}
      </select>
    </label>
    <label class="field">
      {tr('인당 메시지', 'Per person')}<input
        type="number"
        min="1"
        max="200"
        bind:value={project.limit}
      />
    </label>
    <label class="field">
      {tr('메시지 글자 수', 'Characters')}<input
        type="number"
        min="1"
        max="4000"
        bind:value={project.length}
      />
    </label>
  </div>
  <label class="switch">
    <input type="checkbox" bind:checked={project.daily} />{tr(
      '일상 대화 포함',
      'Include everyday conversation',
    )}
  </label>
  <label class="switch">
    <input type="checkbox" bind:checked={project.images} />{tr(
      '이미지 해석 · 색상과 구도만 사용',
      'Analyze images · palette and composition only',
    )}
  </label>
{/if}
{#if ui.local}
  <details>
    <summary>{tr('에이전트·배포·비공개 백업', 'Agent, hosting and private backup')}</summary>
    <AgentFields bind:agent={project.agent} inherit />
    <label class="field">
      {tr('배포 환경', 'Hosting')}
      <select bind:value={project.hosting}>
        <option value="workers">Cloudflare Workers · workers.dev</option><option value="tunnel">
          {tr('개인 서버 + Cloudflare Tunnel', 'Private server + Cloudflare Tunnel')}
        </option>
      </select>
    </label>
    {#if project.hosting === 'tunnel'}
      <div class="grid">
        <label class="field">
          {tr('공개 호스트 이름', 'Public hostname')}<input
            placeholder="game.example.org"
            bind:value={project.host}
          />
        </label>
        <label class="field">
          {tr('로컬 포트', 'Local port')}<input
            type="number"
            min="1024"
            max="65535"
            placeholder="4050"
            bind:value={project.port}
          />
        </label>
      </div>
      <p>
        {tr(
          'Cloudflare Tunnel의 공개 호스트를 다음 HTTP 서비스로 연결하세요.',
          'Route the public hostname in Cloudflare Tunnel to this HTTP service.',
        )}
      </p>
      <code>http://127.0.0.1:{project.port ?? 4050}</code>
    {/if}
    <label class="field">
      {tr('비공개 GitHub 백업 · 선택', 'Private GitHub backup · optional')}<input
        bind:value={project.backup}
        placeholder="owner/repository"
      />
    </label>
    <p>
      {tr(
        '기존 비공개 저장소에만 백업합니다. gh 로그인과 SSH 쓰기 권한이 필요합니다.',
        'Requires an existing private repo, gh login and SSH write access.',
      )}
    </p>
  </details>
{/if}
