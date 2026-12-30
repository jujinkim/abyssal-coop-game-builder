<script lang="ts">
  import { tr } from './model.svelte';
  let { later = $bindable() }: { later: boolean } = $props();
</script>

<fieldset>
  <legend>{tr('게임을 언제 만들까요?', 'When should the game start?')}</legend>
  <div class="grid">
    <label>
      <input type="radio" name="startMode" bind:group={later} value={false} />{tr(
        '지금 게임 만들기',
        'Create a game now',
      )}
    </label>
    <label>
      <input type="radio" name="startMode" bind:group={later} value={true} />{tr(
        '방만 초기화',
        'Set up the room only',
      )}
    </label>
  </div>
  {#if later}
    <p>
      {tr(
        '참여에 동의한 사람의 새 대화만 암호화해 모읍니다. 나중에 지금까지의 대화나 최근 몇 시간·며칠을 골라 시작하세요.',
        'Save new messages from people who opt in, encrypted on the host. Later, choose all collected chat or the last few hours or days.',
      )}
    </p>
    <p>
      {tr(
        '20분마다 1인 최근 10개, 메시지당 500자까지 저장합니다. 이미지는 제외하며 게임을 시작하거나 참여를 철회할 때까지 보관합니다.',
        'Up to 10 recent texts per person every 20 minutes, 500 characters each. No images. Messages stay until the game starts or the person withdraws.',
      )}
    </p>
  {:else}
    <p>
      {tr(
        '프로젝트를 만들고, 참여자가 메시지를 보낸 첫 수집 주기부터 게임을 개발합니다.',
        'Create the project now. Development begins after the first collection with messages from participants.',
      )}
    </p>
  {/if}
</fieldset>

<style>
  fieldset {
    border: 0;
    padding: 0;
    margin: 20px 0;
    min-width: 0;
  }
  legend {
    padding: 0;
    font-weight: 640;
  }
  .grid {
    gap: 10px;
    margin: 10px 0 12px;
  }
  label {
    display: flex;
    gap: 10px;
    align-items: center;
    border: 1px solid var(--line);
    border-radius: 9px;
    min-height: 48px;
    padding: 10px 13px;
    font-size: 15px;
    cursor: pointer;
  }
  label:has(:checked) {
    background: var(--deep);
    border-color: var(--mint);
    color: var(--mint);
  }
  label input[type='radio'] {
    width: 17px;
    height: 17px;
    min-height: 0;
    margin: 0;
    padding: 0;
    accent-color: var(--mint);
  }
  @media (max-width: 560px) {
    .grid {
      grid-template-columns: 1fr;
    }
  }
</style>
