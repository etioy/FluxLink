<script lang="ts">
  import type { Page } from './SettingsDialog.svelte'
  import { store } from '../lib/store.svelte'
  import Icon from './Icon.svelte'
  import mit from '../../../LICENSE?raw'
  import artwork from '../../../android/app/src/main/res/drawable/ic_launcher_foreground.xml?raw'
  import go from '../notices/Go.txt?raw'
  import apache from '../notices/Apache-2.0.txt?raw'
  import lucide from '../notices/Lucide.txt?raw'
  import svelte from '../notices/Svelte.txt?raw'
  import tailwind from '../notices/Tailwind.txt?raw'
  import inter from '../notices/Inter.txt?raw'
  import mono from '../notices/JetBrainsMono.txt?raw'
  import fs from '../../../android/app/src/main/assets/licenses/github.com-kr-fs@v0.1.0.txt?raw'
  import sftp from '../../../android/app/src/main/assets/licenses/github.com-pkg-sftp@v1.13.13.txt?raw'
  import crypto from '../../../android/app/src/main/assets/licenses/golang.org-x-crypto@v0.61.0.txt?raw'
  import sys from '../../../android/app/src/main/assets/licenses/golang.org-x-sys@v0.51.0.txt?raw'

  let {page,openPage}:{page:Page; openPage:(next:Page)=>void} = $props()
  const notices = [
    ['AndroidX and Kotlin','Android components and runtime',apache],
    ['Go','Go runtime and standard library',go],
    ['github.com/kr/fs','File system utilities',fs],
    ['github.com/pkg/sftp','SFTP transfers',sftp],
    ['golang.org/x/crypto','SSH and cryptography',crypto],
    ['golang.org/x/sys','System interfaces',sys],
    ['Svelte','Frontend framework',svelte],
    ['Tailwind CSS','Interface styling',tailwind],
    ['Lucide and Feather','Interface icons',lucide],
    ['Inter','Interface typeface',inter],
    ['JetBrains Mono','Monospaced typeface',mono],
  ] as const
  // Use the packaged vector's paths and colours without injecting markup.
  const paths = [...new DOMParser().parseFromString(artwork,'application/xml').querySelectorAll('path')]
  const colour = (path:Element, key:string) => path.getAttribute('android:'+key)?.replace(/^#FF/,'#') ?? 'none'
</script>

{#snippet licence(text:string)}
  <div class="licence">
    {#each text.trim().split(/\r?\n\s*\r?\n/) as paragraph}
      <p>{paragraph.trim()}</p>
    {/each}
  </div>
{/snippet}

{#if page === 'About FluxLink'}
  <section class="clay-panel identity" aria-label="About">
    <svg viewBox="0 0 100 100" width="72" height="72" role="img" aria-label="FluxLink app icon">
      <defs><linearGradient id="launcher" x2="100%" y2="100%"><stop stop-color="#1A1F71"/><stop offset="1" stop-color="#4A2FE0"/></linearGradient></defs>
      <rect width="100" height="100" rx="23" fill="url(#launcher)"/>
      <g transform="translate(50 46.146) scale(.82) translate(-50 -50)" stroke-linecap="round" stroke-linejoin="round">
        {#each paths as path}
          <path d={path.getAttribute('android:pathData')} fill={colour(path,'fillColor')}
            stroke={colour(path,'strokeColor')} stroke-width={path.getAttribute('android:strokeWidth')}/>
        {/each}
      </g>
    </svg>
    <h2>FluxLink</h2>
    {#if store.app?.version}<p>Version {store.app.version}</p>{:else}<p>{store.syncFailed ? 'Version unavailable' : 'Checking version…'}</p>{/if}
    <p>Multi-network Android download manager</p>
    <strong>Developed by @etioy</strong>
    <small>Copyright © 2026 @etioy · Original FluxLink contributions</small>
  </section>
  <section class="clay-panel credits">
    <h2>Development credits</h2>
    <h3>FluxLink · @etioy</h3>
    <p>App design and branding, Android and Svelte integration, network recovery and statistics, secure storage, file export and download organisation.</p>
    <h3>Advance Download Manager · StrStark</h3>
    <p>The original segmented Go engine, multi-network support, Android socket binding, mobile bridge, WebView, foreground service and Svelte components form the foundation of FluxLink.</p>
  </section>
  <section class="clay-panel resources" aria-label="Project resources">
    <a href="https://github.com/etioy/FluxLink"><Icon name="brackets" size={18}/>Source code<Icon name="external" size={16}/></a>
    <button onclick={()=>openPage('Open-source licences')}><Icon name="fileText" size={18}/>Open-source licences<Icon name="chevronRight" size={16}/></button>
    <button onclick={()=>openPage('Third-party acknowledgements')}><Icon name="layers" size={18}/>Third-party acknowledgements<Icon name="chevronRight" size={16}/></button>
  </section>
{:else if page === 'Open-source licences'}
  <section class="clay-panel credits">
    <h2>Advance Download Manager</h2>
    <a class="source" href="https://github.com/StrStark/advance-download-manager">Upstream source <Icon name="external" size={15}/></a>
    {@render licence(mit)}
  </section>
  <section class="clay-panel resources">
    <button onclick={()=>openPage('Third-party acknowledgements')}><Icon name="layers" size={18}/>Third-party acknowledgements<Icon name="chevronRight" size={16}/></button>
  </section>
{:else}
  {#each notices as [name,description,text]}
    <details class="clay-panel">
      <summary><strong>{name}</strong><small>{description}</small></summary>
      {@render licence(text)}
    </details>
  {/each}
{/if}

<style>
  section, details { min-width:0; padding:14px; font-size:14px; line-height:1.5; overflow-wrap:anywhere }
  .identity { display:grid; justify-items:center; gap:4px; text-align:center; padding-block:18px }
  .identity h2 { font-size:21px; margin-top:5px }
  .identity strong, .source { color:var(--mock-accent) }
  .identity strong { margin-top:4px; font-size:15px }
  small, p { color:var(--text-2) }
  small { font-size:12px; display:block }
  .credits h2 { font-size:16px }
  .credits h3 { margin:10px 0 3px; font-size:14px }
  .credits p + h3 { border-top:1px solid var(--mock-edge); padding-top:10px }
  .resources, details { padding:0 14px }
  .resources :is(button,a) { display:grid; grid-template-columns:18px minmax(0,1fr) 16px; align-items:center; gap:10px; width:100%; text-align:left; min-height:50px; font-weight:550; padding-block:8px }
  .resources :is(button,a) + button { border-top:1px solid var(--mock-edge) }
  .resources :global(svg) { color:var(--mock-accent) }
  .source { display:inline-flex; align-items:center; gap:6px; min-height:44px }
  summary { cursor:pointer; padding-block:12px }
  .licence { display:grid; grid-template-columns:minmax(0,1fr); gap:1em; line-height:1.6; padding-bottom:12px; user-select:text; -webkit-user-select:text }
  .licence p { color:var(--text); white-space:normal }
</style>
