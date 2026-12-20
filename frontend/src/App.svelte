<script lang="ts">
  import { onMount, flushSync } from 'svelte'
  import { api } from './lib/api'
  import DuplicateDialog from './components/DuplicateDialog.svelte'
  import { duplicate } from './lib/duplicates.svelte'
  import Modal from './components/Modal.svelte'
  import EditDownload from './components/EditDownload.svelte'
  import CategorySheet from './components/CategorySheet.svelte'
  import SortDownloads from './components/SortDownloads.svelte'
  import SelectionBar from './components/SelectionBar.svelte'
  import Topbar from './components/Topbar.svelte'
  import DownloadDial from './components/DownloadDial.svelte'
  import Dashboard from './components/Dashboard.svelte'
  import DownloadList from './components/DownloadList.svelte'
  import DetailsDrawer from './components/DetailsDrawer.svelte'
  import AddDialog from './components/AddDialog.svelte'
  import BatchDialog from './components/BatchDialog.svelte'
  import SettingsScreen from './components/SettingsDialog.svelte'
  import ConfirmRemove from './components/ConfirmRemove.svelte'
  import NetworkScreen from './components/NetworkDialog.svelte'
  import Toasts from './components/Toasts.svelte'
  import Icon from './components/Icon.svelte'
  import { store } from './lib/store.svelte'
  import { closeSwipe } from './lib/swipe'
  import { display, reducedMotion } from './lib/display.svelte'
  import type { Page } from './components/SettingsDialog.svelte'

  const tabs = [
    { name: 'Dashboard', icon: 'activity' },
    { name: 'Downloads', icon: 'inbox' },
    { name: 'Network', icon: 'globe' },
    { name: 'Settings', icon: 'sliders' },
  ] as const
  type Screen = typeof tabs[number]['name']

  let screen = $state<Screen>(display.start)
  let page = $state<Page>('')
  const tabIndex = $derived(tabs.findIndex(tab => tab.name === screen))
  let parents = $state<Page[]>([])
  let settingsPage: Page = ''
  let dashboardSection = $state<'statistics'|'overview'|null>(null)
  let heading: HTMLDivElement
  let toolbar: HTMLDivElement | undefined = $state()
  const positions = new Map<string,number>()
  let filterOffset = 0
  let transitions: Animation[] = []
  const needsData = $derived(screen !== 'Settings' || page === 'Download preferences' ||
    page === 'Network and connections' || page === 'Storage and files' || page === 'Gestures and interactions' ||
    page === 'Appearance' || page === 'Display preferences')
  const loading = $derived(needsData && !store.loaded)
  let firstSnapshot = $state(false)
  $effect(() => {
    if (!store.loaded) return
    firstSnapshot = true
    const timer = setTimeout(() => firstSnapshot = false, 200)
    return () => clearTimeout(timer)
  })
  function stopMotion() {
    for (const animation of transitions) animation.cancel()
    transitions = []
  }

  // Swap only the active view, restore scroll before paint and never keep an
  // outgoing screen (or its event listeners) alive for the animation.
  function changeView(update: () => void, distance: number) {
    stopMotion()
    positions.set(page || screen, scrollPane.scrollTop)
    const filters = scrollPane.querySelector('.statuses')
    if (filters) filterOffset = filters.scrollLeft
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur()
    flushSync(update)
    scrollPane.scrollTop = positions.get(page || screen) ?? 0
    scrollPane.querySelector('.statuses')?.scrollTo(filterOffset, 0)
    if (reducedMotion()) return
    for (const node of [heading, scrollPane, toolbar]) {
      if (!node?.isConnected) continue
      const offset = node === heading ? Math.sign(distance) * 8 : distance
      const animation = node.animate([
        { transform: `translateX(${offset}px)`, opacity: .55 },
        { transform: 'translateX(0)', opacity: 1 },
      ], { duration: 210, easing: 'cubic-bezier(.2,.8,.25,1)' })
      transitions.push(animation)
      animation.onfinish = () => { transitions = transitions.filter(a => a !== animation) }
    }
  }

  function backPage() {
    if (!page) return
    changeView(() => { page = parents.pop() ?? '' }, -32)
  }
  function openPage(next: Page) {
    if (next === page) return
    positions.delete(next)
    changeView(() => { parents.push(page); page = next }, 32)
  }
  let settingsEditor = $state(false)
  let exitState = $state<'idle'|'check'|'confirm'|'background'|'pause'>('idle')
  let exitTimeout: ReturnType<typeof setTimeout>
  function cancelExit() {
    if (exitState === 'confirm') exitState = 'idle'
  }
  function exitError() {
    exitState = 'idle'
    store.toast('error', 'Couldn’t confirm download status. Check your downloads before exiting.')
  }
  function requestExit(choice: 'check'|'background'|'pause') {
    if (exitState !== (choice === 'check' ? 'idle' : 'confirm')) return
    exitState = choice
    exitTimeout = setTimeout(exitError, 12000)
    try { api.exitApp(choice) } catch { clearTimeout(exitTimeout); exitError() }
  }
  let dial = $state<DownloadDial>()
  let expanded = $state(false)
  const overlay = $derived(!!(exitState !== 'idle' || duplicate.current || store.categorySheet || store.sorting ||
    store.addOpen || store.batchOpen || store.actionId || store.editId || store.confirmRemove || store.resetStats))
  let scrollPane: HTMLElement
  let systemDark = $state(matchMedia('(prefers-color-scheme: dark)').matches)

  $effect(() => {
    if (settingsEditor || !display.animations || overlay || expanded || store.detailsId) stopMotion()
    if (overlay || expanded || store.detailsId || store.selecting || !store.swipeEnabled) closeSwipe()
  })

  $effect.pre(() => {
    if (!store.selecting) return
    const visible = new Set(store.visibleIds)
    for (const id of store.selected) if (!visible.has(id)) store.selected.delete(id)
  })

  onMount(() => {
    store.init().catch(() => store.initializationFailed())
    const mq = window.matchMedia('(prefers-color-scheme: dark)')
    systemDark = mq.matches
    const update = (e: MediaQueryListEvent) => (systemDark = e.matches)
    mq.addEventListener('change', update)
    const motion = matchMedia('(prefers-reduced-motion: reduce)')
    motion.addEventListener('change', stopMotion)
    const result = (event: Event) => {
      if (exitState === 'idle') return
      clearTimeout(exitTimeout)
      const response = (event as CustomEvent<string>).detail
      if (response === 'confirm') exitState = 'confirm'
      else if (response === 'background') exitState = 'idle'
      else exitError()
    }
    window.addEventListener('exitResult', result)
    return () => {
      window.removeEventListener('exitResult', result)
      clearTimeout(exitTimeout)
      stopMotion()
      motion.removeEventListener('change', stopMotion)
      mq.removeEventListener('change', update)
    }
  })

  $effect(() => {
    const theme = display.theme ?? store.settings.theme
    document.documentElement.dataset.theme = theme === 'system' ? (systemDark ? 'dark' : 'light') : theme
    document.documentElement.dataset.accent = display.accent
    document.documentElement.dataset.motion = display.animations ? 'auto' : 'off'
  })

  function navigate(next: Screen) {
    closeSwipe()
    if (page && screen === next) {
      changeView(() => { parents = []; page = '' }, -32)
      return
    }
    if (screen === next) return
    const forward = tabs.findIndex(tab => tab.name === next) > tabIndex
    changeView(() => {
      if (screen === 'Settings') settingsPage = page
      page = next === 'Settings' ? settingsPage : ''
      settingsEditor = false
      store.detailsId = null
      store.exitSelection()
      store.actionId = null
      screen = next
    }, forward ? 16 : -16)
  }

  function showDownloads() {
    positions.delete('Downloads')
    filterOffset = 0
    navigate('Downloads')
    scrollPane.querySelector('.statuses [aria-pressed=true]')?.scrollIntoView({block:'nearest',inline:'nearest'})
  }

  window.__admBack = () => {
    if (exitState !== 'idle') { cancelExit(); return true }
    if (closeSwipe()) return true
    if (duplicate.current) { duplicate.current.choose('cancel'); return true }
    if (store.categorySheet) { store.categorySheet = null; return true }
    if (store.sorting) { store.sorting = false; return true }
    if (dial?.dismiss()) return true
    if (store.resetStats) store.resetStats = false
    else if (store.confirmRemove) store.confirmRemove = null
    else if (store.addOpen) store.addOpen = null
    else if (store.batchOpen) store.batchOpen = null
    else if (store.editId) { if (!store.editSaving) store.editId = null }
    else if (store.actionId) store.actionId = null
    else if (store.selecting) store.exitSelection()
    else if (settingsEditor) settingsEditor = false
    else if (page) backPage()
    else if (store.detailsId) store.detailsId = null
    else if (screen !== 'Downloads') navigate('Downloads')
    else if (store.search) store.search = ''
    else if (store.category !== 'All') store.category = 'All'
    else if (store.filter.kind !== 'all') store.filter = { kind: 'all' }
    else return false
    return true
  }
