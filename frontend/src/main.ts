import '@fontsource-variable/inter'
import '@fontsource-variable/jetbrains-mono'
import './app.css'
import './flux-mobile.css'
import { mount } from 'svelte'
import App from './App.svelte'
import { initApi } from './lib/api'

const target = document.getElementById('app')
if (!target) throw new Error('App mount element not found')

let apiReady = false
try {
  await initApi()
  apiReady = true
} catch (error) {
  target.setAttribute('role', 'alert')
  target.textContent = `Could not connect to the FluxLink download service. Please reopen FluxLink. ${String(error)}`
}

if (apiReady) mount(App, { target })
