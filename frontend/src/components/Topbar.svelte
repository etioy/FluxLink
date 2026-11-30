<script lang="ts">
  import Icon from './Icon.svelte'
  import { store, isRunning } from '../lib/store.svelte'
  import { extractURLs } from '../lib/batchutil'

  const anyRunning = $derived(store.ordered.some((j) => isRunning(j.status) || j.status === 'queued'))
  const anyPaused = $derived(store.ordered.some((j) => j.status === 'paused'))

  function submit(event: SubmitEvent) {
    event.preventDefault()
    const urls = extractURLs(store.search)
    if (urls.length === 1) store.addOpen = { url: urls[0] }
    else if (urls.length) store.batchOpen = { text: urls.join('\n') }
    else return
    store.search = ''
  }
</script>

<div class="download-toolbar">
  <form class="search-box" onsubmit={submit}>
    <Icon name="search" size={17} />
    <input bind:value={store.search} aria-label="Search downloads" placeholder="Search downloads" type="search" spellcheck="false" />
  </form>
  <button class="icon-btn" aria-label="Pause all" onclick={() => store.pauseAll()} disabled={!anyRunning}><Icon name="pause" size={18} /></button>
  <button class="icon-btn" aria-label="Resume all" onclick={() => store.resumeAll()} disabled={!anyPaused}><Icon name="play" size={18} /></button>
</div>
