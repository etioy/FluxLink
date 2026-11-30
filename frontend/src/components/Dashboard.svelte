<script lang="ts">
  import { store } from '../lib/store.svelte'
  import { bytes, eta, percent, speed } from '../lib/format'
  import { cellularStatus, observedStatus } from '../lib/network-status'
  import Icon from './Icon.svelte'
  import Sparkline from './Sparkline.svelte'

  const bands = [{ kind: 'wifi', icon: 'wifi', title: 'Wi-Fi' }, { kind: 'cellular', icon: 'signal', title: 'Mobile' }] as const
  const connections = $derived(Object.values(store.conns).reduce((sum, count) => sum + count, 0))

  const work = $derived(store.ordered.filter(job => ['probing','downloading','queued'].includes(job.status)))
  const total = $derived(work.every(job => job.size > 0) ? work.reduce((sum, job) => sum + job.size, 0) : 0)
  const done = $derived(work.reduce((sum, job) => sum + job.downloaded, 0))
  const progress = $derived(Math.floor(percent(done, total)))
  const peak = $derived(Math.max(store.totalSpeed, ...store.history))
</script>

<div class="screen-stack dashboard-screen">
  <section class="clay-panel transfer-hero" aria-label="Combined download speed">
    <div class="hero-reading">
      <span class="status-icon"><Icon name="activity" size={17} /></span>
      <div class="hero-value"><p>Combined speed</p><strong class="hero-speed">{store.loaded && store.online ? speed(store.totalSpeed) : '—'}</strong></div>
      {#if store.loaded && store.online}<span class="status-chip">Peak {speed(peak)}</span>{/if}
    </div>
    <div class="hero-graph" role="img" aria-label="Recent measured throughput">
      <Sparkline values={store.online && store.history.length > 1 ? store.history : [0, 0]} width={360} height={30} filled />
    </div>
    <p>{!store.online ? 'Reconnecting to engine' : !store.loaded ? 'Loading downloads…' : `${connections} active connections`}</p>
  </section>

  <section class="clay-panel network-meters" aria-label="Network contributions">
    {#each bands as band (band.kind)}
      {@const known = store.links.find(link => link.kind === band.kind && link.enabled) ?? store.links.find(link => link.kind === band.kind)}
      {@const rate = store.bandStats[band.kind]?.speed ?? 0}
      {@const share = store.online && store.totalSpeed > 0 ? Math.min(100, Math.round(100 * rate / store.totalSpeed)) : 0}
      {@const ready = store.online && !!known?.enabled && !known.policyBlocked}
      <article class="network-meter" data-band={band.kind}>
        <div class="hero-label"><Icon name={band.icon} size={16} /><h3>{band.title}</h3>
          <span class="status-chip" class:ready>{ready ? 'Ready' : !store.online ? 'Unknown' : known?.policyBlocked ? 'Blocked' : 'Idle'}</span>
        </div>
        <strong>{store.loaded && store.online ? speed(rate) : '—'}</strong>
        <p title={known ? observedStatus(known) : band.kind === 'cellular' ? cellularStatus[store.cellular] : 'No connection observed'}>
          {store.loaded && store.online ? `${rate > 0 ? 'Transferring' : 'Idle'} · ${share}%` : '—'}
        </p>
      </article>
    {/each}
  </section>

  {#if store.loaded && store.online && work.length === 0}
    <section class="clay-panel empty-downloads" aria-label="Download activity">
      <h2>Nothing downloading</h2>
      <p>Paste a link to start. Wi-Fi and mobile speeds add up above.</p>
      <button class="btn btn-primary" onclick={() => (store.addOpen = {})}><Icon name="plus" size={17} />Add a download</button>
    </section>
  {:else if store.loaded && work.length > 0}
    <section class="clay-panel overall-progress" aria-label="Overall progress">
      <div class="summary-line"><h2>Overall progress</h2><span class="status-chip" class:ready={store.online && store.counts.active > 0}>{!store.online ? 'Reconnecting' : store.counts.active > 0 ? 'Downloading' : 'Queued'}</span></div>
      <div class="summary-line"><strong>{total ? progress + '%' : '—'}</strong><span>{bytes(done)}{total ? ` of ${bytes(total)}` : ''}</span></div>
      <progress max="100" value={total ? progress : undefined} aria-label="Overall download progress"></progress>
      <div class="summary-line"><span>{work.length} {work.length === 1 ? 'file' : 'files'} remaining</span>
        {#if store.online && total > done && store.totalSpeed >= 1}<span>{eta(total - done, store.totalSpeed)} left</span>{/if}
      </div>
    </section>
  {/if}
</div>
