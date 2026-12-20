<script lang="ts">
  import { slide } from 'svelte/transition'
  import { reducedMotion } from '../lib/display.svelte'
  import { store } from '../lib/store.svelte'
  import { categories } from '../lib/library'
  import { destination, subfolder, validFolder } from '../lib/categories'
  import Toggle from './Toggle.svelte'
  import Icon from './Icon.svelte'

  let {parent}:{parent:string} = $props()
  let group = $state('Videos')
  let input = $state('')
  const prefs = $derived(store.preferences)
  const options = $derived([...categories.slice(1),...prefs.names])
  const name = $derived(input.trim())
  const fallback = $derived(validFolder(group) ? group : 'Other')
  const valid = $derived(!name || validFolder(name))
  $effect(()=>{
    if (!options.includes(group)) group = 'Videos'
    input = prefs.folders.get(group) ?? ''
  })
  function save() {
    if (!valid) return
    const folders = new Map(prefs.folders)
    if (name) folders.set(group,name)
    else folders.delete(group)
    if (store.saveCategories({folders})) store.toast('success','Folder updated',destination(parent,subfolder(store.preferences,group)))
  }
</script>

<section class="clay-panel settings-group" aria-label="Organisation">
  <h2 class="group-label">Download organisation</h2>
  <Toggle checked={prefs.automatic} label="Enable automatic categorisation"
    hint="Use extension rules and file types. Manual choices always win."
    onchange={automatic=>store.saveCategories({automatic})}/>
  <button class="settings-row" onclick={()=>store.categorySheet={}}>
    <span>Categories and rules<small>Edit a custom category to set its extensions.</small></span>
    <Icon name="chevronRight" size={16}/>
  </button>
  <Toggle checked={prefs.subfolders} label="Use category folders"
    hint="Save new downloads in subfolders. Existing files stay where they are."
    onchange={subfolders=>store.saveCategories({subfolders})}/>
  {#if prefs.subfolders}
    <div transition:slide={{duration:reducedMotion()?0:160}}>
      <label class="label">Category
        <select class="field" bind:value={group}>
          {#each options as n}<option value={n}>{n}</option>{/each}
        </select>
      </label>
      <label class="label">Subfolder
        <input class="field" maxlength="64" placeholder={fallback} bind:value={input}/>
      </label>
      <p class="text-sm text-fg-2 [overflow-wrap:anywhere]">{valid ? destination(parent,name || fallback) : 'Use one folder name without path separators or reserved characters.'}</p>
      <button class="btn btn-primary" disabled={!valid || name===(prefs.folders.get(group)??'')} onclick={save}>Save folder</button>
    </div>
  {/if}
</section>
<style>
  div { display:grid; gap:10px; padding-top:8px; grid-template-columns:minmax(0,1fr) }
  .field { margin-top:5px; width:100%; min-width:0 }
  button.btn { justify-self:start }
</style>
