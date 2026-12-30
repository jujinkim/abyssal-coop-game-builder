<script lang="ts">
  import { agents, ui, tr, type Agent } from './model.svelte';
  let { agent = $bindable(), inherit = false }: { agent: Agent; inherit?: boolean } = $props();
</script>

<div class="grid">
  <label class="field">
    {tr('에이전트', 'Agent')}
    <select bind:value={agent.provider}>
      {#if inherit}<option value="">{tr('서버 기본값', 'Server default')}</option>{/if}
      {#each agents as { id, label }}<option value={id}>{label}</option>{/each}
      {#if ui.config?.settings.runnerImage}<option value="plugin">
          {tr('외부 플러그인', 'External plugin')}
        </option>{/if}
    </select>
  </label>
  <label class="field">
    {tr('대체 에이전트', 'Fallback')}
    <select bind:value={agent.fallback}>
      <option value="">
        {inherit ? tr('서버 기본값', 'Server default') : tr('사용 안 함', 'None')}
      </option>
      {#each agents as { id, label }}<option value={id}>{label}</option>{/each}
    </select>
  </label>
  <label class="field">
    {tr('모델', 'Model')}<input
      bind:value={agent.model}
      placeholder={tr('제공자 기본값', 'Provider default')}
    />
  </label>
  <label class="field">
    {tr('추론 강도', 'Reasoning effort')}
    <select bind:value={agent.effort}>
      <option value="">{tr('기본값', 'Default')}</option>
      {#each (agents.find((a) => a.id === agent.provider) ?? agents[0]).efforts as level}<option
          value={level}
        >
          {level}
        </option>{/each}
    </select>
  </label>
</div>
