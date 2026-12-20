<script module lang="ts">
  const pages = [
    ['Appearance','Theme, accent colours and AMOLED','palette'],
    ['Display preferences','Cards, speed units and startup','grid'],
    ['Download preferences','Downloads, retries and speed limit','download'],
    ['Network and connections','Connection limits and network mode','wifi'],
    ['Storage and files','Download folder and storage','folder'],
    ['Gestures and interactions','Swipe actions and interface animations','gesture'],
    ['Advanced and diagnostics','Engine status and technical information','sliders'],
    ['About FluxLink','Version, developer and legal information','info'],
  ] as const
  export type Page = '' | typeof pages[number][0] | 'Open-source licences' | 'Third-party acknowledgements'
</script>

<script lang="ts">
  import Modal from './Modal.svelte'
  import Toggle from './Toggle.svelte'
  import Icon from './Icon.svelte'
  import { store } from '../lib/store.svelte'
  import { api } from '../lib/api'
  import { parseBytes, speed } from '../lib/format'
  import type { Settings } from '../lib/types'

  import DisplaySettings from './DisplaySettings.svelte'
  import CategorySettings from './CategorySettings.svelte'
  import { display } from '../lib/display.svelte'
  import About from './About.svelte'

  let { editing = $bindable(false), page, openPage, network, exitApp }: {
    exitApp: () => void
    editing?: boolean; page: Page; openPage: (next:Page)=>void; network: ()=>void
  } = $props()
  const performance = [
    { key: 'maxActive', label: 'Downloads at once', min: 1, max: 16 },
    { key: 'defaultConnections', label: 'Connections per network', min: 1, max: 32 },
    { key: 'globalConnectionLimit', label: 'Total connection limit', min: 1, max: 256 },
    { key: 'perHostLimit', label: 'Connections per host', min: 1, max: 128 },
    { key: 'maxRetries', label: 'Retries', min: 0, max: 20 },
  ] as const
  type Field = typeof performance[number]['key'] | 'speedLimit'

  let destination = $state(api.destination())
  let field = $state<Field>('maxActive')
  let input = $state('')
  let saving = $state(false)
  const selected = $derived(performance.find((item) => item.key === field))
  const readyFor32 = $derived(
    store.settings.defaultConnections >= 16 &&
    store.settings.perHostLimit >= 32 &&
    store.settings.globalConnectionLimit >= 32,
  )
  const value = $derived(field === 'speedLimit'
    ? input.trim() ? parseBytes(input) : 0
    : /^\d+$/.test(input.trim()) && selected && Number(input) >= selected.min && Number(input) <= selected.max
      ? Number(input) : null)

  function refreshDestination() { destination = api.destination() }
  $effect(() => {
    window.addEventListener('destinationchange', refreshDestination)
    return () => window.removeEventListener('destinationchange', refreshDestination)
  })

  function edit(key: Field) {
    field = key
    const current = store.settings[key]
    input = key === 'speedLimit' ? current > 0 ? String(current) + ' B' : '' : String(current)
    editing = true
  }

  async function update(change: Partial<Settings>) {
    if (saving) return false
    saving = true
    const result = await store.run(api.updateSettings({ ...$state.snapshot(store.settings), ...change }), 'Could not save setting')
    saving = false
    if (!result) return false
    store.settings = result
    return true
  }

  async function save() {
    if (value !== null && await update({ [field]: value })) editing = false
  }

  function allow32Connections() {
    return update({
      defaultConnections: Math.max(16, store.settings.defaultConnections),
      perHostLimit: Math.max(32, store.settings.perHostLimit),
      globalConnectionLimit: Math.max(32, store.settings.globalConnectionLimit),
    })
  }
</script>

<svelte:window onfocus={refreshDestination} />

