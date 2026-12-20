<script lang="ts">
  import { reducedMotion } from '../lib/display.svelte'
  import { fly } from 'svelte/transition'
  import Icon from './Icon.svelte'
  import { store } from '../lib/store.svelte'

  import { positionSnackbar } from '../lib/snackbar'
  let visible = $state(false)
  let reading = $state(false)
  let scrollTimer: ReturnType<typeof setTimeout>
  function readingMessage() {
    reading = true
    clearTimeout(scrollTimer)
    scrollTimer = setTimeout(() => reading = false, 500)
  }
  const reduced = $derived(reducedMotion())
  const current = $derived(store.toasts[0])
  let closing = $state(false)

  $effect(() => {
    const notice = current
    if (!notice || closing || !visible || reading) return
    const timer = setTimeout(() => closing = true,
      notice.kind === 'error' ? 8000 : notice.kind === 'success' ? 3000 : 4500)
    return () => clearTimeout(timer)
  })
</script>

{#if current && !closing}
    {@const t = current}
    <div class="notice" inert use:positionSnackbar={value => visible = value}
      aria-live="polite" aria-atomic="true">
    <div class="flux-toast"
      out:fly={{y:6, duration:reduced ? 0 : 180}}
      onoutrostart={e => e.currentTarget.inert = true}
      onoutroend={() => { store.dismiss(t.id); closing = reading = false }}>
      <span class="symbol" class:text-ok={t.kind === 'success'} class:text-bad={t.kind === 'error'}>
        <Icon name={t.kind === 'success' ? 'checkCircle' : t.kind === 'error' ? 'alert' : 'info'} size={18}/>
      </span>
      <div class="message" onscroll={readingMessage}>
        <strong>{t.title}</strong>
        {#if t.body}<div class="body">{t.body}</div>{/if}
      </div>
      {#if t.action}
        <button class="open" onclick={() => { if (!closing) { closing = true; t.action?.run() } }}>{t.action.label}</button>
      {/if}
      <button class="icon-btn" onclick={() => closing = true} aria-label="Dismiss notification"><Icon name="x" size={17}/></button>
    </div>
    </div>
{/if}

<style>
  .notice {
    position:fixed; inset:var(--inset-top) env(safe-area-inset-right,0px) var(--inset-bottom) env(safe-area-inset-left,0px);
    z-index:70; pointer-events:none; visibility:hidden;
    display:flex; justify-content:center; align-items:flex-end; padding-inline:12px;
  }
  .notice:global(.placed) { visibility:visible; }
  @media (prefers-reduced-motion:no-preference) {
    .notice:global(.placed) .flux-toast { animation:appear 180ms ease-out; }
    @keyframes appear { from { opacity:0; translate:0 6px; } }
  }
  .flux-toast {
    display:flex; align-items:center; pointer-events:auto; width:fit-content; max-width:min(100%,380px);
    padding-left:12px; border-radius:15px; gap:8px; color:var(--text);
    box-shadow:0 2px 9px var(--clay-shade);
  }
  .symbol,.open { color:var(--mock-accent); }
  .symbol { flex:none; }
  .symbol.text-ok { color:var(--ok); }
  .symbol.text-bad { color:var(--bad); }
  .message { min-width:0; font-size:13px; line-height:17px; padding-block:6px; overflow-wrap:anywhere;
    max-height:min(114px, var(--room,52px) - 2px); padding-right:3px;
    overflow:auto; overscroll-behavior:contain; user-select:text; }
  strong { font-weight:620; }
  .body { color:var(--text-2); font-size:12px; overflow-wrap:anywhere; }
  .open { font-weight:650; min-width:48px; min-height:48px; }
  .flux-toast > .icon-btn { width:48px; height:48px; margin-left:-6px; flex:none; }
</style>
