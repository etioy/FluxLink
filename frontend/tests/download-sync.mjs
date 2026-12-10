// Run after vite build with CHROME_PATH pointing to a local Chromium browser.
import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { readFile, writeFile, mkdir, mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { execFile, spawn } from 'node:child_process'
import { once } from 'node:events'
import { promisify } from 'node:util'

async function scenario() {
  const preview = new URLSearchParams(location.search)
  window.addEventListener('error', e => { document.body.dataset.jsError = e.message })
  const job = { id: 'a', filename: 'sample.bin', url: 'https://example.com/sample.bin',
    category: 'other', status: 'queued', downloaded: 0, size: 100, segments: [], position: 1 }
  let jobs = JSON.parse(sessionStorage.jobs || '[]')
  const settings = { theme: preview.get('theme') || 'light', links: [], defaultConnections: 4,
    maxActive: 3, globalConnectionLimit: 32, perHostLimit: 16, maxRetries: 6,
    speedLimit: 0, multiLink: true, cellularConsent: true, allowVpn: false }
  if (preview.has('active')) {
    jobs = [{ ...job, filename: 'sample-file-1.zip', status: 'downloading', size: 263821722,
      downloaded: 16462643, dir: '/Download/FluxLink', connections: 16,
      resumable: true, probed: true, createdAt: Date.now() }]
  }
  const links = preview.has('screen') ? [
    { id: 'wifi', kind: 'wifi', label: 'Wi-Fi', state: 'connected', enabled: true },
    { id: 'cell', kind: 'cellular', label: 'Mobile data', state: 'connected', enabled: true },
  ] : []
  let stream
  const setTimer = window.setTimeout.bind(window)
  // Advance the production inactivity deadline without waiting 15 seconds.
  if (!preview.has('screen')) window.setTimeout = (fn, ms, ...args) => setTimer(fn, ms === 15000 ? 1500 : ms, ...args)
  const token = 'a'.repeat(64)
  const bootstrap = setInterval(() => {
    const channel = new MessageChannel()
    window.dispatchEvent(new MessageEvent('message', { ports: [channel.port2], data: JSON.stringify({
      kind: 'fluxlink-native', token, destination: 'Downloads / FluxLink',
    }) }))
  }, 25)
  window.fetch = async (url, init) => {
    if (init?.headers?.Authorization !== 'Bearer ' + token) throw Error('Missing bearer')
    if (url === 'api/events') return new Response(new ReadableStream({
      start(c) {
        stream = c
        init.signal.addEventListener('abort', () => c.error(init.signal.reason), { once: true })
      },
    }))
    if (url === 'api/ping') {
      clearInterval(bootstrap)
      return Response.json({ kind: 'android' })
    }
    const method = url.split('/').pop()
    if (method === 'Pause' || method === 'Resume') {
      const [ids] = JSON.parse(init.body)
      for (const item of jobs.filter(j => ids.includes(j.id))) {
        item.status = method === 'Pause' ? 'paused' : 'downloading'
        stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({name: 'job', data: item}) + '\n\n'))
      }
    }
    if (method === 'Remove') {
      const [ids] = JSON.parse(init.body)
      jobs = jobs.filter(j => !ids.includes(j.id))
      stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({name: 'jobs:removed', data: ids}) + '\n\n'))
    }
    if (method === 'AddDownload') jobs = [job] // Deliberately omit job SSE.
    if (method === 'UpdateSettings') Object.assign(settings, JSON.parse(init.body)[0])
    const result = { GetState: { jobs, batches: [], settings }, AddDownload: job, UpdateSettings: settings,
      PendingURLs: [], NetworkStatus: { links, cellular: 'unknown' }, AppInfo: { version: preview.has('screen') ? '1.0.0' : 'test' } }
    return Response.json({ result: result[method] })
  }
  const until = async (check) => {
    for (let i = 0; i < 300; i++) {
      if (check()) return
      await new Promise(resolve => setTimeout(resolve, 25))
    }
    throw Error('UI timeout: ' + check.toString() + ' ' + document.body.dataset.jsError)
  }
  const rows = () => document.querySelectorAll('.download-card')
  const button = label => [...document.querySelectorAll('button')].find(b => b.textContent.trim() === label)
  try {
    await until(() => document.body)
    if (preview.has('screen')) {
      await until(() => preview.has('active') ? rows().length === 1 : document.body.innerText.includes('No downloads yet'))
      if (preview.has('active')) {
        for (const scale of [0, 0, .8, 1, .95, 1]) {
          const paths = links.map((link, i) => ({ id: link.id, kind: link.kind, label: link.label,
            speed: scale * (i ? 1.2 : 2.8) * 1048576, conns: 8, bytes: 5000000 }))
          const data = [{ ...jobs[0], speed: scale * 4 * 1048576, conns: 16, paths }]
          stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({ name: 'progress', data }) + '\n\n'))
        }
      }
      const screen = preview.get('screen')
      if (screen === 'Details') rows()[0].querySelector('.file-heading').click()
      else if (screen === 'Add') document.querySelector('.flux-add').click()
      else if (screen === 'Batch') document.querySelector('.batch-shortcut').click()
      else if (screen !== 'Downloads') button(screen).click()
      const target = { Details: '.details-sheet', Add: '.flux-sheet', Batch: '.flux-sheet' }[screen]
      await until(() => target ? document.querySelector(target) : document.querySelector('h1')?.textContent === screen)
      await new Promise(resolve => setTimeout(resolve, 300))
      const pane = document.querySelector('.screen-scroll')
      if (pane.scrollWidth > pane.clientWidth + 1) throw Error('Screen overflows horizontally')
      document.body.dataset.test = 'passed'
      return
    }
    if (!sessionStorage.jobs) {
      await until(() => document.body.innerText.includes('No downloads yet'))
      button('Network').click()
      await until(() => button('Wi-Fi'))
      button('Wi-Fi').click()
      await until(() => button('Save changes') && !button('Save changes').disabled)
      button('Save changes').click()
      await until(() => document.querySelector('.save-network [role="status"]')?.textContent.includes('Applying'))
      await until(() => document.querySelector('.save-network [role="status"]')?.textContent.includes('Applied'))
      if (button('Wi-Fi').getAttribute('aria-pressed') !== 'true') throw Error('Applied mode is not selected')
      button('Settings').click()
      await until(() => button('Light')?.getAttribute('aria-pressed') === 'true')
      button('Dark').click()
      await until(() => document.documentElement.dataset.theme === 'dark' && button('Dark')?.getAttribute('aria-pressed') === 'true')
      button('Downloads').click()
      await until(() => document.querySelector('.flux-add'))
      document.querySelector('.flux-add').click()
      await until(() => document.querySelector('#add-url'))
      const input = document.querySelector('#add-url')
      input.value = job.url
      input.dispatchEvent(new Event('input', { bubbles: true }))
      await until(() => document.querySelector('.flux-sheet .btn-primary:enabled'))
      document.querySelector('.flux-sheet .btn-primary').click()
      await until(() => rows().length === 1)
      const tick = { id: job.id, status: 'downloading', downloaded: 42, size: 100,
        conns: 1, speed: 2, segments: [], paths: [] }
      stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({name: 'progress', data: [tick]}) + '\n\n'))
      await until(() => rows()[0]?.textContent.includes('42%'))
      button('Dashboard').click()
      await until(() => document.querySelector('.transfer-hero'))
      await until(() => document.querySelector('.transfer-hero').textContent.includes('1 active connections'))
      button('Downloads').click()
      await until(() => rows().length === 1)
      jobs = [{ ...job, status: 'downloading', downloaded: 73 },
        { ...job, id: 'b', filename: 'missed.bin', status: 'paused' }]
      // Leave the stream open and silent while the engine keeps changing.
      await until(() => rows().length === 2 && rows()[0].textContent.includes('73%'))
      sessionStorage.jobs = JSON.stringify(jobs)
      location.reload()
    } else {
      await until(() => rows().length === 2)
      document.querySelector('[aria-label="Pause sample.bin"]').click()
      await until(() => document.querySelector('[aria-label="Resume sample.bin"]'))
      document.querySelector('.download-filters button:nth-child(4)').click()
      document.querySelector('[aria-label="Resume sample.bin"]').click()
      await until(() => document.querySelector('[aria-label="Pause sample.bin"]'))
      await until(() => rows().length === 2)
      document.querySelector('[aria-label="Delete sample.bin"]').click()
      await until(() => document.querySelector('.btn-danger'))
      document.querySelector('.btn-danger').click()
      await until(() => rows().length === 1 && rows()[0].textContent.includes('missed.bin'))
      document.body.dataset.test = 'passed'
    }
  } catch (e) { document.body.dataset.error = String(e) }
}

