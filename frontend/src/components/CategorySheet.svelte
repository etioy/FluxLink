<script lang="ts">
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import Modal from './Modal.svelte'
  import { store } from '../lib/store.svelte'
  import { categories } from '../lib/library'
  import { categoryLimit, extensions, suggested, iconFor, labelFor, validName } from '../lib/categories'

  let {jobId}: {jobId?:string} = $props()
  let view = $state<'pick'|'edit'|'delete'>('pick')
  let original = $state('')
  let draft = $state('')
  let rule = $state('')
  const suffixes = $derived(extensions(rule))
  const name = $derived(draft.trim())
  const custom = $derived(store.preferences.names)
  const full = $derived(custom.length >= categoryLimit)
  const counts = $derived(store.categoryIndex.counts)
  const job = $derived(jobId ? store.jobs[jobId] : undefined)
  const automatic = $derived(job ? suggested(store.preferences,job.filename,job.contentType,job.category) : '')
  const current = $derived(jobId ? store.categoryIndex.byId.get(jobId) : store.category)
  const valid = $derived(validName(name,custom.filter(n => n !== original)) && suffixes.every(v=>/^[a-z0-9]{1,16}$/.test(v)))
  const changed = $derived(name !== original || suffixes.join(',') !== (store.preferences.rules.get(original) ?? ''))
  const title = $derived(view === 'delete' ? 'Delete category?' :
    view === 'edit' ? original ? 'Rename category' : 'Create category' : jobId ? 'Change category' : 'Categories')

  function close() { store.categorySheet = null }
  onMount(() => {
    if (jobId && !job) { close(); return }
    const selected = document.querySelector<HTMLElement>('.category-row[aria-pressed=true]')
    selected?.focus({preventScroll:true})
    selected?.scrollIntoView({block:'nearest'})
  })

  function choose(n: string) {
    if (jobId) {
      if (!job) return close()
      const assigned = new Map(store.preferences.assigned)
      if (n) assigned.set(jobId,n)
      else assigned.delete(jobId)
      if (!store.saveCategories({names:custom,assigned})) return
      store.toast('success', 'Category updated', n || automatic)
    } else store.category = n
    close()
  }

  function edit(n = '') {
    original = draft = n
    rule = store.preferences.rules.get(n) ?? ''
    view = 'edit'
  }

  function change(next: string) {
    if ((!original && full) || (next && !valid)) return
    const names = original ? custom.map(n => n === original ? next : n).filter(Boolean) : [...custom,next]
    const assigned = new Map(store.preferences.assigned)
    if (original) {
      for (const [id,n] of assigned) {
        if (n !== original) continue
        if (next) assigned.set(id,next)
        else assigned.delete(id)
      }
    }
    const rules = new Map(store.preferences.rules)
    const folders = new Map(store.preferences.folders)
    rules.delete(original)
    if (next && suffixes.length) rules.set(next,suffixes.join(','))
    if (next && folders.has(original)) folders.set(next,folders.get(original)!)
    folders.delete(original)
    if (!store.saveCategories({names,assigned,rules,folders})) return
    if (original && store.category === original) store.category = next || 'All'
    view = 'pick'
    original = draft = ''
  }
</script>

{#snippet choice(n: string)}
  {@const count = counts.get(n) ?? 0}
  <button class="category-row" aria-pressed={current === n} onclick={() => choose(n)}>
    <Icon name={iconFor(n)} size={18}/>
    <span class="name">{labelFor(n)}</span>
    {#key count}<span class="count">{count}</span>{/key}
    <span class="tick">{#if current === n}<Icon name="check" size={17}/>{/if}</span>
  </button>
{/snippet}

<Modal sheet {title} width="max-w-md" onclose={close}>
  {#if view === 'pick'}
    {#if job}
      <button class="automatic" onclick={() => choose('')}>Automatic · {automatic}</button>
    {:else}
      {@render choice('All')}
    {/if}
    <h3>Default categories</h3>
    {#each categories.slice(1) as n (n)}{@render choice(n)}{/each}
    <h3>My categories</h3>
    {#each custom as n (n)}
      <div class="manage">
        {@render choice(n)}
        <button class="icon-btn" aria-label={'Rename ' + n} onclick={() => edit(n)}><Icon name="edit"/></button>
        <button class="icon-btn text-bad" aria-label={'Delete ' + n} onclick={() => { original=n; view='delete' }}><Icon name="trash"/></button>
      </div>
    {:else}
      <p>No custom categories yet.</p>
    {/each}
  {:else if view === 'edit'}
    <label class="label">Category name
      <input class="field" maxlength="64" bind:value={draft} onkeydown={e => { if (e.key === 'Enter' && valid && name !== original && !e.isComposing) change(name) }}/>
    </label>
    <label class="label">File extensions (optional)
      <input class="field" maxlength="160" placeholder="zip, rar, 7z" bind:value={rule}/>
    </label>
    <p>First matching custom category wins. Manual choices take priority.</p>
    {#if name && !valid}<p role="alert">Use a unique name and extensions of 1–16 letters or digits.</p>{/if}
  {:else}
    <p>Files in <strong>{original}</strong> will return to their automatic categories. No downloads will be deleted.</p>
  {/if}
  {#snippet footer()}
    {#if view === 'pick'}
      {#if full}
        <p>Limit of four custom categories reached.</p>
      {:else}
        <button class="btn btn-primary" onclick={() => edit()}>Create Category</button>
      {/if}
    {:else}
      <button class="btn btn-ghost" onclick={() => view='pick'}>Cancel</button>
      {#if view === 'delete'}
        <button class="btn btn-danger" onclick={() => change('')}>Delete category</button>
      {:else}
        <button class="btn btn-primary" disabled={!valid || !changed} onclick={() => change(name)}>Save</button>
      {/if}
    {/if}
  {/snippet}
</Modal>

<style>
  h3 { color:var(--text-2); font-weight:600; font-size:12px; padding:12px 10px 5px; }
  p { padding:8px 10px; font-size:13px; color:var(--text-2); overflow-wrap:anywhere; }
  .category-row,.manage { display:flex; width:100%; align-items:center; min-height:48px; gap:10px; border-radius:14px; padding:0 12px; text-align:start; }
  .category-row { transition:background 160ms,transform 140ms; }
  .category-row:active { transform:scale(.98); background:var(--clay-select); }
  .category-row[aria-pressed=true] { background:var(--clay-select); color:var(--mock-accent); font-weight:650; }
  .name { flex:1; min-width:0; overflow:hidden; white-space:nowrap; text-overflow:ellipsis; }
  .count { font-variant-numeric:tabular-nums; font-size:13px; }
  .tick { width:18px; }
  .manage { gap:0; padding:0; }
  .manage .category-row { flex:1; min-width:0; }
  .manage .icon-btn { flex:0 0 48px; min-height:48px; }
  .automatic { min-height:48px; }
  .automatic { padding:0 12px; color:var(--mock-accent); }
  .btn { padding-inline:10px; }
  @media(prefers-reduced-motion:no-preference) {
    .count,.tick { animation:enter 160ms ease-out; }
    @keyframes enter { from { opacity:.45; transform:translateY(3px) } }
  }
</style>
