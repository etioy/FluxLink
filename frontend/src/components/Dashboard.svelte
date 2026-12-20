<script lang="ts">
  import { onMount } from 'svelte'
  import { slide } from 'svelte/transition'
  import { store, isRunning } from '../lib/store.svelte'
  import { api } from '../lib/api'
  import { reducedMotion } from '../lib/display.svelte'
  import { bytes, percent, speed } from '../lib/format'
  import { cellularStatus, observedStatus } from '../lib/network-status'
  import Icon from './Icon.svelte'
  import Sparkline from './Sparkline.svelte'

  let { downloads, expanded = $bindable(null) }: {
    downloads:()=>void; expanded?:'statistics'|'overview'|null
  } = $props()
  const bands = [{ kind:'wifi', icon:'wifi', title:'Wi-Fi' }, { kind:'cellular', icon:'signal', title:'Mobile' }] as const
  const statuses = ['active','queued','paused','completed','failed'] as const
  const connections = $derived(Object.values(store.conns).reduce((sum,count)=>sum+count,0))
  const ready = $derived(store.loaded && store.online)
  const active = $derived(store.ordered.filter(j=>isRunning(j.status)).slice(0,2))
  const counts = $derived(store.counts)
  const summary = $derived(statuses.filter(s=>counts[s]).map(s=>counts[s]+' '+s).join(' · ') || 'No downloads')
  const wifi = $derived(store.bandStats.wifi?.speed ?? 0)
  const mobile = $derived(store.bandStats.cellular?.speed ?? 0)
  const total = $derived(Math.max(store.totalSpeed,wifi+mobile))
  let visible = $state(!document.hidden)
  let clock = $state(Math.floor(performance.now()/1000))
  const now = $derived(Math.max(clock,store.history.at(-1)?.time ?? 0))
  const samples = $derived(store.history.filter(s=>s.time>=now-60))
  const peak = $derived(Math.max(store.totalSpeed,...samples.map(s=>s.combined)))
  type Stats = { wifi:number; cellular:number; other:number; completed:number; average?:number; peak:number; since:number }
  let stats = $state.raw<Stats>()
  const cumulative = $derived(stats ? bytes(stats.wifi+stats.cellular+stats.other) : '—')
  function open(status?:typeof statuses[number]) {
    store.clearFilters()
    if (status) store.filter = {kind:'status',status}
    downloads()
  }

  // Age the final trace out only while visible and idle. No network polling.
  $effect(()=>{
    if (!visible || !samples.length || store.totalSpeed) return
    const timer = setTimeout(()=>clock=Math.floor(performance.now()/1000),1000)
    return ()=>clearTimeout(timer)
  })
  onMount(()=>{
    const receive = (e:Event)=>stats=(e as CustomEvent<Stats>).detail
    const result = (e:Event)=>(e as CustomEvent<boolean>).detail
      ? store.toast('success','Statistics reset') : store.toast('error','Could not reset statistics')
    const visibility = ()=>{
      visible = !document.hidden
      clock = Math.floor(performance.now()/1000)
      api.watchStatistics(visible)
    }
    document.addEventListener('visibilitychange',visibility)
    window.addEventListener('transferStats',receive)
    window.addEventListener('statsReset',result)
    visibility()
    return ()=>{
      document.removeEventListener('visibilitychange',visibility)
      window.removeEventListener('transferStats',receive)
      window.removeEventListener('statsReset',result)
      api.watchStatistics(false)
    }
  })
</script>

