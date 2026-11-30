<script lang="ts">
  let { values, width = 120, height = 28, filled = false }: { values: number[]; width?: number; height?: number; filled?: boolean } = $props()

  const line = $derived.by(() => {
    const max = Math.max(1, ...values) * 1.15
    const step = width / Math.max(1, values.length - 1)
    const pts = values.map((v, i) => [i * step, height - (v / max) * (height - 2) - 1])
    return pts.map(([x, y], i) => `${i ? 'L' : 'M'}${x.toFixed(1)} ${y.toFixed(1)}`).join(' ')
  })
</script>

<svg {width} {height} viewBox="0 0 {width} {height}" preserveAspectRatio={filled ? 'none' : 'xMidYMid meet'} class="overflow-visible" aria-hidden="true">
  {#if filled && values.length > 1}<path class="graph-fill" d={`${line} L${width} ${height} L0 ${height} Z`} />{/if}
  <path d={line} fill="none" stroke="var(--accent-2)" stroke-width="1.5" stroke-linejoin="round" />
</svg>
