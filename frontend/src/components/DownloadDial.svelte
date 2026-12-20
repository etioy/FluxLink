<script lang="ts">
  import { onDestroy } from 'svelte'
  import Icon from './Icon.svelte'
  import { api } from '../lib/api'
  import { store } from '../lib/store.svelte'
  import { extractURLs, validDownloadURL } from '../lib/batchutil'

  let { expanded = $bindable(false) }: { expanded: boolean } = $props()
  let trigger: HTMLButtonElement
  let picker: HTMLInputElement
  let revision = 0

  const actions = [
    { label: 'Add download', icon: 'download', run: () => (store.addOpen = {}) },
    { label: 'Paste from clipboard', icon: 'clipboard', run: paste },
    { label: 'Batch downloads', icon: 'layers', run: () => (store.batchOpen = {}) },
    { label: 'Import download links', icon: 'fileText', run: () => picker.click() },
  ] as const

  export function dismiss() {
    if (!expanded) return false
    expanded = false
    trigger.focus({ preventScroll: true })
    return true
  }

  onDestroy(() => {
    revision++
    expanded = false
  })

  async function paste() {
    const current = ++revision
    const url = await api.pasteUrl().catch(() => null)
    if (current !== revision) return
    if (url && validDownloadURL(url)) store.addOpen = { url }
    else store.toast('error', 'Copy a supported file link without embedded credentials.')
  }

  async function readLinks() {
    const file = picker.files?.[0]
    picker.value = ''
    if (!file) return
    if (!/\.txt$/i.test(file.name) || file.size > 1024 * 1024) {
      store.toast('error', 'Choose a TXT file up to 1 MiB.')
      return
    }
    const current = ++revision
    try {
      const text = await file.text()
      if (current !== revision) return
      if (!extractURLs(text).length) store.toast('error', 'No valid download links found.')
      else store.batchOpen = { text }
    } catch {
      if (current === revision) store.toast('error', 'Could not read the TXT file.')
    }
  }
</script>

<svelte:window onkeydown={(event) => { if (event.key === 'Escape' && dismiss()) event.preventDefault() }} />
<input hidden type="file" accept="text/plain" bind:this={picker} onchange={readLinks} aria-label="Choose a TXT file" />
<div class="dial" class:expanded>
  <button class="shade" tabindex="-1" aria-label="Dismiss download actions" disabled={!expanded} onclick={dismiss}></button>
  <button class="trigger" bind:this={trigger} aria-expanded={expanded} aria-controls="download-actions"
    aria-label={expanded ? 'Close download actions' : 'Open download actions'}
    onclick={() => { revision++; expanded = !expanded }}>
    <span><Icon name="plus" size={26} stroke={2.2} /></span>
  </button>
  <div id="download-actions" role="group" aria-label="Download actions" inert={!expanded}>
    {#each actions as action, i (action.label)}
      <button class="action" disabled={!expanded} style:--order={i}
        onclick={() => { if (dismiss()) action.run() }}>
        <span class="caption">{action.label}</span>
        <span class="disc"><Icon name={action.icon} size={20} /></span>
      </button>
    {/each}
  </div>
</div>

<style>
  .dial {
    position: fixed; inset: 0; z-index: 20; pointer-events: none;
    display: flex; flex-direction: column-reverse; align-items: flex-end;
    padding: calc(var(--inset-top) + 4px) 16px calc(var(--inset-bottom) + 72px); gap: 8px;
  }
  .shade {
    position: absolute; inset: 0; background: rgb(6 10 26 / .34); opacity: 0;
    transition: opacity 220ms; touch-action: none;
  }
  .expanded .shade { opacity: 1; pointer-events: auto; }
  .trigger, .disc, .caption {
    display: grid; place-items: center; border-radius: 50%;
    box-shadow: inset 0 1px var(--clay-highlight), 0 3px 8px var(--clay-shade);
  }
  .trigger {
    position: relative; pointer-events: auto; flex: none; width: 52px; height: 52px;
    color: var(--mock-ink); background: var(--mock-accent); touch-action: manipulation;
    transition: transform 240ms cubic-bezier(.2,1.7,.45,1);
  }
  .trigger:active { transform: scale(.9); transition-duration: 90ms; }
  .trigger span { transition: transform 240ms cubic-bezier(.2,.8,.3,1); }
  .expanded .trigger span { transform: rotate(45deg); }
  #download-actions {
    position: relative; display: flex; flex-direction: column-reverse;
    gap: 6px; max-width: 100%; min-height: 0; padding: 6px;
    margin: -6px -2px; overflow-y: auto; overscroll-behavior: contain;
  }
  .expanded .action { pointer-events: auto; }
  .expanded #download-actions { pointer-events:auto; }
  .action {
    --delay: calc((3 - var(--order)) * 22ms);
    display: flex; align-items: center; justify-content: flex-end; gap: 12px;
    align-self: flex-end; max-width: 100%; min-height: 48px; flex: none; transition: transform 160ms;
  }
  .action:active { transform: scale(.96); }
  .disc, .caption {
    opacity: 0; transition: transform 205ms ease-out var(--delay), opacity 180ms var(--delay);
  }
  .disc {
    width: 44px; height: 44px; flex: none; background: var(--mock-hero); color: var(--mock-accent);
    transform: translateY(15px) scale(.75);
  }
  .caption {
    padding: 7px 12px; border-radius: 12px; font-size: 14px; font-weight: 560;
    background: var(--clay-raised); color: var(--text); transform: translateX(9px);
  }
  .expanded .action { --delay: calc(var(--order) * 22ms); }
  .expanded .disc, .expanded .caption { opacity: 1; transform: none; }
  @media (prefers-reduced-motion: reduce) {
    .dial *, .dial *:active { transition: none; }
    .trigger:active, .action:active { transform: none; }
  }
</style>
