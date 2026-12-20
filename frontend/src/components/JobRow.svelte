<script lang="ts">
  import Icon from './Icon.svelte'
  import FileTile from './FileTile.svelte'
  import SegmentBar from './SegmentBar.svelte'
  import { store, isRunning } from '../lib/store.svelte'
  import { api } from '../lib/api'
  import { beginSwipe, closeSwipe } from '../lib/swipe'
  import { display, shown, reducedMotion } from '../lib/display.svelte'
  import { bytes, duration, eta, percent, speed } from '../lib/format'
  import type { Job, PathStat } from '../lib/types'

  let { job, dense = false, preview }: { job: Job; dense?: boolean; preview?: {rate:number; paths:PathStat[]; conns:number} } = $props()
  const online = $derived(!!preview || store.online)
  const compact = $derived(display.layout === 'Compact')
  const detailed = $derived(display.layout === 'Detailed')
  const rate = $derived(preview?.rate ?? (online ? store.speed[job.id] ?? 0 : 0))
  const paths = $derived(preview?.paths ?? store.paths[job.id] ?? [])
  const conns = $derived(preview?.conns ?? store.conns[job.id])
  const total = $derived(paths.reduce((sum,p) => sum + p.speed,0))
  const elapsed = $derived(job.completedAt && job.createdAt > 0 ? Math.floor((job.completedAt - job.createdAt) / 1000) : isRunning(job.status) ? job.elapsedSeconds : undefined)
  const pause = $derived(isRunning(job.status) || job.status === 'queued')
  const status = $derived(job.status === 'downloading' && !conns ? 'Waiting for connection' :
    ({ probing: 'Connecting', downloading: 'Downloading', queued: 'Queued', paused: 'Paused', completed: 'Completed', failed: 'Failed' })[job.status])
  const action = $derived(job.status === 'completed' ? 'Open' : job.status === 'failed' ? 'Retry' : pause ? 'Pause' : 'Resume')

  const selected = $derived(store.selected.has(job.id))
  const editable = $derived(job.status === 'paused' || job.status === 'completed')
  const right = $derived(pause || job.status === 'paused' ? 72 : 0)
  const left = $derived(editable ? 144 : 72)
  const gestureStatus = $derived(job.status)
  let offset = $state(0)
  let dragging = $state(false)
  let side = $state(0)
  let revealed = $state(false)
  let ready = $state(false)
  let card: HTMLElement
  $effect(() => {
    // A status change can replace Pause with Resume or invalidate an editor.
    void gestureStatus
    if (card) closeSwipe(card)
  })

  function invoke(run: () => void) {
    if (!revealed || !closeSwipe(card)) return
    run()
  }

  function hold(node: HTMLElement) {
    if (preview) return
    let timer: ReturnType<typeof setTimeout> | undefined
    let x = 0, y = 0, start = 0, pointer = -1, suppress = false
    const cancel = () => clearTimeout(timer)
    function reset() {
      cancel()
      pointer = -1
      dragging = revealed = ready = false
      offset = 0
      if (reducedMotion()) side = 0
    }
    function down(e: PointerEvent) {
      if (!e.isPrimary || e.button !== 0) return
      cancel()
      suppress = false
      if (store.selecting || (e.target as Element).closest('.rail')) return
      pointer = e.pointerId
      x = e.clientX
      y = e.clientY
      start = offset
      if (revealed || (e.target as Element).closest('.file-actions')) return
      timer = setTimeout(() => {
        pointer = -1
        suppress = true
        store.toggleSelected(job.id)
      }, 480)
    }
    function move(e: PointerEvent) {
      if (pointer !== e.pointerId) return
      const dx = e.clientX - x, dy = e.clientY - y
      if (!dragging) {
        if (Math.hypot(dx,dy) < 10) return
        cancel()
        suppress = true
        if (!store.swipeEnabled || store.selecting || Math.abs(dx) < Math.abs(dy)*1.3 ||
            (!start && dx > 0 && !right)) { pointer = -1; return }
        beginSwipe(node,reset)
        if (e.isTrusted) node.setPointerCapture(e.pointerId)
        dragging = true
        revealed = false
      }
      offset = Math.max(-left, Math.min(right, start + dx))
      side = Math.sign(offset)
      ready = Math.abs(offset) >= (offset < 0 ? left : right) * .45 && !!side
    }
    function finish(e: PointerEvent) {
      // Touch starts with implicit capture on the tapped child. Its loss bubbles
      // when the card takes capture and must not cancel the horizontal gesture.
      if (e.type === 'lostpointercapture' && e.target !== node) return
      if (pointer !== e.pointerId) return
      cancel()
      pointer = -1
      if (!dragging) return
      if (e.type !== 'pointerup' || !ready) { closeSwipe(node); return }
      dragging = false
      revealed = true
      offset = side < 0 ? -left : right
    }
    function click(e: MouseEvent) {
      if ((suppress && e.detail) || (revealed && !(e.target as Element).closest('.rail'))) {
        if (!suppress) closeSwipe(node)
        e.stopImmediatePropagation()
        e.preventDefault()
        suppress = false
      }
    }
    function context(e: Event) { e.preventDefault() }
    node.addEventListener('pointerdown', down)
    node.addEventListener('pointermove', move)
    node.addEventListener('click', click, true)
    node.addEventListener('contextmenu', context)
    const stops = ['pointerup', 'pointercancel', 'pointerleave', 'lostpointercapture'] as const
    for (const type of stops) node.addEventListener(type, finish)
    return { destroy() {
      closeSwipe(node)
      cancel()
      node.removeEventListener('pointerdown', down)
      node.removeEventListener('pointermove', move)
      node.removeEventListener('click', click, true)
      node.removeEventListener('contextmenu', context)
      for (const type of stops) node.removeEventListener(type, finish)
    } }
  }

  function runAction() {
    if (job.status === 'completed') return api.openFile(job.id)
    if (job.status === 'failed') return store.resume([job.id])
    return store.toggle(job)
  }
