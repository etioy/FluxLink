<script lang="ts">
  import { reducedMotion } from '../lib/display.svelte'
  const motion = reducedMotion() ? 0 : 160
  import { untrack } from 'svelte'
  import { slide } from 'svelte/transition'
  import Modal from './Modal.svelte'
  import Icon from './Icon.svelte'
  import FileTile from './FileTile.svelte'
  import Toggle from './Toggle.svelte'
  import { store } from '../lib/store.svelte'
  import { checked } from '../lib/duplicates.svelte'
  import { suggested, subfolder, destination } from '../lib/categories'
  import { categories } from '../lib/library'
  import { api } from '../lib/api'
  import { bytes, host } from '../lib/format'
  import FileLogin from './FileLogin.svelte'
  import { filenameFromURL, validDownloadURL, plaintext, loginOrigin, loginHeaders, loginReady, blankLogin } from '../lib/batchutil'
  import type { ProbeResult } from '../lib/types'

  type Initial = { url?: string; filename?: string; size?: number; headers?: Record<string, string> }
  let { initial = {} }: { initial?: Initial } = $props()
  // Explicit initial request options from the caller; no browser session capture.
  const init = untrack(() => initial)

  let url = $state(init.url ?? '')
  let filename = $state(init.filename ?? '')
  let nameTouched = $state(!!init.filename)
  let connections = $state(store.settings.defaultConnections)
  let paused = $state(false)
  let advanced = $state(false)
  let referer = $state(init.headers?.['Referer'] ?? '')
  let cookie = $state(init.headers?.['Cookie'] ?? '')
  let userAgent = $state(init.headers?.['User-Agent'] ?? '')
  let extra = $state('')

  let probe = $state<ProbeResult | null>(null)
  let override = $state('')
  const suggestion = $derived(suggested(store.preferences,filename.trim() || filenameFromURL(url),probe?.contentType,probe?.category))
  const folder = $derived(subfolder(store.preferences,override || suggestion))
  let probing = $state(false)
  let submitting = $state(false)
  let submitError = $state('')
  let pasting = $state(false)
  let pasteError = $state('')
  let urlInput: HTMLInputElement
  let seq = 0

  const valid = $derived(validDownloadURL(url.trim()))
  const origin = $derived(loginOrigin(url.trim()))
  let login = $state(blankLogin())
  const authority = $derived(valid ? new URL(url.trim()).protocol + '//' + new URL(url.trim()).host : '')
  let previousAuthority = untrack(() => authority)
  $effect(() => {
    if (authority !== previousAuthority) {
      previousAuthority = authority
      login = blankLogin()
      referer = cookie = userAgent = extra = ''
    }
  })

  function headers(): Record<string, string> {
    if (origin) return loginHeaders(origin, login)
    if (/^ftp:/i.test(url.trim())) return {}
    const h: Record<string, string> = {}
    if (referer.trim()) h['Referer'] = referer.trim()
    if (cookie.trim()) h['Cookie'] = cookie.trim()
    if (userAgent.trim()) h['User-Agent'] = userAgent.trim()
    for (const line of extra.split('\n')) {
      const i = line.indexOf(':')
      if (i > 0) h[line.slice(0, i).trim()] = line.slice(i + 1).trim()
    }
    return h
  }

  // Debounced probe whenever the URL changes.
  $effect(() => {
    const u = url.trim()
    const my = ++seq
    probe = null
    probing = false
    if (!valid) return
    untrack(() => {
      if (!nameTouched) filename = filenameFromURL(u)
    })
    if (plaintext(u) || origin) return
    // Never send partially typed authentication headers in an automatic preview.
    if (referer || cookie || extra || userAgent) return
    const opts = {}
    probing = true
    const t = setTimeout(async () => {
      try {
        const r = await api.probe(u, opts)
        if (my !== seq) return
        probe = r
        if (!nameTouched && r.filename) filename = r.filename
      } catch (e) {
        if (my === seq) probe = { url: u, finalUrl: u, filename, size: -1, resumable: false, category: 'other', error: String(e) }
      } finally {
        if (my === seq) probing = false
      }
    }, 350)
    return () => clearTimeout(t)
  })

  function close() {
    store.addOpen = null
  }

  function clearUrl() {
    url = ''
    pasteError = ''
    urlInput.focus()
  }

  async function pasteUrl() {
    const previous = url
    pasting = true
    pasteError = ''
    try {
      const text = await api.pasteUrl()
      if (url !== previous) return
      if (text) url = text
      else pasteError = 'Copy a single supported file link, then try again.'
    } catch {
      if (url === previous) pasteError = 'Could not read the clipboard. You can still paste into the URL field.'
    } finally {
      pasting = false
    }
  }

  async function submit() {
    if (!valid || probing || submitting || !loginReady(origin, login)) return
    const allowHttp = plaintext(url.trim())
    if (allowHttp && !window.confirm('Use an unencrypted HTTP or FTP connection? The link and downloaded data may be read or modified in transit.')) return
    submitting = true
    const manual = override
    submitError = ''
    const j = await checked([{
        url: url.trim(),
        filename: filename.trim(),
        chosenCategory: manual || suggestion,
        connections,
        headers: headers(),
        allowHttp,
        paused,
        size: probe?.size && probe.size > 0 ? probe.size : (init.size ?? 0),
      }], ([item]) => api.addDownload(item)).catch(error => {
        submitError = error?.message || 'Could not add download'
      })
    submitting = false
    if (j) {
      store.jobs[j.id] ??= j
      if (manual) store.saveCategories({assigned:new Map(store.preferences.assigned).set(j.id,manual)})
      store.clearFilters()
      close()
    }
  }
