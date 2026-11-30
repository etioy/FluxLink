<script lang="ts">
  import { onMount } from 'svelte'
  import Topbar from './components/Topbar.svelte'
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

  const tabs = [
    { name: 'Dashboard', icon: 'activity' },
    { name: 'Downloads', icon: 'inbox' },
    { name: 'Network', icon: 'globe' },
    { name: 'Settings', icon: 'sliders' },
  ] as const
  type Screen = typeof tabs[number]['name']

  let screen = $state<Screen>('Downloads')
  let settingsEditor = $state(false)
  let scrollPane: HTMLElement
  let systemDark = $state(false)

  onMount(() => {
    store.init().catch((e) => store.toast('error', 'Failed to load', String(e)))
    const mq = window.matchMedia('(prefers-color-scheme: dark)')
    systemDark = mq.matches
    const update = (e: MediaQueryListEvent) => (systemDark = e.matches)
    mq.addEventListener('change', update)
    return () => mq.removeEventListener('change', update)
  })

  $effect(() => {
    const theme = store.settings.theme
    document.documentElement.dataset.theme = theme === 'system' ? (systemDark ? 'dark' : 'light') : theme
  })

  function navigate(next: Screen) {
    if (screen === next) return
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur()
    settingsEditor = false
    store.detailsId = null
    screen = next
    scrollPane?.scrollTo(0, 0)
  }

  window.__admBack = () => {
    if (store.confirmRemove) store.confirmRemove = null
    else if (store.addOpen) store.addOpen = null
    else if (store.batchOpen) store.batchOpen = null
    else if (settingsEditor) settingsEditor = false
    else if (store.detailsId) store.detailsId = null
    else if (screen !== 'Downloads') navigate('Downloads')
    else if (store.search) store.search = ''
    else if (store.filter.kind !== 'all') store.filter = { kind: 'all' }
    else return false
    return true
  }
</script>

<div class="flux-shell">
  <main class="flux-main">
    <header class="flux-brand">
      <h1>{screen}</h1>
      {#if screen === 'Downloads'}
        <button class="icon-btn batch-shortcut" aria-label="Batch downloads" title="Batch downloads" onclick={() => (store.batchOpen = {})}><Icon name="layers" size={16} /></button>
      {/if}
      <span class="flux-wordmark">FluxLink</span>
    </header>

    {#if screen === 'Downloads'}<Topbar />{/if}
    <section class="screen-scroll" class:download-feed={screen === 'Downloads'} bind:this={scrollPane} aria-label={screen}>
      {#if screen === 'Dashboard'}
        <Dashboard />
      {:else if screen === 'Downloads'}
        <DownloadList />
      {:else if screen === 'Network'}
        <NetworkScreen />
      {:else}
        <SettingsScreen bind:editing={settingsEditor} />
      {/if}
    </section>
    {#if screen === 'Downloads'}
      <button class="btn btn-primary flux-add" onclick={() => (store.addOpen = {})} aria-label="Add download">
        <Icon name="plus" size={22} stroke={2.3} /> Add
      </button>
    {/if}
    <nav class="flux-nav" aria-label="Main navigation">
      {#each tabs as tab (tab.name)}
        <button aria-current={screen === tab.name ? 'page' : undefined} onclick={() => navigate(tab.name)}>
          <Icon name={tab.icon} size={19} />{tab.name}
        </button>
      {/each}
    </nav>
  </main>
  {#if screen === 'Downloads'}<DetailsDrawer />{/if}
</div>

{#if store.addOpen}{#key store.addOpen}<AddDialog initial={store.addOpen} />{/key}{/if}
{#if store.batchOpen}<BatchDialog initialText={store.batchOpen.text} initialTab={store.batchOpen.tab} />{/if}
{#if store.confirmRemove}<ConfirmRemove ids={store.confirmRemove.ids} label={store.confirmRemove.label} />{/if}
<Toasts />
