import '@fontsource-variable/inter'
import '@fontsource-variable/jetbrains-mono'
import './app.css'
import './flux-mobile.css'
import { mount } from 'svelte'
import App from './App.svelte'
import { api, initApi } from './lib/api'
import { restoreDisplay } from './lib/display.svelte'

const target = document.getElementById('app')
if (!target) throw new Error('App mount element not found')
target.setAttribute('role','status')
target.setAttribute('aria-label','Loading FluxLink')
target.classList.add('boot-state')

void initApi().then(() => {
  restoreDisplay(api.displayPreferences)
  target.replaceChildren()
  target.removeAttribute('role')
  target.removeAttribute('aria-label')
  target.classList.remove('boot-state')
  return mount(App, { target })
}).catch((error) => {
  target.setAttribute('role', 'alert')
  target.removeAttribute('aria-label')
  target.classList.add('boot-state')
  const retry = document.createElement('button')
  retry.className = 'btn btn-outline'
  retry.textContent = 'Retry'
  retry.onclick = () => location.reload()
  const diagnostic = document.createElement('details')
  const title = document.createElement('summary')
  title.textContent = 'Advanced diagnostics'
  diagnostic.append(title, error?.message === 'Android native bridge unavailable'
    ? 'Android bridge timed out.' : 'Local application initialisation failed.')
  target.replaceChildren('FluxLink couldn’t start.',retry,diagnostic)
})
