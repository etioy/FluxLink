<script module lang="ts">
  // A conflict confirmation may sit above an editor. Only the top layer accepts input.
  const layers: HTMLElement[] = []
  function activate(node: HTMLElement) {
    if (!layers.includes(node)) layers.push(node)
    for (const layer of layers) layer.inert = layer !== node
  }
  function releaseLayer(node: HTMLElement) {
    node.inert = true
    const index = layers.indexOf(node)
    if (index >= 0) layers.splice(index,1)
    const top = layers.at(-1)
    if (top) top.inert = false
  }
  function layer(node: HTMLElement) {
    activate(node)
    const body = node.querySelector<HTMLElement>('.scrollable')!
    // Native IME insets resize the WebView. Keep the focused field between the fixed controls.
    const observer = new ResizeObserver(() => {
      const field = document.activeElement
      if (node.inert || !(field instanceof HTMLElement) || !body.contains(field) ||
          !field.matches('input:not([type=checkbox],[type=radio],[type=range]),textarea,select')) return
      const area = body.getBoundingClientRect()
      const rect = field.getBoundingClientRect()
      if (rect.top < area.top || rect.bottom > area.bottom) field.scrollIntoView({block:'nearest'})
    })
    observer.observe(body)
    return { destroy() { observer.disconnect(); releaseLayer(node) } }
  }
</script>

<script lang="ts">
  import { reducedMotion } from '../lib/display.svelte'
  import type { Snippet } from 'svelte'
  import { fade, scale, fly } from 'svelte/transition'
  import { cubicOut } from 'svelte/easing'
  import Icon from './Icon.svelte'

  let {
    title,
    subtitle,
    width = 'max-w-lg',
    sheet = false,
    onclose,
    children,
    footer,
  }: { title: string; subtitle?: string; width?: string; sheet?: boolean; onclose: () => void; children: Snippet; footer?: Snippet } = $props()

  const reduced = $derived(reducedMotion())

  let offset = $state(0)
  let pointer = -1, start = 0
  function panel(node: HTMLElement) {
    if (!sheet) return scale(node, {start:0.97, duration: reduced ? 0 : 180, easing:cubicOut})
    return fly(node, {y:'100%', opacity:1, duration:reduced ? 0 : 240,
      easing:t => 1 + 1.45 * (t-1)**3 + .45 * (t-1)**2})
  }
  function grab(e: PointerEvent) {
    if (!e.isPrimary || e.button !== 0) return
    if (e.isTrusted) (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
    pointer = e.pointerId
    start = e.clientY
  }
  function release(e: PointerEvent) {
    if (pointer !== e.pointerId) return
    pointer = -1
    offset = 0
    if (e.type === 'pointerup' && e.clientY - start > 64) onclose()
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.stopPropagation()
      onclose()
    }
  }
</script>

<div
  use:layer
  class="layer fixed inset-0 z-50 flex items-end justify-center bg-[var(--overlay)] sm:items-center sm:px-4"
  class:bottom={sheet}
  transition:fade={{ duration: reduced ? 0 : sheet ? 230 : 180 }}
  onoutrostart={e => releaseLayer(e.currentTarget)}
  onintrostart={e => activate(e.currentTarget)}
  onmousedown={(e) => e.target === e.currentTarget && onclose()}
  {onkeydown}
  role="presentation"
>
  <div
    class="flux-sheet flex w-full {width} flex-col"
    transition:panel
    style:translate={offset ? '0 ' + offset + 'px' : undefined}
    role="dialog"
    aria-modal="true"
    aria-label={title}
  >
    {#if sheet}
      <button class="handle" aria-label="Dismiss categories" onpointerdown={grab}
        onpointermove={e => { if (!reduced && e.pointerId === pointer) offset = Math.max(0,e.clientY-start) }}
        onpointerup={release} onpointercancel={release} onclick={onclose}><span></span></button>
    {/if}
    <header class="sheet-header flex items-center justify-between gap-2 pl-4 pr-2 pt-2 pb-2 sm:px-5">
      <div class="min-w-0 [overflow-wrap:anywhere]">
        <h2 class="text-[15px] font-semibold tracking-[-0.01em] text-fg">{title}</h2>
        {#if subtitle}<p class="mt-0.5 text-[12.5px] text-fg-3">{subtitle}</p>{/if}
      </div>
      <button class="icon-btn size-12 shrink-0" onclick={onclose} aria-label="Close"><Icon name="x" /></button>
    </header>
    <div class="scrollable px-4 sm:px-5">
      {@render children()}
    </div>
    {#if footer}
      <footer class="sheet-footer flex flex-wrap items-center justify-end gap-2 px-4 sm:px-5">
        {@render footer()}
      </footer>
    {/if}
  </div>
</div>

<style>
  .layer { padding-top:calc(var(--inset-top) + 6px); }
  .layer:global([inert]) { pointer-events:none; }
  .layer .flux-sheet { overflow:hidden; min-width:0; max-height:94%; padding-bottom:var(--inset-bottom); overflow-wrap:anywhere; }
  header, footer { flex:none; padding-block:6px; }
  .bottom { align-items:flex-end; background: rgb(6 10 22 / .38); }
  .bottom header { padding-top:0; }
  .bottom footer { flex-wrap:nowrap; }
  .bottom footer :global(.btn) { min-width:0; padding-inline:8px; font-size:13px; white-space:normal; }
  @media (max-width:350px) { .bottom footer { padding-inline:8px; gap:4px; } }
  .scrollable { min-height:0; overflow:auto; overscroll-behavior:contain; padding-bottom:12px; scroll-padding-block:12px; }
  .handle { touch-action:none; height:44px; flex:none; display:grid; place-items:center; cursor:grab; }
  @media(max-height:500px) {
    .layer .flux-sheet { max-height:100%; }
    header,footer { padding-block:2px; }
    header p { display:none; }
  }
  @media(max-height:270px) {
    .layer .flux-sheet { overflow:auto; }
    .scrollable { flex:none; overflow:visible; }
  }
  .handle span { width:42px; height:5px; background:var(--text-2); border-radius:8px; opacity:.55; }
</style>
