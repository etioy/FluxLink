<script lang="ts">
  import { accents, display, fields, layouts, screens, shown, themes, units } from '../lib/display.svelte'
  import { store } from '../lib/store.svelte'
  import type { Job } from '../lib/types'
  import Icon from './Icon.svelte'
  import JobRow from './JobRow.svelte'
  import { speed } from '../lib/format'
  import Toggle from './Toggle.svelte'

  let { appearance }: { appearance:boolean } = $props()
  let paused = $state(false)
  const names = {system:'System default',light:'Light',dark:'Dark',amoled:'AMOLED Black'}
  const flags = Object.keys(fields) as (keyof typeof fields)[]
  const sample: Job = {
    id:'preview', filename:'Archive.zip', url:'', dir:'', category:'archives', status:'downloading',
    size:4000000000, downloaded:2600000000, resumable:true, probed:true, connections:16,
    segments:[], position:0, retries:0, createdAt:0, elapsedSeconds:210,
  }
  const preview = {
    rate:12400000, conns:16,
    paths:['wifi','cellular'].map((kind,i)=>({
      id:kind, label:kind, kind, workers:8, established:8, conns:8,
      speed:i ? 4400000 : 8000000, bytes:i ? 900000000 : 1700000000,
    })),
  }
</script>

{#if appearance}
  <section>
    <h2 class="group-label">Application theme</h2>
    {#each themes as theme}
      <button class="choice" aria-pressed={display.theme === theme} onclick={()=>store.setDisplay({theme})}>
        <span></span>{names[theme]}
      </button>
    {/each}
  </section>
  <section>
    <h2 class="group-label">Accent colour</h2>
    <div class="swatches">
      {#each accents as accent}
        <button aria-label={accent} aria-pressed={display.accent === accent} data-tone={accent}
          onclick={()=>store.setDisplay({accent})}>
          <span>{#if display.accent === accent}<Icon name="check" size={17}/>{/if}</span>
        </button>
      {/each}
    </div>
  </section>
{:else}
  <section>
    <h2 class="group-label">Download card layout</h2>
    <div class="clay-options">
      {#each layouts as layout}
        <button aria-pressed={display.layout === layout} onclick={()=>store.setDisplay({layout})}><span>{layout}</span></button>
      {/each}
    </div>
  </section>
{/if}

<section aria-label="Sample download">
  <h2 class="group-label">Live preview</h2>
  {#if appearance}
    <div class="clay-panel example">
      <div class="summary-line">
        <span class="status-icon"><Icon name="archive" size={18}/></span>
        <div class="flex-1"><strong>{sample.filename}</strong><br/>{paused ? 'Paused' : 'Downloading'} · 65%</div>
        <button class="icon-btn" aria-label={paused ? 'Resume preview' : 'Pause preview'} onclick={()=>paused=!paused}>
          <Icon name={paused ? 'play' : 'pause'} size={18}/>
        </button>
      </div>
      <div class="track"></div>
      <div class="summary-line"><b>{speed(paused ? 0 : preview.rate)}</b>{paused ? 'Paused' : '2 min remaining'}</div>
    </div>
  {:else}
    <JobRow job={sample} {preview}/>
  {/if}
</section>

{#if appearance}
  <button class="restore" onclick={()=>store.setDisplay({theme:'system',accent:'purple'})}>Restore default appearance</button>
{:else}
  <section class="clay-panel settings-group">
    <h2 class="group-label">Show on download cards</h2>
    {#each flags as key}
      <Toggle label={fields[key]} checked={shown(key)} onchange={value=>store.setDisplay({[key]:value})}/>
    {/each}
  </section>
  <section class="clay-panel settings-group">
    <h2 class="group-label">Speed units</h2>
    <div class="clay-options">
      {#each units as unit}
        <button aria-pressed={display.unit === unit} onclick={()=>store.setDisplay({unit})}><span>{unit}</span></button>
      {/each}
    </div>
    <h2 class="group-label mt-4">Startup screen</h2>
    <div class="clay-options">
      {#each screens as start}
        <button aria-pressed={display.start === start} onclick={()=>store.setDisplay({start})}><span>{start}</span></button>
      {/each}
    </div>
  </section>
{/if}

<style>
  section:not(.clay-panel) { padding:4px 4px 8px; min-width:0 }
  section:not(.clay-panel) + section:not(.clay-panel) { border-top:1px solid var(--mock-edge); padding-top:16px }
  .example { padding:10px 12px; font-size:13px }
  .example b, .example button { color:var(--mock-accent) }
  .track { height:5px; border-radius:4px; background:var(--mock-edge); margin:10px 0 }
  .track::before { content:''; display:block; width:65%; height:100%; background:var(--mock-accent); border-radius:inherit }
  h2 { margin-bottom:8px }
  .choice, .swatches, .swatches span { display:flex; align-items:center }
  .choice { width:100%; gap:10px; min-height:44px; font-size:14px }
  .choice span { width:17px; height:17px; border-radius:50%; border:1px solid var(--text-2) }
  .choice[aria-pressed=true] span { border:5px solid var(--mock-accent) }
  .swatches { flex-wrap:wrap; gap:2px }
  .swatches button { display:grid; place-items:center; width:clamp(40px,12vw,48px); height:48px }
  .swatches span { width:29px; height:29px; background:var(--tone); border-radius:50%; justify-content:center; color:#101420 }
  .swatches [aria-pressed=true] span { outline:2px solid var(--mock-accent); outline-offset:3px }
  .restore { border:1px solid var(--mock-edge); border-radius:24px; font-weight:600; font-size:14px; min-height:44px }
  .clay-options { display:flex }
  .clay-options button { flex:1 1 auto; min-width:0; padding-inline:3px; overflow-wrap:anywhere; height:auto; min-height:40px }
</style>
