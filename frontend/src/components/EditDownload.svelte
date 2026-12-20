<script lang="ts">
  import { untrack } from 'svelte'
  import Modal from './Modal.svelte'
  import { store } from '../lib/store.svelte'
  import { api } from '../lib/api'
  import { checked } from '../lib/duplicates.svelte'
  import { plaintext, splitName, validDownloadURL } from '../lib/batchutil'
  import type { Job } from '../lib/types'

  let { job }: { job: Job } = $props()
  const original = untrack(() => ({ ...job }))
  const completed = original.status === 'completed'
  let filename = $state(original.filename)
  let url = $state(original.url)
  const suffix = original.filename.slice(splitName(original.filename)[0].length) || (original.filename.lastIndexOf('.') > 0 ? original.filename.slice(original.filename.lastIndexOf('.')) : '')
  const name = $derived(filename.trim())
  const resolved = $derived(suffix && name && name.lastIndexOf('.') <= 0 ? name + suffix : name)
  const changed = $derived(url.trim() !== original.url)
  const invalid = $derived(!name || /[<>:"/\\|?*\x00-\x1f]/.test(name) || name.endsWith('.') ||
    (completed && (name.startsWith('.') || /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)/i.test(resolved))) ||
    new TextEncoder().encode(resolved).length > (completed ? 240 : 245))
  let error = $state('')
  let restart = $state(false)

  function close() {
    if (!store.editSaving) store.editId = null
  }

  async function save() {
    if (store.editSaving || job.status !== original.status || invalid) return
    if (completed) {
      store.editSaving = true
      error = ''
      try {
        await api.renameCompleted(original.id, original.filename, resolved)
        if (store.jobs[original.id]?.filename !== resolved) api.reconnectEvents()
        store.editId = null
        store.toast('success', 'File renamed', resolved)
      } catch (e) {
        error = (e as Error).message
      } finally {
        store.editSaving = false
      }
      return
    }
    if (job.status !== 'paused' || !validDownloadURL(url.trim())) return
    const allowHttp = plaintext(url.trim())
    if (changed && allowHttp && !window.confirm('Use an unencrypted connection? Data may be read or modified in transit.')) return
    store.editSaving = true
    error = ''
    try {
      const result = await checked([{ url: url.trim(), filename: resolved, size: changed ? undefined : job.size }], ([item]) =>
        api.editPaused({
          id: original.id, previousName: original.filename, previousUrl: original.url,
          previousBytes: original.downloaded, filename: item.filename!, url: item.url,
          destinationProof: item.destinationProof!, restart, allowHttp,
        }), original.id)
      if (result?.restartRequired) restart = true
      else if (result?.job) {
        store.jobs[original.id] = result.job
        store.editId = null
        store.toast('success', 'Download updated')
      }
    } catch (e) {
      error = (e as Error).message
    } finally {
      store.editSaving = false
    }
  }
</script>

<Modal title={completed ? 'Rename file' : 'Edit download'} onclose={close} width="max-w-md">
  <div class="grid gap-3">
    <label class="label">Filename
      <input class="field" spellcheck="false" bind:value={filename} disabled={store.editSaving} />
    </label>
    {#if invalid}<p class="text-bad">Enter a valid filename without path separators.</p>
    {:else if resolved !== name}<p class="break-all">Saved as {resolved}</p>{/if}
    {#if !completed}
    <label class="label">Download URL
      <textarea class="field min-h-24" spellcheck="false" autocomplete="off" autocapitalize="none"
        bind:value={url} oninput={() => { restart = false; error = '' }} disabled={store.editSaving}></textarea>
    </label>
    {#if !validDownloadURL(url.trim())}<p class="text-bad">Enter a supported direct file URL without credentials.</p>{/if}
    {#if restart}
      <p role="alert" class="text-warn">The replacement could not be verified as the same file. Saving will reset your progress. The next resume will start from zero.</p>
    {:else if changed && original.downloaded > 0}
      <p>Progress will only be kept if the source matches. You’ll be asked before restarting.</p>
    {/if}
    {#if job.status !== 'paused'}<p role="alert">Pause the download before editing.</p>{/if}
    {/if}
    {#if error}<p role="alert" class="text-bad break-words">{error}</p>{/if}
  </div>
  {#snippet footer()}
    <button class="btn btn-ghost" disabled={store.editSaving} onclick={close}>Cancel</button>
    <button class="btn" class:btn-danger={restart} class:btn-primary={!restart}
      disabled={store.editSaving || job.status !== original.status || invalid || (!completed && !validDownloadURL(url.trim())) || (!changed && resolved === original.filename)}
      onclick={save}>{store.editSaving ? 'Checking…' : restart ? 'Save and reset' : 'Save'}</button>
  {/snippet}
</Modal>
