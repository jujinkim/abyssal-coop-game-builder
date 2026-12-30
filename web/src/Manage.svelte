<script lang="ts">
  import { onMount } from 'svelte';
  import { X, Check, Pause, Play, Star, Download } from '@lucide/svelte';
  import {
    ui,
    tr,
    api,
    perform,
    refresh,
    roomInput,
    newRoom,
    newProject,
    projectInput,
    collectSettings,
    sendAction,
    type Room,
    type Project,
    type Platform,
    type ProjectState,
    type RoomState,
  } from './model.svelte';
  import RoomFields from './RoomFields.svelte';
  import ProjectFields from './ProjectFields.svelte';
  let {
    room,
    game,
    kind,
    close,
  }: { room: RoomState; game?: ProjectState; kind: string; close: () => void } = $props();
  let modal: HTMLDialogElement;
  let project = $state<Project>(newProject()),
    edit = $state<Room>(newRoom());
  let owner = $state(''),
    ownerPlatform = $state<Platform>('discord'),
    clearOwners = $state(false),
    pairCodes = $state<Record<string, string>>({});
  const creating = $derived(kind === 'create' || kind === 'newRoom');
  const editingRoom = $derived(kind === 'room' || kind === 'newRoom');
  const titles = $derived<Record<string, string>>({
    room: tr('방 설정', 'Room settings'),
    newRoom: tr('새 방', 'New room'),
    create: tr('새 게임', 'New game'),
    project: tr('게임 설정', 'Game settings'),
  });
  onMount(() => {
    if (kind !== 'newRoom') edit = roomInput(room);
    if (game && !creating) project = projectInput(game);
    else project = newProject(room.id);
    modal.showModal();
  });
  const saved = $derived(
    ui.local
      ? tr('저장했습니다.', 'Saved.')
      : tr(
          '요청을 보냈습니다. 다음 상태 동기화 후 확인하세요.',
          'Queued. Check again after the next sync.',
        ),
  );
  function action(what: string) {
    void perform(
      tr('변경 중', 'Updating'),
      async () => {
        await sendAction({ room: room.id, project: game?.id, kind: what });
        close();
      },
      saved,
    );
  }
  function save() {
    void perform(
      tr('저장 중', 'Saving'),
      async () => {
        if (editingRoom) {
          if (ui.local) {
            const r = await api<Room>('room', {
              room: edit,
              pairCodes,
              owner,
              ownerPlatform,
              clearOwners,
            });
            ui.selectedRoom = r.id;
          } else await sendAction({ kind: 'room-rules', room: room.id, value: edit.rules });
        } else if (ui.local) {
          const p = await api<Project>('project', project);
          ui.selectedProject = p.id;
        } else if (creating)
          await sendAction({
            kind: 'create',
            room: room.id,
            value: project.name,
            settings: { rules: project.rules },
          });
        else
          await sendAction({
            kind: 'settings',
            room: room.id,
            project: project.id,
            settings: collectSettings(project),
          });
        await refresh();
        close();
      },
      saved,
    );
  }
</script>

<dialog bind:this={modal} onclose={close} aria-labelledby="manage-title">
  <div class="titleRow">
    <h2 id="manage-title">{titles[kind]}</h2>
    <button class="bare" aria-label={tr('닫기', 'Close')} onclick={close}><X size={20} /></button>
  </div>
  {#if editingRoom}
    {#if ui.local}<RoomFields
        bind:room={edit}
        bind:pairCodes
        bind:owner
        bind:ownerPlatform
        bind:clearOwners
      />
    {:else}<label class="field">
        {tr('방 규칙', 'Room rules')}<textarea bind:value={edit.rules} rows="5"></textarea>
      </label>{/if}
  {:else}
    {#if !creating && game}
      <div class="line">
        {#if game.paused}<button class="button" onclick={() => action('resume')}>
            <Play size={15} />{tr('재개', 'Resume')}
          </button>
        {:else}<button class="button" onclick={() => action('pause')}>
            <Pause size={15} />{tr('중지', 'Pause')}
          </button>{/if}
        {#if room.default !== game.id}<button class="button" onclick={() => action('default')}>
            <Star size={15} />{tr('기본 게임 지정', 'Set default')}
          </button>{/if}
        {#if ui.local && game.live}<a class="button" href={'/api/export?project=' + game.id} download>
            <Download size={15} />{tr('소스 받기', 'Export ZIP')}
          </a>{/if}
      </div>
    {/if}
    <ProjectFields bind:project {creating} />
  {/if}
  {#if ui.error}<p role="alert" class="failure">{ui.error}</p>{/if}
  <div class="wizardEnd">
    <button class="bare" onclick={close}>{tr('취소', 'Cancel')}</button>
    <div class="grow"></div>
    <button class="button primary" disabled={!!ui.busy} onclick={save}>
      <Check size={17} />{tr('저장', 'Save')}
    </button>
  </div>
</dialog>
