<script lang="ts">
  import type { Sample } from '../lib/store.svelte'
  let { samples, now, peak }: {samples: Sample[]; now:number; peak:number} = $props()
  const lines = ['combined','wifi','cellular'] as const
  function line(key:typeof lines[number]) {
    return samples.map((point,i) => {
      const gap = !i || point.time - samples[i-1].time > 2
      const x = (60 + point.time - now)*6
      const y = 78 - 74*point[key]/Math.max(1,peak)
      return (gap ? 'M' + x + ' ' + y.toFixed(1) + 'l0.01 0' : 'L' + x + ' ' + y.toFixed(1))
    }).join(' ')
  }
</script>

<svg viewBox="0 0 360 80" preserveAspectRatio="none" role="img" aria-label="Measured download speeds over the last 60 seconds">
  <path d="M0 4H360 M0 29H360 M0 54H360 M0 78H360" stroke="currentColor" opacity=".12"/>
  {#each lines as key}
    <path d={line(key)} data-band={key} stroke="var(--band,var(--mock-accent))"
      stroke-width={key === 'combined' ? 2.6 : 2} fill="none" stroke-linecap="round" stroke-linejoin="round" vector-effect="non-scaling-stroke"/>
  {/each}
</svg>
<style>
  svg { width:100%; height:clamp(64px,12vh,110px) }
</style>
