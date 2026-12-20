<script lang="ts">
  import { onMount } from 'svelte'
  import Modal from './Modal.svelte'
  import { store } from '../lib/store.svelte'

  let { ids, label }: { ids: string[]; label: string } = $props()
  let deleteFiles = $state(false)
  let cancelButton: HTMLButtonElement
  const done = $derived(ids.filter((i) => store.jobs[i]?.status === 'completed').length)
  onMount(() => cancelButton.focus())
</script>

<Modal title={ids.length === 1 ? 'Remove download?' : 'Remove downloads?'} onclose={() => (store.confirmRemove = null)} width="max-w-md">
  <p class="mb-2 text-sm font-semibold [overflow-wrap:anywhere]">{label}</p>
  <p class="text-sm leading-relaxed text-fg-2">
    {ids.length === 1 ? 'This download' : 'These downloads'} will be removed from the list.
    {#if done < ids.length}Unfinished download parts will be deleted.{/if}
  </p>
  {#if done > 0}
    <label class="mt-4 flex cursor-pointer items-center gap-2.5 rounded-xl border border-line bg-surface-2 px-3 py-2.5 text-[13px]">
      <input type="checkbox" bind:checked={deleteFiles} class="accent-[var(--bad)]" />
      <span>Also delete downloaded files</span>
    </label>
  {/if}
  {#snippet footer()}
    <button class="btn btn-ghost" bind:this={cancelButton} onclick={() => (store.confirmRemove = null)}>Cancel</button>
    <button class="btn btn-danger min-w-[100px]" disabled={store.bulkBusy} onclick={() => store.remove(ids, deleteFiles)}>
      {store.bulkBusy ? 'Removing…' : 'Remove'}
    </button>
  {/snippet}
</Modal>
