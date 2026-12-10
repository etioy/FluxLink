import '@fontsource-variable/inter'
import '@fontsource-variable/jetbrains-mono'
import './app.css'
import './flux-mobile.css'
import { mount } from 'svelte'
import App from './App.svelte'
import { initApi } from './lib/api'

const target = document.getElementById('app')
if (!target) throw new Error('App mount element not found')

void initApi().then(() => mount(App, { target })).catch((error) => {
  target.setAttribute('role', 'alert')
  target.textContent = `Could not connect to the FluxLink download service. Please reopen FluxLink. ${String(error)}`
})