</script>

<div class="workspace">
<div class="flux-shell">
  <main class="flux-main" inert={expanded || overlay || !!store.detailsId}>
    <header class="flux-brand">
      <div class="route-title" bind:this={heading}>
      {#if page}
        <button class="icon-btn back-page" aria-label={'Back to ' + (parents.at(-1) || 'Settings')} inert={settingsEditor} onclick={backPage}><Icon name="chevronRight" size={20}/></button>
      {/if}
      <h1 class:subpage={!!page}>{page || screen}</h1>
      </div>
      <span class="flux-wordmark">FluxLink</span>
    </header>

    {#if needsData && !store.online && store.syncFailed}
        <div class="sync-state problem" role="alert">
          <span>{store.loaded ? 'Updates are unavailable. Showing saved information.' : 'Couldn’t load your downloads.'}</span>
          <button class="btn btn-outline" onclick={()=>store.retrySync()}>Retry</button>
        </div>
    {/if}
    {#if screen === 'Downloads' && store.loaded}
      <div class="toolbar-slot" bind:this={toolbar}>
        {#if store.selecting}<SelectionBar />{:else}<Topbar />{/if}
      </div>
    {/if}
    <section class="screen-scroll" class:download-feed={screen === 'Downloads'} class:firstSnapshot bind:this={scrollPane} aria-label={screen} onscroll={() => closeSwipe()}>
      {#if loading}
        {#if !store.syncFailed}
          <div class="placeholders" aria-hidden="true"><div></div><div></div></div>
        {/if}
      {:else if screen === 'Dashboard'}
        <Dashboard downloads={showDownloads} bind:expanded={dashboardSection} />
      {:else if screen === 'Downloads'}
        <DownloadList />
      {:else if screen === 'Settings'}
        <SettingsScreen bind:editing={settingsEditor} {page} {openPage} network={() => navigate('Network')} exitApp={() => requestExit('check')} />
      {/if}
      <NetworkScreen active={screen === 'Network' && !loading} />
    </section>
    <nav class="flux-nav" style:--tab={tabIndex} aria-label="Main navigation" inert={settingsEditor || store.resetStats}>
      <span class="tab-marker" aria-hidden="true"></span>
      {#each tabs as tab (tab.name)}
        <button aria-current={screen === tab.name ? 'page' : undefined} onclick={() => navigate(tab.name)}>
          <Icon name={tab.icon} size={19} />{tab.name}
        </button>
      {/each}
    </nav>
  </main>
  {#if screen === 'Downloads' && store.loaded && !store.detailsId && !store.selecting && !overlay}
    <DownloadDial bind:this={dial} bind:expanded />
  {/if}
  {#each screen === 'Downloads' && store.detailsId && store.jobs[store.detailsId] && !store.selecting ? [store.jobs[store.detailsId]] : [] as detail (detail.id)}
    <DetailsDrawer job={detail} />
  {/each}
</div>

{#if store.categorySheet}<CategorySheet jobId={store.categorySheet.jobId} />{/if}
{#if store.sorting}<SortDownloads />{/if}
{#if store.addOpen}{#key store.addOpen}<AddDialog initial={store.addOpen} />{/key}{/if}
{#if store.batchOpen}<BatchDialog initialText={store.batchOpen.text} initialTab={store.batchOpen.tab} />{/if}
{#if store.actionId && store.jobs[store.actionId]}
  {@const job = store.jobs[store.actionId]}
  <Modal title="Download actions" width="max-w-md" onclose={() => store.actionId = null}>
    <p class="break-all text-sm">{job.filename}</p>
    <div class="mt-3 grid gap-2">
      <button class="btn btn-outline" disabled={job.status !== 'paused' && job.status !== 'completed'} onclick={() => { store.editId = job.id; store.actionId = null }}>{job.status === 'completed' ? 'Rename' : 'Edit'}</button>
      {#if job.status !== 'paused' && job.status !== 'completed'}<p class="text-center text-sm text-fg-2">Only paused downloads can be edited.</p>{/if}
      <button class="btn btn-outline" onclick={() => { store.categorySheet = {jobId:job.id}; store.actionId = null }}>Change category</button>
      <button class="btn btn-outline" onclick={() => { store.toggleSelected(job.id); store.actionId = null }}>Select</button>
      <button class="btn btn-ghost text-bad" onclick={() => { store.askRemove([job.id]); store.actionId = null }}>Remove</button>
    </div>
  </Modal>
{/if}
{#if store.editId && store.jobs[store.editId]}<EditDownload job={store.jobs[store.editId]} />{/if}
{#if store.confirmRemove}<ConfirmRemove ids={store.confirmRemove.ids} label={store.confirmRemove.label} />{/if}
{#if exitState !== 'idle' && exitState !== 'check'}
  <Modal title="Exit FluxLink?" onclose={cancelExit} width="max-w-md">
    <p class="text-sm text-fg-2" role="status">{exitState === 'pause' ? 'Saving download progress…' : exitState === 'background' ? 'Checking background service…' : 'Downloads are running or queued. What would you like to do?'}</p>
    <div class="mt-3 grid gap-2">
      <button class="btn btn-primary" disabled={exitState !== 'confirm'} onclick={()=>requestExit('background')}>Continue in background</button>
      <button class="btn btn-outline" disabled={exitState !== 'confirm'} onclick={()=>requestExit('pause')}>Pause downloads and exit</button>
      <button class="btn btn-ghost" disabled={exitState !== 'confirm'} onclick={cancelExit}>Cancel</button>
    </div>
  </Modal>
{/if}
{#if store.resetStats}
  <Modal title="Reset statistics?" onclose={()=>store.resetStats=false}>
    <p>Start tracking again from now. Your files, download history and active downloads will stay unchanged.</p>
    {#snippet footer()}
      <button class="btn btn-ghost" onclick={()=>store.resetStats=false}>Cancel</button>
      <button class="btn btn-danger" onclick={()=>{store.resetStats=false; api.resetStatistics()}}>Reset statistics</button>
    {/snippet}
  </Modal>
{/if}
{#if duplicate.current}{#key duplicate.current}<DuplicateDialog />{/key}{/if}
<Toasts />
</div>
