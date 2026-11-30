<script lang="ts">
  import { untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import Toggle from './Toggle.svelte'
  import { store } from '../lib/store.svelte'
  import { api } from '../lib/api'
  import { bytes, speed } from '../lib/format'
  import { linkIcon } from '../lib/icons'
  import { cellularStatus, observedStatus } from '../lib/network-status'

  const modes = [
    { id: 'auto', label: 'Auto' }, { id: 'wifi', label: 'Wi-Fi' },
    { id: 'cellular', label: 'Mobile' }, { id: 'dual', label: 'Both' },
  ] as const
  type Mode = typeof modes[number]['id']
  function savedMode(): Mode {
    if (store.settings.multiLink) return 'dual'
    if (store.settings.links?.includes('kind:wifi')) return 'wifi'
    if (store.settings.links?.includes('kind:cellular')) return 'cellular'
    return 'auto'
  }

  let draftMode = $state<Mode | null>(null)
  let draftConsent = $state<boolean | null>(null)
  let draftVpn = $state<boolean | null>(null)
  let saving = $state(false)
  let applied = $state(false)
  const dirty = $derived(draftMode !== null || draftConsent !== null || draftVpn !== null)
  let cellularConsent = $state(untrack(() => store.settings.cellularConsent))
  let allowVpn = $state(untrack(() => store.settings.allowVpn))
  let diagnosticsOpen = $state(false)
  $effect(() => {
    if (draftConsent === null) cellularConsent = store.settings.cellularConsent
    if (draftVpn === null) allowVpn = store.settings.allowVpn
  })
  const mode = $derived(draftMode ?? savedMode())
  const transferredFor = (id: string) => Object.values(store.paths).flat().filter((p) => p.id === id).reduce((n, p) => n + (p.bytes ?? 0), 0)
  const friendlyLabel = (kind: string) => ({ wifi: 'Wi-Fi', cellular: 'Mobile data', ethernet: 'Ethernet', vpn: 'VPN', usb: 'USB' } as Record<string, string>)[kind] ?? 'Network'

  async function save() {
    if (saving) return
    saving = true
    const selectors = mode === 'wifi' ? ['kind:wifi'] : mode === 'cellular' ? ['kind:cellular'] :
      mode === 'dual' ? ['kind:wifi', 'kind:cellular', ...(allowVpn ? ['kind:vpn'] : [])] : []
    const current = $state.snapshot(store.settings)
    const links = draftMode !== null
      ? selectors
      : current.multiLink && current.links?.includes('kind:wifi') && current.links.includes('kind:cellular')
        ? [...current.links.filter(id => id !== 'kind:vpn'), ...(allowVpn ? ['kind:vpn'] : [])]
        : current.links
    const [result] = await Promise.all([store.run(api.updateSettings({ ...current,
      multiLink: draftMode === null ? current.multiLink : mode === 'dual', links, cellularConsent, allowVpn,
    }), 'Could not save network settings'),
    new Promise<void>(resolve => setTimeout(resolve, 350))])
    saving = false
    if (result) {
      applied = true
      store.settings = result
      draftMode = draftConsent = draftVpn = null
      store.refreshLinks()
    }
  }
</script>

<div class="screen-stack">
  <section class="clay-panel panel-inset" aria-label="Network mode">
    <h2>Network mode</h2>
    <div class="clay-options mode-options">
      {#each modes as option (option.id)}
        <button aria-pressed={option.id === mode} disabled={saving} onclick={() => (draftMode = option.id)}><span>{option.label}</span></button>
      {/each}
    </div>
    <p class="screen-note">{{ auto: 'Downloads use the current default network.', wifi: 'Downloads use Wi-Fi only.', cellular: 'Downloads use mobile data only.', dual: 'Downloads can use Wi-Fi and mobile data together.' }[mode]}</p>
    <Toggle checked={cellularConsent} disabled={saving} onchange={(checked) => (draftConsent = cellularConsent = checked)}
      label="Allow mobile data" hint="Use your carrier plan when the selected mode permits it." />
    <Toggle checked={allowVpn} disabled={saving} onchange={(checked) => (draftVpn = allowVpn = checked)}
      label="Allow VPN" hint="When a VPN is active, permitted traffic stays on the VPN." />
    {#if mode === 'cellular' && !cellularConsent}
      <p class="screen-note text-warn">Mobile-only downloads wait for your consent.</p>
    {/if}
    <div class="save-network">
      <button class="btn btn-primary" disabled={!store.loaded || saving || !dirty} onclick={save}>Save changes</button>
      <span role="status">
        {#if saving}
          <span class="status-chip applying"><span class="apply-spinner" aria-hidden="true"></span>Applying…</span>
        {:else if dirty}
          <span class="status-chip pending">Unsaved</span>
        {:else if applied}
          <span class="status-chip ready applied">Applied</span>
        {/if}
      </span>
    </div>
  </section>

  <section class="screen-stack" aria-label="Device networks">
    <h2>Device networks</h2>
    {#if !store.online}<p role="status" class="screen-note">Connection to the engine is unavailable.</p>{/if}
    {#each store.links as link (link.id)}
      {@const rate = store.linkSpeed[link.id] ?? 0}
      {@const conns = store.linkConnections[link.id] ?? 0}
      {@const ready = store.online && link.enabled && !link.policyBlocked}
      {@render device(link.kind, friendlyLabel(link.kind), store.online ? observedStatus(link) : 'Availability unknown',
        ready ? 'Ready' : store.online && link.policyBlocked ? 'Blocked' : 'Idle', rate, conns, transferredFor(link.id))}
    {/each}
    {#each ['wifi', 'cellular'] as kind (kind)}
      {#if !store.links.some(link => link.kind === kind)}
        {@render device(kind, friendlyLabel(kind), !store.online ? 'Availability unknown' :
          kind === 'wifi' ? 'No connection observed' : cellularStatus[store.cellular],
          store.online && kind === 'cellular' && !store.settings.cellularConsent ? 'Blocked' : 'Idle', 0, 0, 0)}
      {/if}
    {/each}
  </section>

  <details class="clay-panel diagnostics-panel" bind:open={diagnosticsOpen}>
    <summary>Advanced diagnostics</summary>
    <div class="diagnostics-list">
      {#each store.links as link (link.id)}
        <article>
          <strong>{friendlyLabel(link.kind)}</strong>
          <span>{Object.values(store.paths).flat().filter(p => p.id === link.id).reduce((n,p) => n+p.workers,0)} allocated · {Object.values(store.paths).flat().filter(p => p.id === link.id).reduce((n,p) => n+p.established,0)} established · {store.linkConnections[link.id] ?? 0} transferring</span>
          <span>{link.state ?? 'unknown'} · {link.enabled ? 'eligible' : 'inactive'}{link.policyBlocked ? ' · policy blocked' : ''}</span>
          <small>DNS: {link.dnsServers?.length ? link.dnsServers.join(', ') : 'not reported'} · interface: {link.name || 'not reported'} · handle: {link.id}</small>
        </article>
      {:else}
        <p class="screen-note">No network diagnostics are available.</p>
      {/each}
    </div>
  </details>
</div>

{#snippet device(kind: string, label: string, status: string, badge: string, rate: number, conns: number, transferred: number)}
  <article class="clay-panel network-entry" data-band={kind}>
    <div class="summary-line">
      <span class="status-icon"><Icon name={linkIcon[kind] ?? 'globe'} size={18} /></span>
      <div class="min-w-0 flex-1"><h3>{label}</h3><p>{status}</p></div>
      <span class="status-chip" class:ready={badge === 'Ready'}>{store.online ? badge : 'Unknown'}</span>
    </div>
    <strong class="network-rate">{store.online ? speed(rate) : '—'}</strong>
    {#if store.online}<p class="network-reading">{conns} active · {bytes(transferred)} transferred</p>{/if}
  </article>
{/snippet}
