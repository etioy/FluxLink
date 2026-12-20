<script lang="ts">
  import { reducedMotion } from '../lib/display.svelte'
  import { fly } from 'svelte/transition'
  import Icon from './Icon.svelte'
  import { store, isRunning } from '../lib/store.svelte'
  import { extractURLs } from '../lib/batchutil'

  const anyRunning = $derived(store.ordered.some((j) => isRunning(j.status) || j.status === 'queued'))
  const anyPaused = $derived(store.ordered.some((j) => j.status === 'paused'))
  let searchInput: HTMLInputElement

  function clearSearch() {
    store.search = ''
    searchInput.focus()
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    const urls = extractURLs(store.search)
    if (urls.length === 1) store.addOpen = { url: urls[0] }
    else if (urls.length) store.batchOpen = { text: urls.join('\n') }
    else return
    store.search = ''
  }
</script>

<div class="download-toolbar" in:fly={{y:5, duration: reducedMotion() ? 0 : 180}}>
  <form class="search-box" onsubmit={submit}>
    <Icon name="search" size={17} />
    <input bind:this={searchInput} bind:value={store.search} aria-label="Search downloads" placeholder="Find by name" type="search" spellcheck="false" />
    {#if store.search}
      <button type="button" class="search-clear" aria-label="Clear search" title="Clear search" onclick={clearSearch}>
        <Icon name="x" size={15} />
      </button>
    {/if}
  </form>
  <button class="icon-btn" aria-label="Pause all" onclick={() => store.pauseAll()} disabled={!anyRunning}><Icon name="pause" size={18} /></button>
  <button class="icon-btn" aria-label="Resume all" onclick={() => store.resumeAll()} disabled={!anyPaused}><Icon name="play" size={18} /></button>
</div>

<style>
  input::-webkit-search-cancel-button {
    appearance: none;
  }
  .search-clear {
    display: grid;
    flex: 0 0 48px;
    min-height: 48px;
    margin-right: -10px;
    place-items: center;
    border-radius: 50%;
  }
</style>