{#key page}
<div class="screen-stack preferences" inert={editing}>
  {#if !page}
    {#each pages as [title,hint,icon]}
      <button class="clay-panel link-row" data-page={title} onclick={() => openPage(title)}>
        <span class="status-icon"><Icon name={icon} size={17}/></span>
        <span>{title}<small>{hint}</small></span>
        <Icon name="chevronRight" size={16}/>
      </button>
    {/each}
    <button class="btn btn-outline exit-app" onclick={exitApp}><Icon name="power" size={18}/>Exit App</button>
    <footer>FluxLink{#if store.app?.version} · Version {store.app.version}{/if}<br/>Developed by <strong>@etioy</strong></footer>
  {:else if page === 'Appearance' || page === 'Display preferences'}
    <DisplaySettings appearance={page === 'Appearance'}/>
  {:else if page === 'Storage and files'}
  <section aria-label="Storage" class="clay-panel settings-group">
    <h2 class="group-label">Storage</h2>
    <button class="settings-row" onclick={() => api.chooseDestination(false)}>
      <span class="summary-line"><span class="status-icon"><Icon name="folder" size={17} /></span><span><strong>Download folder</strong><small>{destination}</small></span></span><Icon name="chevronRight" size={17} />
    </button>
    <button class="settings-row" onclick={() => api.chooseDestination(true)}>Use Downloads / FluxLink</button>
  </section>
  <CategorySettings parent={destination}/>

  {:else if page === 'Gestures and interactions'}
  <section aria-label="Gestures" class="clay-panel settings-group">
    <Toggle checked={display.swipe} onchange={swipe => store.setDisplay({swipe})}
      label="Enable Swipe Actions" hint="Swipe right to pause or resume. Swipe left for more actions." />
    <Toggle checked={display.animations} onchange={animations => store.setDisplay({animations})}
      label="Decorative animations" hint="Respects your device’s reduced motion setting." />
  </section>
  {:else if page === 'Download preferences' || page === 'Network and connections'}
  {@const limits = page === 'Network and connections'}
  {#if limits}
    <button class="clay-panel link-row" onclick={network}>
      <span class="status-icon"><Icon name="wifi" size={17}/></span>
      <span>Network preferences<small>Network mode, mobile data and device networks</small></span>
      <Icon name="chevronRight" size={16}/>
    </button>
  {/if}
  <section aria-label="Performance" class="clay-panel settings-group">
    <h2 class="group-label">{limits ? 'Connection limits' : 'Downloads'}</h2>
    {#each performance.filter(item => (item.key !== 'maxActive' && item.key !== 'maxRetries') === limits) as option (option.key)}
      <div class="settings-row">
        <span>{option.label}</span>
        <span class="stepper">
          <button aria-label={`Decrease ${option.label}`} disabled={!store.loaded || saving || store.settings[option.key] <= option.min} onclick={() => update({ [option.key]: store.settings[option.key] - 1 })}>−</button>
          <button aria-label={`Edit ${option.label}, current value ${store.settings[option.key]}`} disabled={!store.loaded || saving} onclick={() => edit(option.key)}>{store.settings[option.key]}</button>
          <button aria-label={`Increase ${option.label}`} disabled={!store.loaded || saving || store.settings[option.key] >= option.max} onclick={() => update({ [option.key]: store.settings[option.key] + 1 })}>+</button>
        </span>
      </div>
    {/each}
    {#if limits && !readyFor32}
      <button class="settings-row" disabled={saving || !store.loaded} onclick={allow32Connections}>
        <span>Allow up to 32 connections<small>Sets at least 16 per network and 32 per host and overall. For new downloads.</small></span>
        <Icon name="chevronRight" size={17} />
      </button>
    {:else if !limits}
    <button class="settings-row" disabled={!store.loaded} onclick={() => edit('speedLimit')}>
      <span>Global speed limit<small>Cap total download speed</small></span><span class="row-value">{store.settings.speedLimit > 0 ? speed(store.settings.speedLimit) : 'Unlimited'} <Icon name="chevronRight" size={17} /></span>
    </button>
    {/if}
  </section>
  {:else if page === 'Advanced and diagnostics'}
    <section class="clay-panel settings-group">
      <h2 class="group-label">Local diagnostics</h2>
      <div class="settings-row">Engine connection <span>{store.online ? 'Connected' : store.syncFailed ? 'Unavailable' : store.loaded ? 'Reconnecting…' : 'Connecting…'}</span></div>
      <div class="settings-row">Last synchronisation <span>{store.lastSync ? new Date(store.lastSync).toLocaleTimeString() : 'Pending'}</span></div>
      {#if store.lastIssue}<div class="settings-row">Last issue <span>{store.lastIssue}</span></div>{/if}
      {#if store.syncFailed}<button class="settings-row" onclick={()=>store.retrySync()}>Retry synchronisation <Icon name="refresh"/></button>{/if}
      {#if store.app}
        <div class="settings-row">Version <span>{store.app.version}</span></div>
        <div class="settings-row">Platform <span>{store.app.os} · {store.app.arch}</span></div>
      {/if}
      <button class="settings-row" onclick={network}>View device networks <Icon name="chevronRight" size={17}/></button>
    </section>
  {:else}
    <About {page} {openPage}/>
  {/if}
</div>
{/key}

{#if editing}
  <Modal title={selected?.label ?? 'Global speed limit'} onclose={() => (editing = false)}>
    <form id="setting-edit" onsubmit={(event) => { event.preventDefault(); void save() }}>
      <label class="label" for="setting-value">{field === 'speedLimit' ? 'Bytes per second' : 'Value'}</label>
      <input id="setting-value" class="field num" inputmode={field === 'speedLimit' ? 'text' : 'numeric'} bind:value={input} />
      <p class="mt-2 text-fg-2">{field === 'speedLimit' ? 'Leave empty for unlimited, or enter a rate such as 5 MB.' : `Enter a whole number from ${selected?.min} to ${selected?.max}.`}</p>
    </form>
    {#snippet footer()}
      <button class="btn btn-ghost" onclick={() => (editing = false)}>Cancel</button>
      <button form="setting-edit" type="submit" class="btn btn-primary" disabled={saving || value === null}>Save</button>
    {/snippet}
  </Modal>
{/if}

<style>
  .preferences { overflow-wrap:anywhere }
  .exit-app { min-height:48px; gap:8px; color:var(--mock-accent) }
  .link-row { display:grid; grid-template-columns:auto minmax(0,1fr) auto; align-items:center; text-align:left; gap:10px; padding:11px 12px; font-size:14px; font-weight:600 }
  .link-row small, footer { display:block; color:var(--text-2); font-size:13px; font-weight:400; margin-top:2px }
  footer { text-align:center; line-height:1.65 }
  footer strong { color:var(--mock-accent) }
</style>