const root = new URL('../dist/', import.meta.url)
const server = createServer(async (req, res) => {
  const path = new URL(req.url, 'http://127.0.0.1').pathname.slice(1)
  if (path && !/^assets\/[\w.-]+$/.test(path)) { res.writeHead(404).end(); return }
  const data = await readFile(new URL(path || 'index.html', root))
  res.setHeader('Content-Type', !path ? 'text/html' : path.endsWith('.js') ? 'text/javascript' : path.endsWith('.css') ? 'text/css' : 'application/octet-stream')
  res.end(path ? data : data.toString().replace('<head>', '<head><script>(' + scenario.toString() + ')()</script>'))
})
await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
const profile = await mkdtemp(join(tmpdir(), 'flux-sync-'))
try {
  const render = process.env.FLUX_RENDER_DIR
  if (render) {
    await mkdir(render, { recursive: true })
    const chrome = spawn(process.env.CHROME_PATH, ['--headless', '--disable-gpu', '--no-first-run',
      '--user-data-dir=' + profile, '--remote-debugging-port=0', 'about:blank'], { stdio: 'ignore', windowsHide: true })
    let socket
    async function waitFor(check) {
      for (let i = 0; i < 100; i++) {
        const result = await check()
        if (result) return result
        await new Promise(resolve => setTimeout(resolve, 100))
      }
      throw Error('Browser preview timed out')
    }
    try {
      const endpoint = await waitFor(async () => (await readFile(join(profile, 'DevToolsActivePort'), 'utf8').catch(() => '')).split('\n')[0])
      const pages = await (await fetch('http://127.0.0.1:' + endpoint + '/json/list')).json()
      socket = new WebSocket(pages.find(page => page.type === 'page').webSocketDebuggerUrl)
      await once(socket, 'open')
      let sequence = 0
      function send(method, params = {}) {
        const id = ++sequence
        return new Promise((resolve, reject) => {
          const callback = event => {
            const message = JSON.parse(event.data)
            if (message.id !== id) return
            socket.removeEventListener('message', callback)
            if (message.error) reject(Error(message.error.message))
            else resolve(message.result)
          }
          socket.addEventListener('message', callback)
          socket.send(JSON.stringify({ id, method, params }))
        })
      }
      for (const [screen, theme, active, width] of [
      ['Dashboard', 'dark', false, 390], ['Dashboard', 'dark', true, 390],
      ['Downloads', 'dark', false, 390], ['Downloads', 'dark', true, 390],
      ['Network', 'dark', true, 390], ['Settings', 'dark', false, 390],
      ['Dashboard', 'light', true, 360], ['Network', 'light', true, 360],
      ['Settings', 'light', false, 360], ['Add', 'light', false, 360],
      ['Batch', 'dark', false, 360], ['Details', 'light', true, 360],
      ]) {
        const name = [screen.toLowerCase(), theme, active ? 'active' : 'idle'].join('-')
        const url = 'http://127.0.0.1:' + server.address().port + '/?screen=' + screen + '&theme=' + theme + (active ? '&active' : '')
        await send('Emulation.setDeviceMetricsOverride', { width, height: 820, deviceScaleFactor: 1, mobile: true })
        await send('Page.navigate', { url })
        await waitFor(async () => {
          const { result } = await send('Runtime.evaluate', {
            expression: `location.href === ${JSON.stringify(url)} && document.body && { status: document.body.dataset.test, error: document.body.dataset.error, width: innerWidth }`,
            returnByValue: true,
          })
          if (result.value?.error) throw Error(name + ': ' + result.value.error)
          if (result.value?.status !== 'passed') return false
          assert.equal(result.value.width, width, name)
          return true
        })
        const { data } = await send('Page.captureScreenshot', { format: 'png' })
        await writeFile(join(render, name + '.png'), Buffer.from(data, 'base64'))
        console.log('Rendered ' + name)
      }
    } finally {
      socket?.close()
      const closed = once(chrome, 'close')
      chrome.kill()
      await closed
      await rm(join(profile, 'DevToolsActivePort'), { force: true })
    }
  }
  const { stdout } = await promisify(execFile)(process.env.CHROME_PATH, ['--headless', '--disable-gpu',
    '--no-first-run', '--user-data-dir=' + profile, '--virtual-time-budget=20000', '--dump-dom',
    'http://127.0.0.1:' + server.address().port + '/'], { timeout: 45000 })
  assert.match(stdout.match(/<body[^>]*(?:>(?![^<]*"))?/g)?.at(-1) ?? '', /data-test="passed"/)
  console.log('Passed add without SSE, silent-stream recovery, reload and resume from Paused filter')
} finally {
  server.close()
  await rm(profile, { recursive: true, force: true, maxRetries: 5 })
}
