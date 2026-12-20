<script lang="ts">
  import Modal from './Modal.svelte'
  import { duplicate } from '../lib/duplicates.svelte'
  import { bytes } from '../lib/format'
  let confirming = $state(false)
</script>

{#if duplicate.current}
  {@const c = duplicate.current}
  {@const old = c.file.size ?? -1}
  {@const size = c.size ?? -1}
  <Modal title={confirming ? 'Replace existing file?' : c.file.match ? 'File already exists' : 'Download already listed'}
    width="max-w-md" onclose={() => c.choose('cancel')}>
    <p class="break-all font-semibold">{c.name}</p>
    <div class="mt-2 space-y-2 text-sm text-fg-2" aria-live="polite">
      {#if confirming}
        <p>The original will be replaced only after the new file downloads and copies successfully.</p>
      {:else}
        {#if c.file.match}
          <p>{c.file.pending ? 'Incomplete file' : 'Existing file'} · {old >= 0 ? bytes(old) : 'Size unknown'}
            {#if size > 0} · New file {bytes(size)}{/if}</p>
          <p>{old >= 0 && size > 0 && old !== size ? 'File sizes differ.' : 'Matching names or sizes do not confirm identical contents.'}</p>
          {#if !c.file.replaceable && !c.file.pending}<p>Safe replacement is unavailable here. Choose a writable folder in Settings or keep both files.</p>{/if}
        {/if}
        {#if c.job}
          <p>{c.sameUrl ? 'Same link' : 'Same name'} · {c.job.status}{c.job.downloaded > 0 ? ' · ' + bytes(c.job.downloaded) : ''}</p>
        {:else if c.reserved || c.sameUrl}
          <p>Already selected in this batch.</p>
        {/if}
      {/if}
    </div>
    <div class="mt-4 grid gap-2">
      {#if confirming}
        <button class="btn btn-danger" onclick={() => c.choose('replace')}>Confirm replacement</button>
      {:else}
        {#if c.resumable}
          <button class="btn btn-primary" onclick={() => c.choose('resume')}>Resume existing download</button>
        {/if}
        {#if c.file.match && !c.file.pending}
          <button class="btn btn-outline" onclick={() => c.choose('open')}>Open existing file</button>
        {/if}
        <button class="btn btn-primary" onclick={() => c.choose('copy')}>Download with a new filename</button>
        {#if c.file.replaceable && !c.reserved && !c.file.pending}
          <button class="btn btn-outline text-bad" onclick={() => (confirming = true)}>Replace existing file</button>
        {/if}
      {/if}
      <button class="btn btn-ghost" onclick={() => c.choose('cancel')}>Cancel download</button>
    </div>
  </Modal>
{/if}