{#if visible}
<div class="screen-stack dashboard-screen">
  <section class="clay-panel transfer-hero" aria-label="Combined download speed">
    <div class="summary-line"><p>Combined speed</p>{#if ready}<span class="status-chip">Peak {speed(peak)}</span>{/if}</div>
    <strong class="hero-speed">{ready ? speed(store.totalSpeed) : '—'}</strong>
    <Sparkline {samples} {now} {peak}/>
    <div class="summary-line ticks"><span>60s ago</span>
      <span>{ready ? connections+' active connections' : '—'}</span><span>Now</span>
    </div>
    <div class="legend"><span>Combined</span><span data-band="wifi">Wi-Fi</span><span data-band="cellular">Mobile</span></div>
  </section>

  <div class="network-meters">
    {#each bands as band}
      {@const known = store.links.find(l=>l.kind===band.kind && l.enabled) ?? store.links.find(l=>l.kind===band.kind)}
      {@const metric = store.bandStats[band.kind]}
      {@const rate = metric?.speed ?? 0}
      {@const status = known?.policyBlocked ? 'Blocked' : known?.enabled ? 'Idle' : known ? observedStatus(known) : band.kind==='cellular' ? cellularStatus[store.cellular] : 'No Wi-Fi observed'}
      <article class="network-meter" data-band={band.kind}>
        <div class="hero-label"><Icon name={band.icon} size={15}/>{band.title}</div>
        <strong>{ready ? speed(rate) : '—'}</strong>
        <p>{#if !ready}Unknown{:else if rate>0 || metric?.conns}
          {metric?.conns ?? 0} connections · {total ? Math.round(rate*100/total) : 0}%
        {:else}{status}{/if}</p>
      </article>
    {/each}
  </div>
  <div class="split" aria-hidden="true">
    {#each bands as band}
      <span data-band={band.kind} style:width={(ready && total ? (store.bandStats[band.kind]?.speed ?? 0)*100/total : 0)+'%'}></span>
    {/each}
  </div>

  {#each ['statistics','overview'] as name}
    {@const isStats = name==='statistics'}
    {@const shown = expanded===name}
    <section class="clay-panel disclosure">
      <button class="row" aria-expanded={shown} onclick={()=>expanded=shown ? null : isStats ? 'statistics' : 'overview'}>
        <Icon name={isStats ? 'activity' : 'layers'} size={17}/>
        <span><strong>Download {name}</strong><small>{isStats ? stats ? cumulative+' downloaded' : 'Statistics unavailable' : ready ? summary : 'Waiting for engine'}</small></span>
        <span class="arrow"><Icon name="chevronDown" size={17}/></span>
      </button>
      {#if shown}
        <div class="expanded" transition:slide={{duration:reducedMotion()?0:180}}>
          {#if isStats}
            {#if stats}
              <dl>
                <dt>Wi-Fi</dt><dd>{bytes(stats.wifi)}</dd>
                <dt>Mobile data</dt><dd>{bytes(stats.cellular)}</dd>
                {#if stats.other}<dt>Other networks</dt><dd>{bytes(stats.other)}</dd>{/if}
                <dt>Combined</dt><dd>{cumulative}</dd>
                <dt>Completed downloads</dt><dd>{stats.completed}</dd>
                <dt>Average active speed</dt><dd>{stats.average == null ? '—' : speed(stats.average)}</dd>
                <dt>Highest combined speed</dt><dd>{stats.peak ? speed(stats.peak) : '—'}</dd>
                <dt>Tracking since</dt><dd>{new Date(stats.since).toLocaleDateString()}</dd>
              </dl>
              <button class="shortcut" onclick={()=>store.resetStats=true}>Reset statistics</button>
            {:else}<p>Waiting for local transfer statistics.</p>{/if}
          {:else if ready}
            {#each statuses as status}
              <button class="count" onclick={()=>open(status)}><span>{status}</span><strong>{counts[status]}</strong><Icon name="chevronRight" size={15}/></button>
            {/each}
          {:else}<p>Download counts are unavailable while reconnecting.</p>{/if}
        </div>
      {/if}
    </section>
  {/each}

  {#if ready}
    <section class="clay-panel preview" aria-label="Download activity">
      <div class="summary-line">
        <h2>{active.length ? 'Active downloads' : counts.queued ? 'Waiting in queue' : 'Nothing downloading'}</h2>
        {#if counts.all}<button class="shortcut" onclick={()=>open()}>View all</button>{/if}
      </div>
      {#each active as job (job.id)}
        <button class="entry" onclick={()=>{open(); store.detailsId=job.id}}>
          <strong>{job.filename}</strong>
          <small>{bytes(job.downloaded)}{job.size>0 ? ' / '+bytes(job.size)+' · '+Math.floor(percent(job.downloaded,job.size))+'%' : ' · Size unknown'}</small>
          <progress aria-label="Download progress" max="100" value={job.size>0 ? percent(job.downloaded,job.size) : undefined}></progress>
        </button>
      {:else}
        <button class="btn btn-primary" onclick={()=>store.addOpen={}}><Icon name="plus" size={16}/>Add a download</button>
      {/each}
    </section>
  {/if}
</div>
{/if}

<style>
  .dashboard-screen { gap:8px; overflow-wrap:anywhere }
  .transfer-hero { gap:4px; padding:10px 12px }
  .hero-speed { font-size:clamp(26px,7.8vw,34px) }
  .ticks,.legend { font-size:11px; color:var(--text-2) }
  .legend { display:flex; gap:12px; justify-content:center; flex-wrap:wrap; font-weight:600 }
  .legend span { color:var(--band,var(--mock-accent)) }
  .legend span::before { content:'• '; }
  .network-meters { padding:0 }
  .network-meter { gap:2px; padding:9px 10px }
  .network-meter strong { font-size:17px }
  .network-meter p { font-size:12px; font-weight:500; color:var(--text-2) }
  .split { display:flex; height:5px; border-radius:6px; overflow:hidden; background:var(--mock-edge) }
  .split span { background:var(--band); transition:width 180ms ease }
  .disclosure { padding:0 }
  .row,.count { display:grid; width:100%; grid-template-columns:auto minmax(0,1fr) auto; text-align:left; align-items:center; gap:10px; padding:10px 12px; color:var(--mock-accent); font-size:14px }
  .row strong,.count span { color:var(--text) }
  .arrow { transition:transform 180ms }
  [aria-expanded=true] .arrow { transform:rotate(180deg) }
  small { display:block; font-size:12px; color:var(--text-2); margin-top:2px }
  .expanded { margin:0 12px; border-top:1px solid var(--mock-edge); font-size:13px }
  .expanded p { padding-block:12px }
  dl { display:grid; grid-template-columns:1fr auto; gap:8px; padding-top:12px; color:var(--text-2) }
  dd { text-align:right; font-weight:600; color:var(--text) }
  .count { grid-template-columns:1fr auto auto; min-height:44px; padding:0; text-transform:capitalize }
  .shortcut { min-height:44px; font-size:13px; font-weight:600; color:var(--mock-accent) }
  .preview { padding:4px 12px 10px }
  .preview h2 { font-size:14px; margin-block:10px }
  .entry { display:block; width:100%; text-align:left; padding-block:6px; font-size:13px }
  .entry strong { display:block; white-space:nowrap; overflow:hidden; text-overflow:ellipsis }
  progress { display:block; width:100%; height:5px; margin-top:6px; border-radius:5px; overflow:hidden; appearance:none; accent-color:var(--mock-accent) }
  progress::-webkit-progress-bar { background:var(--mock-edge) }
  progress::-webkit-progress-value { background:var(--mock-accent) }
</style>
