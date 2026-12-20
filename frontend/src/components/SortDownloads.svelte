<script lang="ts">
  import Modal from './Modal.svelte'
  import { store } from '../lib/store.svelte'
  import { sorts } from '../lib/library'

  const keys = Object.keys(sorts) as (keyof typeof sorts)[]
  const draft = $state({ ...store.order })
  function close() { store.sorting = false }
</script>

<Modal title="Sort downloads" onclose={close} width="max-w-md">
  <div class="options">
    {#each keys as key}
      <label><input type="radio" bind:group={draft.key} value={key} />{sorts[key]}</label>
    {/each}
  </div>
  <div class="clay-options direction">
    {#each ['Ascending','Descending'] as label, index}
      <button aria-pressed={draft.descending === !!index} onclick={() => draft.descending = !!index}><span>{label}</span></button>
    {/each}
  </div>
  <label><input type="checkbox" bind:checked={draft.grouped} />Group by date added</label>
  {#snippet footer()}
    <button class="btn btn-ghost" onclick={close}>Cancel</button>
    <button class="btn btn-primary" onclick={() => store.setOrder({...draft})}>Apply</button>
  {/snippet}
</Modal>

<style>
  .options, .direction { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); }
  label { display:flex; gap:8px; align-items:center; min-height:48px; font-size:13px; }
  input { width:17px; height:17px; accent-color:var(--mock-accent); flex:none; }
</style>