</script>

<article bind:this={card} use:hold class="clay-panel download-card item" inert={!!preview} class:compact class:dense class:selected class:selecting={store.selecting}>
  {#if side && !store.selecting}
    <div class="rail" class:leading={side > 0} class:ready inert={!revealed}>
      {#if side > 0 && right}
        <button onclick={() => invoke(runAction)}><Icon name={pause ? 'pause' : 'play'} size={19}/>{action}</button>
      {:else if side < 0}
        {#if editable}
          <button onclick={() => invoke(() => store.editId = job.id)}><Icon name="edit" size={19}/>{job.status === 'completed' ? 'Rename' : 'Edit'}</button>
        {/if}
        <button class="remove" onclick={() => invoke(() => store.askRemove([job.id]))}><Icon name="trash" size={19}/>Remove</button>
      {/if}
    </div>
  {/if}
  <div class="surface" class:dragging style:transform={offset ? 'translateX('+offset+'px)' : undefined}
    ontransitionend={e => { if (e.target === e.currentTarget && !offset && !dragging) side = 0 }}>
  <button class="pick" role="checkbox" aria-checked={selected} aria-label={`Select ${job.filename}`}
    disabled={!store.selecting || store.bulkBusy} aria-hidden={!store.selecting} onclick={() => store.toggleSelected(job.id)}>
    <span><Icon name="check" size={16} /></span>
  </button>
  <div class="file-top">
    <button disabled={store.selecting} class="file-heading" onclick={() => (store.detailsId = job.id)} aria-label={`Details for ${job.filename}`}>
      {#if shown('icons')}<FileTile category={job.category} size={compact ? 26 : 32} />{/if}
      <span class="min-w-0 flex-1">
        <span class="filename" title={job.filename}>{job.filename}</span>
        {#if job.status === 'downloading' || (!compact && job.status === 'completed' && shown('sizes'))}
          <span class="file-status">{job.status === 'downloading' ? (online ? speed(rate) : '—') : bytes(job.size)}</span>
        {:else if !compact && job.status !== 'completed'}
          <span class="file-status">{status}</span>
        {/if}
      </span>
    </button>
    <span class="status-chip" class:ready={online && job.status === 'downloading' && rate > 0}>{job.status === 'downloading' && rate > 0 ? 'Active' : status}</span>
  </div>
  {#if job.status !== 'completed'}
    <SegmentBar segments={job.segments} size={job.size} downloaded={job.downloaded} status={job.status} routes={paths.map(p => p.id)} />
  {/if}
  {#if online && job.status === 'downloading' && (shown('networks') || (shown('shares') && total > 0))}
    <div class="paths">
      {#each paths as path}
        <span data-band={path.kind}>{path.kind === 'wifi' ? 'Wi-Fi' : path.kind === 'cellular' ? 'Mobile' : path.label}
          {#if shown('networks')} {speed(path.speed)}{/if}
          {#if shown('shares') && total > 0} · {Math.round(100 * path.speed / total)}%{/if}
        </span>
      {/each}
    </div>
  {/if}
  <div class="summary-line file-footer" class:expanded={detailed || shown('connections')}>
    <div class="file-metrics">
      {#if job.size > 0}<span>{Math.floor(percent(job.downloaded, job.size))}%</span>{/if}
      {#if shown('sizes')}<span>{compact && job.size > 0 ? bytes(job.size) : bytes(job.downloaded) + (job.size > 0 ? ' of ' + bytes(job.size) : '')}</span>{/if}
      {#if !compact && elapsed != null && elapsed >= 0}<span>{duration(elapsed)} {job.completedAt ? 'total' : 'elapsed'}</span>{/if}
      {#if shown('eta') && rate > 0 && job.size > job.downloaded}<span>{eta(job.size - job.downloaded, rate)} left</span>{/if}
      {#if detailed && shown('sizes') && job.size > job.downloaded}<span>{bytes(job.size-job.downloaded)} remaining</span>{/if}
      {#if shown('connections') && online && conns != null && job.status === 'downloading'}<span>{conns} active connections</span>{/if}
    </div>
    {#if !store.selecting}
    <div class="file-actions" inert={dragging || revealed}>
    <button class="icon-btn" aria-label={`${action} ${job.filename}`} title={action} onclick={runAction}>
      <Icon name={job.status === 'completed' ? 'external' : job.status === 'failed' ? 'retry' : pause ? 'pause' : 'play'} size={19} />
    </button>
    <button class="icon-btn" aria-label={`Actions for ${job.filename}`} onclick={() => store.actionId = job.id}>
      <Icon name="more" size={19} />
    </button>
    <button class="icon-btn" aria-label={`Delete ${job.filename}`} title="Delete" onclick={() => store.askRemove([job.id])}>
      <Icon name="trash" size={18} />
    </button>
    </div>
    {/if}
  </div>
  {#if job.status === 'failed' && job.error}<p class="file-status text-bad truncate">{job.error}</p>{/if}
  </div>
</article>

<style>
  .compact .surface { padding:2px 8px 0; }
  .compact .file-top { margin:0; }
  .compact .filename { font-size:14px; -webkit-line-clamp:1; line-clamp:1; }
  .compact .file-heading { padding-left:3px; }
  .expanded { flex-wrap:wrap; gap:0 }
  .expanded .file-metrics { flex-basis:100%; column-gap:10px }
  .expanded .file-actions { margin-left:auto }
  .file-footer:not(.expanded) .file-metrics span + span::before { content:'· '; }
  .paths { display:flex; gap:4px 12px; flex-wrap:wrap; font-size:12px; overflow-wrap:anywhere; }
  .paths:not(:empty) { margin-top:8px; }
  .paths span { color:var(--band,var(--text-2)); }
  .item { position:relative; padding:0; user-select:none; touch-action:pan-y pinch-zoom; transition:background-color 170ms,border-color 170ms; }
  .surface { position:relative; padding:9px 13px 3px; background:inherit; transition:transform 230ms cubic-bezier(.22,.89,.35,1.06),padding-left 170ms; }
  .surface.dragging { transition:none; }
  .rail { position:absolute; inset:0 0 0 auto; display:flex; }
  .rail.leading { right:auto; left:0; }
  .rail button { display:flex; flex-direction:column; align-items:center; justify-content:center; gap:5px; width:72px; min-height:48px; font-size:12px; font-weight:650; color:var(--mock-accent); background:var(--clay-select); opacity:.68; transition:opacity 140ms; }
  .rail .remove { color:var(--bad); background:var(--bad-soft); }
  .rail.ready button { opacity:1; }
  .rail button:active { opacity:.7; }
  .item:not(.selecting) .file-heading::after { content:''; position:absolute; inset:0; z-index:1; }
  .file-actions { position:relative; z-index:2; transition:opacity 140ms; }
  .file-actions[inert] { opacity:0; pointer-events:none; }
  .item.selecting .surface { padding-left:59px; }
  .item.selected { background: var(--clay-select); border-color: var(--mock-accent); }
  .pick { position: absolute; inset: 0; width: 100%; z-index: 1; display: flex; align-items: center; padding-left: 12px; opacity: 0; pointer-events: none; transform: translateX(-8px); transition: transform 170ms, opacity 150ms; }
  .selecting .pick { opacity: 1; pointer-events: auto; transform: none; }
  .pick span { display: grid; place-items: center; width: 22px; height: 22px; border-radius: 7px; border: 2px solid var(--text-2); color: transparent; transition: color 150ms, background 150ms; }
  .selected .pick span { background: var(--mock-accent); color: var(--mock-ink); border-color: var(--mock-accent); }
</style>