</script>

<Modal
  title="New download"
  subtitle="Paste a link. We'll check it before starting."
  onclose={close}
>
  <form
    class="space-y-4"
    onsubmit={(e) => {
      e.preventDefault()
      submit()
    }}
  >
    <div>
      <label class="label" for="add-url">URL</label>
      <div class="flex items-center gap-2">
        <div class="relative min-w-0 flex-1">
          <Icon name="link" size={15} class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-fg-3" />
          <input id="add-url" class="field pl-9 font-mono text-[12.5px]" class:pr-12={!!url} bind:this={urlInput} bind:value={url} oninput={() => (pasteError = '')} placeholder="Paste a link" spellcheck="false" />
          {#if url}
            <button type="button" class="absolute inset-y-0 right-0 grid w-12 place-items-center rounded-xl text-fg-3"
              aria-label="Clear URL" title="Clear URL" disabled={submitting} onclick={clearUrl}>
              <Icon name="x" size={16} />
            </button>
          {/if}
        </div>
        <button type="button" class="btn btn-ghost size-12 shrink-0 rounded-xl border border-line bg-surface-2 p-0"
          aria-label="Paste URL" title="Paste URL" disabled={pasting || submitting} onclick={pasteUrl}>
          <Icon name="clipboard" size={19} />
        </button>
      </div>
      {#if pasteError}<p class="mt-1.5 text-sm text-fg-2" role="status">{pasteError}</p>{/if}
    </div>

    {#if url.trim() && !valid}<p role="status">Use an HTTP(S), FTP(S) or SFTP file URL without embedded credentials.</p>{/if}
    {#if origin}<FileLogin {origin} bind:credentials={login} />{/if}
    {#if valid}
      <div class="rounded-xl border border-line bg-surface-2 p-3" transition:slide={{ duration: motion }}>
        <div class="flex items-center gap-3">
          <FileTile category={probe?.category ?? 'other'} size={40} />
          <div class="min-w-0 flex-1">
            <input
              class="w-full truncate rounded-md border border-transparent bg-transparent px-1.5 py-0.5 -ml-1.5 text-[13.5px] font-medium text-fg outline-none hover:border-line focus:border-accent"
              bind:value={filename}
              oninput={() => (nameTouched = true)}
              aria-label="File name"
              spellcheck="false"
            />
            <div class="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] text-fg-3">
              {#if probing}
                <span class="flex items-center gap-1.5"><Icon name="loader" size={12} class="animate-spin" />Checking {host(url)}…</span>
              {:else if probe?.error}
                <span class="text-bad">{probe.error}</span>
              {:else if probe}
                <span class="num text-fg-2">{probe.size > 0 ? bytes(probe.size) : 'Unknown size'}</span>
                <span class="text-line-strong">•</span>
                {#if probe.resumable}
                  <span class="flex items-center gap-1 text-ok"><Icon name="check" size={12} stroke={2.6} />Resumable</span>
                {:else}
                  <span class="text-warn">Preview found no range support</span>
                {/if}
                <span class="text-line-strong">•</span>
                <span class="truncate">{host(probe.finalUrl || url)}</span>
              {/if}
            </div>
          </div>
        </div>
      </div>
    {/if}

    <label class="label">Category
      <select class="field" bind:value={override} disabled={submitting}>
        <option value="">{store.preferences.automatic ? 'Automatic' : 'Default'} · {suggestion}</option>
        {#each [...categories.slice(1),...store.preferences.names] as name}<option value={name}>{name}</option>{/each}
      </select>
    </label>
    <p class="text-sm text-fg-2 [overflow-wrap:anywhere]">Save to · {destination(api.destination(),folder)}</p>

    <div>
      <div class="flex items-center justify-between">
        <label class="label mb-0" for="add-conns">Connections per network</label>
        <span class="num text-[12px] text-fg-2">{connections}</span>
      </div>
      <input
        id="add-conns"
        type="range"
        min="1"
        max="32"
        bind:value={connections}
        class="mt-2 w-full accent-[var(--accent)]"
      />
      {#if store.settings.perHostLimit <= connections || store.settings.globalConnectionLimit <= connections}
        <p class="mt-1 text-xs text-fg-3">Shared limits in Settings also apply across Wi-Fi and mobile data.</p>
      {/if}
    </div>

    <Toggle bind:checked={paused} label="Add paused" hint="Queue it without starting" />

    {#if !origin && !/^ftp:/i.test(url.trim())}
    <div class="border-t border-line">
      <button type="button" class="flex min-h-12 items-center gap-1.5 text-left text-[13px] font-medium text-fg-2 hover:text-fg" aria-expanded={advanced} onclick={() => (advanced = !advanced)}>
        <Icon name="chevronRight" size={14} class="transition-transform duration-150 {advanced ? 'rotate-90' : ''}" />
        Advanced: headers, cookies, user agent
      </button>
      {#if advanced}
        <div class="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2" transition:slide={{ duration: motion }}>
          <div>
            <label class="label" for="add-ref">Referer</label>
            <input id="add-ref" class="field" bind:value={referer} placeholder="https://…" spellcheck="false" />
          </div>
          <div>
            <label class="label" for="add-ua">User agent</label>
            <input id="add-ua" class="field" bind:value={userAgent} placeholder="Default" spellcheck="false" />
          </div>
          <div class="sm:col-span-2">
            <label class="label" for="add-cookie">Cookie</label>
            <input id="add-cookie" class="field font-mono text-[12px]" bind:value={cookie} placeholder="session=…; token=…" spellcheck="false" />
          </div>
          <div class="sm:col-span-2">
            <label class="label" for="add-headers">Extra headers <span class="font-normal text-fg-3">(one per line)</span></label>
            <textarea
              id="add-headers"
              class="field h-20 resize-none py-2 font-mono text-[12px]"
              bind:value={extra}
              placeholder="Authorization: Bearer …"
              spellcheck="false"
            ></textarea>
          </div>
        </div>
      {/if}
    </div>
    {/if}
    <button type="submit" class="hidden" aria-hidden="true" tabindex="-1"></button>
  </form>

  {#snippet footer()}
    {#if submitError}<p role="alert" class="w-full max-h-16 overflow-auto text-sm text-bad">{submitError}</p>{/if}
    <button class="btn btn-ghost" onclick={close}>Cancel</button>
    <button class="btn btn-primary min-w-[120px]" disabled={!valid || probing || !loginReady(origin, login) || submitting || !!probe?.error} onclick={submit}>
      <Icon name="download" size={15} />{submitting ? 'Checking…' : paused ? 'Add paused' : 'Download'}
    </button>
  {/snippet}
</Modal>
