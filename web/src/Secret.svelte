<script lang="ts">
  import { ui, tr } from './model.svelte';
  import { LockKeyhole } from '@lucide/svelte';
  let { name, title }: { name: string; title: string } = $props();
</script>

<label class="field secret">
  <span>
    {title}
    {#if ui.config?.configured[name]}<small>
        <LockKeyhole size={12} />
        {tr('저장됨', 'Saved')}
      </small>{/if}
  </span>
  <input
    type="password"
    autocomplete="new-password"
    spellcheck="false"
    placeholder={ui.config?.configured[name]
      ? tr('변경할 때만 입력', 'Enter only to replace')
      : tr('이 PC에 암호화하여 저장', 'Stored encrypted on this PC')}
    bind:value={ui.secrets[name]}
  />
</label>
{#if ui.config?.configured[name]}<label class="switch compact">
    <input type="checkbox" value={name} bind:group={ui.clear} />{tr(
      '저장된 키 지우기',
      'Remove saved key',
    )}
  </label>{/if}
