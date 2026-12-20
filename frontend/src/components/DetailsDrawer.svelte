<script lang="ts">
  import { reducedMotion } from '../lib/display.svelte'
  import { onMount } from 'svelte'
  import { fade, fly, slide } from 'svelte/transition'
  import { cubicOut } from 'svelte/easing'
  import type { Job } from '../lib/types'
  import Icon from './Icon.svelte'
  import FileTile from './FileTile.svelte'
  import SegmentBar from './SegmentBar.svelte'
  import StatusPill from './StatusPill.svelte'
  import { store, isRunning } from '../lib/store.svelte'
  import { api } from '../lib/api'
  import { bytes, eta, percent, speed } from '../lib/format'
  import { linkIcon, routeColors } from '../lib/icons'

  let { job }: { job: Job } = $props()
  const running = $derived(isRunning(job.status))
  const live = $derived(running && store.online)
  const sp = $derived(live ? store.speed[job.id] : undefined)
  const left = $derived(job.size > 0 ? Math.max(0, job.size - job.downloaded) : undefined)
  const clock = new Intl.DateTimeFormat(undefined, {hour:'numeric',minute:'2-digit'})
  const finish = $derived.by(() => {
    if (!left || !sp || sp < 1) return ''
    const now = new Date()
    const date = new Date(now.getTime() + left / sp * 1000)
    if (!Number.isFinite(date.getTime())) return ''
    return (date.toDateString() === now.toDateString() ? '' : date.toLocaleDateString() + ' ') + clock.format(date)
  })
  const paths = $derived(live ? store.paths[job.id] ?? [] : [])
  const pathTotal = $derived(paths.reduce((a,p) => a + p.speed, 0))
  const batch = $derived(job.batchId ? store.batches[job.batchId] : null)
  const protocol = $derived(job.url.match(/^([a-z]+):\/\//i)?.[1].toUpperCase())
  const reduced = $derived(reducedMotion())
  const ms = $derived(reduced ? 0 : 190)
  const spring = (x: number) => 1 + 1.35 * (x-1)**3 + .35 * (x-1)**2
  let full = $state(false)
  let advanced = $state(false)
  let handle: HTMLButtonElement
  let body: HTMLDivElement
  let drag = $state(0)
  let pointer: number | undefined
  let start = 0
  let moved = false
  const segs = $derived(advanced && job.segments ? [...job.segments].sort((a,b) => a.start-b.start) : [])
  function pathColor(id?: string) {
    const i = paths.findIndex(p => p.id === id)
    return i >= 0 && paths.length > 1 ? routeColors[i % routeColors.length] : null
  }

  onMount(() => {
    handle.focus({preventScroll:true})
  })
  function close() { store.detailsId = null }
  function resize(value: boolean) {
    full = value
    if (!full) body.scrollTop = 0
  }
  function down(e: PointerEvent) {
    if (!e.isPrimary || e.button !== 0) return
    if (handle.hasPointerCapture(e.pointerId) || e.isTrusted) handle.setPointerCapture(e.pointerId)
    pointer = e.pointerId
    start = e.clientY
    moved = false
  }
  function move(e: PointerEvent) {
    if (e.pointerId !== pointer) return
    drag = reduced ? 0 : Math.max(full ? 0 : -60, e.clientY - start)
    if (Math.abs(e.clientY - start) > 6) moved = true
  }
  function end(e: PointerEvent) {
    if (e.pointerId !== pointer) return
    pointer = undefined
    const distance = e.clientY - start
    drag = 0
    if (e.type === 'pointercancel') return
    if (distance > (full ? 140 : 70)) close()
    else if (Math.abs(distance) > 35) resize(distance < 0)
  }

  // Signed links can contain secrets in path segments as well as query strings.
  function preview(value: string) {
    try {
      const url = new URL(value)
      return url.host ? url.protocol + '//' + url.host + '/…' : 'Private link'
    } catch { return 'Private link' }
  }
  async function copy(value: string, label: string) {
    try {
      await navigator.clipboard.writeText(value)
      store.toast('success', label + ' copied')
    } catch { store.toast('error', 'Could not copy to clipboard') }
  }
  function curl() {
    const quote = (value: string) => "'" + value.replaceAll("'", "'\\''") + "'"
    return `curl -L -C - -o ${quote(job.filename)} -- ${quote(job.url)}`
  }
</script>

{#snippet rate(n: number | undefined)}
  <strong class="rate">{#key n == null ? '' : speed(n)}<span in:fly={{ duration: reduced ? 0 : 150, y: 2, opacity: .76 }}>{n == null ? '—' : speed(n)}</span>{/key}</strong>
{/snippet}

<button class="shade" aria-label="Dismiss details" tabindex="-1" onclick={close} transition:fade={{duration:ms}}
  onoutrostart={e => e.currentTarget.inert = true} onintrostart={e => e.currentTarget.inert = false}></button>
<div class="dock" in:fly={{y:'100%',duration:reduced ? 0 : 240,easing:spring,opacity:1}} out:fly={{y:'100%',duration:ms,easing:cubicOut,opacity:1}}
  onoutrostart={e => e.currentTarget.inert = true} onintrostart={e => e.currentTarget.inert = false}>
  <div class="details-sheet" class:full class:dragging={drag !== 0} style:transform={'translateY('+drag+'px)'}
    role="dialog" tabindex="-1" aria-modal="true" aria-label="Download details" inert={!!store.confirmRemove || !!store.editId}
    onkeydown={(e) => { if (e.key === 'Escape') close() }}>
    <header>
      <button class="grip" bind:this={handle} aria-label={full ? 'Collapse details' : 'Expand details'} aria-expanded={full}
        onpointerdown={down} onpointermove={move} onpointerup={end} onpointercancel={end}
        onclick={e => { if (!moved || !e.detail) resize(!full) }}><span></span></button>
      <button class="icon-btn close" onclick={close} aria-label="Close details"><Icon name="x"/></button>
    </header>
    <div class="content" bind:this={body}>
      <div class="identity">
        <FileTile category={job.category} size={40} />
        <div class="min-w-0">
          <h2>{job.filename}</h2>
          <StatusPill status={job.status} />
          {#if batch}
            <button class="batch" onclick={() => { store.clearFilters(); store.filter = {kind:'batch',id:batch.id}; close() }}>{batch.name}</button>
          {/if}
        </div>
      </div>
      {#if job.error}<p class="text-bad">{(/(:\/\/|token=|password=|authorization:)/i.test(job.error)) ? 'Could not access the source. Check the link and credentials.' : job.error}</p>{/if}
      <div class="summary">
        <div class="line">
          <strong class="percentage">{job.size > 0 ? Math.floor(percent(job.downloaded,job.size)) + '%' : '—'}</strong>
          <span>{bytes(job.downloaded)} / {job.size > 0 ? bytes(job.size) : 'Unknown size'}</span>
        </div>
        <SegmentBar segments={job.segments} size={job.size} downloaded={job.downloaded} status={job.status} routes={paths.map(p => p.id)} tall />
        <div class="metrics">
          {#if running}<div>Combined{@render rate(sp)}</div>{/if}
          {#if job.status !== 'completed'}
            <div>Remaining<strong>{left == null ? '—' : bytes(left)}</strong></div>
            {#if running}<div>Time left<strong>{left != null && sp ? eta(left,sp) : '—'}</strong></div>{/if}
          {/if}
        </div>
      </div>
      {#if running}
        <section aria-label="Network contribution">
          <div class="line"><h3>Network activity</h3>
            {#if live && store.conns[job.id] != null}<span>{store.conns[job.id]} transferring</span>{/if}
          </div>
          {#if paths.length}
            <div class="bar">
              {#each paths as p (p.id)}
                <span data-band={p.kind} style:width={(pathTotal > 0 ? p.speed/pathTotal*100 : 0)+'%'}></span>
              {/each}
            </div>
            {#each paths as p (p.id)}
              <div class="network" data-band={p.kind}>
                <Icon name={linkIcon[p.kind] ?? 'globe'} size={17}/>
                <div>
                  <div class="line"><strong>{p.kind === 'wifi' ? 'Wi-Fi' : p.kind === 'cellular' ? 'Mobile data' : p.label}</strong>{@render rate(p.speed)}</div>
                  <div class="line"><span>{bytes(p.bytes)} · {p.conns} active</span>
                    <span>{pathTotal > 0 ? Math.round(100*p.speed/pathTotal)+'%' : '—'}</span>
                  </div>
                </div>
              </div>
            {/each}
          {:else if live}<p>Waiting for network activity</p>{/if}
        </section>
      {/if}
      <dl>
        <div><dt>Added</dt><dd>{job.createdAt > 0 ? new Date(job.createdAt).toLocaleString() : '—'}</dd></div>
        {#if job.completedAt}<div><dt>Completed</dt><dd>{new Date(job.completedAt).toLocaleString()}</dd></div>{/if}
        {#if finish}<div><dt>Estimated finish</dt><dd>{finish}</dd></div>{/if}
        <div><dt>Protocol</dt><dd>{protocol ?? '—'}</dd></div>
        <div><dt>Resumable</dt><dd>{job.probed ? job.resumable ? 'Yes' : 'No' : 'Unknown'}</dd></div>
      </dl>
      <div class="line">
        <div>Original URL<p class="value">{preview(job.url)}</p></div>
        <button class="icon-btn" aria-label="Copy original URL" onclick={() => copy(job.url,'Full link')}><Icon name="copy" size={17}/></button>
      </div>
      <div class="line">
        <div>Current export folder<p class="value">{api.destination()}</p></div>
        <button class="icon-btn" aria-label="Open download folder" onclick={() => api.showDownloads(job.id)}><Icon name="folder" size={18}/></button>
      </div>
      {#if job.status === 'completed'}
        <button class="line advanced" onclick={() => store.editId = job.id}>Rename file <Icon name="chevronRight" size={17}/></button>
      {/if}
      <button class="line advanced" aria-expanded={advanced} onclick={() => { advanced = !advanced; if (advanced) resize(true) }}>
        Technical details <Icon name={advanced ? 'chevronDown' : 'chevronRight'} size={17}/>
      </button>
      {#if advanced}
        <div class="technical" transition:slide={{duration:ms}}>
          <p>Connection limits · {job.connections} per network, {store.settings.perHostLimit} per host, {store.settings.globalConnectionLimit} overall</p>
          {#each paths as p (p.id)}
            <p>{p.label} · {p.established ?? '—'} connected · {p.workers ?? '—'} workers</p>
          {/each}
          {#if segs.length > 1}
        <div>
          <div class="mb-2 flex items-center justify-between">
            <h3 class="text-[12px] font-semibold text-fg-2">Segments</h3>
            <span class="num text-[11px] text-fg-3">{segs.length}</span>
          </div>
          <div class="max-h-[180px] space-y-1 overflow-y-auto pr-1">
            {#each segs as s, i (s.start)}
              {@const len = s.end - s.start + 1}
              {@const p = Math.min(100, (s.done / len) * 100)}
              <div class="grid grid-cols-[22px_1fr_44px] items-center gap-2 text-[11px]">
                <span class="num text-fg-3">{i + 1}</span>
                <div class="h-1 overflow-hidden rounded-full bg-track">
                  <div
                    class="h-full rounded-full transition-[width] duration-300"
                    style="width:{p}%; background:{p >= 100 ? 'var(--ok)' : (pathColor(s.path) ?? (i % 2 ? 'var(--seg-b)' : 'var(--seg-a)'))}"
                  ></div>
                </div>
                <span class="num text-right text-fg-3">{bytes(len, 0)}</span>
              </div>
            {/each}
          </div>
        </div>
          {/if}
          {#if job.contentType}<p>Type · {job.contentType.split(';')[0]}</p>{/if}
          {#if job.dir}
            {@const path = job.dir + '/' + job.filename}
            <div class="line"><div>Private path<p class="value">{path}</p></div>
              <button class="icon-btn" aria-label="Copy private path" onclick={() => copy(path,'Path')}><Icon name="copy" size={16}/></button>
            </div>
          {/if}
          {#if job.finalUrl && job.finalUrl !== job.url}
            <div class="line"><div>Redirected to<p class="value">{preview(job.finalUrl)}</p></div>
              <button class="icon-btn" aria-label="Copy redirected URL" onclick={() => copy(job.finalUrl!,'Full link')}><Icon name="copy" size={16}/></button>
            </div>
          {/if}
          {#if job.etag}<div class="line"><div>ETag<p class="value">{job.etag}</p></div>
            <button class="icon-btn" aria-label="Copy ETag" onclick={() => copy(job.etag!,'ETag')}><Icon name="copy" size={16}/></button>
          </div>{/if}
          <button class="btn btn-outline" onclick={() => copy(curl(),'Command')}>Copy as curl</button>
        </div>
      {/if}
    </div>
    <footer>
      {#if job.status === 'completed'}
        <button class="btn btn-primary" onclick={() => api.openFile(job.id)}>Open</button>
        <button class="btn btn-outline" onclick={() => api.shareFile(job.id)}>Share</button>
        <button class="btn btn-outline" onclick={() => api.exportFile(job.id)}>Export</button>
      {:else if job.status === 'failed'}
        <button class="btn btn-primary" onclick={() => store.resume([job.id])}><Icon name="retry" size={16}/>Retry</button>
      {:else}
        {@const pause = running || job.status === 'queued'}
        <button class="btn btn-primary" onclick={() => store.toggle(job)}>
          <Icon name={pause ? 'pause' : 'play'} size={16}/>{pause ? 'Pause' : 'Resume'}
        </button>
        {#if job.status === 'paused'}<button class="btn btn-outline" onclick={() => store.editId = job.id}>Edit</button>{/if}
      {/if}
      <button class="icon-btn text-bad" aria-label="Remove download" onclick={() => store.askRemove([job.id])}><Icon name="trash" size={19}/></button>
    </footer>
  </div>
</div>

<style>
  .shade, .dock { position:fixed; inset:0; z-index:32; }
  .shade { background:var(--overlay); }
  .dock { top:auto; width:100%; max-width:600px; margin:auto; }
  .details-sheet {
    display:flex; flex-direction:column; background:var(--mock-bg); border:1px solid var(--mock-edge);
    border-radius:24px 24px 0 0; overflow:hidden; padding-bottom:var(--inset-bottom);
    height:69vh; height:min(69dvh,580px); max-height:calc(100dvh - var(--inset-top) - 6px);
    color:var(--text-2); font-size:13px; overflow-wrap:anywhere;
    transition:height 240ms cubic-bezier(.2,.85,.32,1.06),transform 190ms ease-out;
  }
  .details-sheet.full { height:96vh; height:96dvh; }
  .details-sheet.dragging { transition:none; }
  header { position:relative; flex:none; }
  .grip { display:grid; place-items:center; width:calc(100% - 108px); margin:auto; height:48px; touch-action:none; cursor:grab; }
  .grip span { width:42px; height:5px; border-radius:8px; background:var(--text-2); opacity:.55; }
  .close { position:absolute; top:0; right:5px; }
  .content { min-height:0; flex:1; overflow:auto; overscroll-behavior:contain; padding:0 16px 18px; }
  .identity,.line,.network,footer { display:flex; align-items:center; gap:9px; }
  .identity { margin:0 -16px 14px; background:var(--clay-raised); padding:0 16px 14px; }
  h2,h3,strong,.value,.advanced { color:var(--text); }
  h2,h3 { font-weight:670; }
  h2 { font-size:16px; margin-bottom:6px; line-height:1.35; }
  h3 { font-size:14px; }
  .batch { color:var(--mock-accent); margin-left:5px; }
  .line { justify-content:space-between; }
  .line > *, .network > div, .metrics > div { min-width:0; }
  .summary { padding:12px; background:var(--clay-raised); border-radius:16px; margin:8px 0 15px; }
  .summary .line { margin-bottom:8px; }
  .percentage { font-size:21px; }
  .metrics { display:flex; gap:5px; font-size:12px; }
  .metrics > div { flex:1; margin-top:12px; }
  .metrics strong { display:block; font-size:13px; margin-top:3px; }
  .rate span { display:inline-block; }
  .rate { font-variant-numeric:tabular-nums; }
  .bar { display:flex; margin:10px 0 4px; border-radius:5px; height:6px; overflow:hidden; background:var(--clay-recess); }
  .bar span { transition:width 240ms ease; background:var(--band,var(--mock-accent)); }
  .network { color:var(--band,var(--mock-accent)); padding:8px 0; }
  .network > div { flex:1; }
  .network .rate { color:inherit; }
  .network .line + .line { color:var(--text-2); font-size:12px; }
  dl { display:grid; gap:10px; grid-template-columns:repeat(2,minmax(0,1fr)); margin:12px 0; }
  dd { color:var(--text); }
  .content > .line { border-top:1px solid var(--mock-edge); padding:7px 0; }
  .advanced { width:100%; min-height:48px; font-weight:650; }
  .technical { display:grid; grid-template-columns:minmax(0,1fr); gap:10px; font-size:12px; }
  footer { flex:none; padding:8px 12px; }
  @media(max-width:360px) { footer { gap:5px; padding-inline:8px; } }
  footer .btn { flex:1; padding-inline:6px; }
  @media(max-height:520px) { .details-sheet { height:87dvh; } }
</style>
