<script lang="ts">
  import Modal from './Modal.svelte'
  import Icon from './Icon.svelte'
  import { store } from '../lib/store.svelte'
  import { api } from '../lib/api'
  import { parseBytes, speed } from '../lib/format'
  import type { Settings } from '../lib/types'

  let { editing = $bindable(false) }: { editing?: boolean } = $props()
  const performance = [
    { key: 'maxActive', label: 'Downloads at once', min: 1, max: 16 },
    { key: 'defaultConnections', label: 'Connections per network', min: 1, max: 32 },
    { key: 'globalConnectionLimit', label: 'Total connection limit', min: 1, max: 256 },
    { key: 'perHostLimit', label: 'Connections per host', min: 1, max: 128 },
    { key: 'maxRetries', label: 'Retries', min: 0, max: 20 },
  ] as const
  type Field = typeof performance[number]['key'] | 'speedLimit'
  const themes = [{ value: 'system', label: 'System' }, { value: 'light', label: 'Light' }, { value: 'dark', label: 'Dark' }] as const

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

<div class="screen-stack">
  <section aria-label="Storage" class="clay-panel settings-group">
    <h2 class="group-label">Storage</h2>
    <button class="settings-row" onclick={() => api.chooseDestination(false)}>
      <span class="summary-line"><span class="status-icon"><Icon name="folder" size={17} /></span><span><strong>Download folder</strong><small>{destination}</small></span></span><Icon name="chevronRight" size={17} />
    </button>
    <button class="settings-row" onclick={() => api.chooseDestination(true)}>Use Downloads / FluxLink</button>
  </section>

  <section aria-label="Appearance" class="clay-panel settings-group">
    <h2 class="group-label">Appearance</h2>
    <div class="clay-options">
      {#each themes as theme (theme.value)}
        <button aria-pressed={store.settings.theme === theme.value} disabled={saving || !store.loaded} onclick={() => update({ theme: theme.value })}>
          <span>{theme.label}</span>
        </button>
      {/each}
    </div>
  </section>

  <section aria-label="Performance" class="clay-panel settings-group">
    <h2 class="group-label">Performance</h2>
    {#each performance as option (option.key)}
      <div class="settings-row">
        <span>{option.label}</span>
        <span class="stepper">
          <button aria-label={`Decrease ${option.label}`} disabled={!store.loaded || saving || store.settings[option.key] <= option.min} onclick={() => update({ [option.key]: store.settings[option.key] - 1 })}>−</button>
          <button aria-label={`Edit ${option.label}, current value ${store.settings[option.key]}`} disabled={!store.loaded || saving} onclick={() => edit(option.key)}>{store.settings[option.key]}</button>
          <button aria-label={`Increase ${option.label}`} disabled={!store.loaded || saving || store.settings[option.key] >= option.max} onclick={() => update({ [option.key]: store.settings[option.key] + 1 })}>+</button>
        </span>
      </div>
    {/each}
    {#if !readyFor32}
      <button class="settings-row" disabled={saving || !store.loaded} onclick={allow32Connections}>
        <span>Allow up to 32 connections<small>Sets at least 16 per network and 32 per host and overall. For new downloads.</small></span>
        <Icon name="chevronRight" size={17} />
      </button>
    {/if}
    <button class="settings-row" disabled={!store.loaded} onclick={() => edit('speedLimit')}>
      <span>Global speed limit<small>Cap total download speed</small></span><span class="row-value">{store.settings.speedLimit > 0 ? speed(store.settings.speedLimit) : 'Unlimited'} <Icon name="chevronRight" size={17} /></span>
    </button>
  </section>

  <section aria-label="About" class="clay-panel settings-group">
    <div class="about-compact">
      <div>
        <h2 class="group-label">FluxLink</h2>
        <p class="about-tagline">Multi-network download manager · Version {store.app?.version ?? '1.0.0'}</p>
        <p class="about-author">Developed by <strong>@etioy</strong></p>
      </div>
    </div>
  </section>
</div>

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
