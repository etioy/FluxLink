import type {
  AddRequest,
  AppInfo,
  Batch,
  BatchRequest,
  ImportItem,
  Job,
  NetworkStatus,
  ProbeResult,
  Settings,
  State,
} from './types'

export interface Backend {
  startEvents(synchronize: (signal: AbortSignal) => Promise<void>): void
  reconnectEvents(): void
  getState(signal?: AbortSignal): Promise<State>
  addDownload(req: AddRequest): Promise<Job>
  pasteUrl(): Promise<string | null>
  probe(url: string, headers?: Record<string, string>): Promise<ProbeResult>
  /** Probes asynchronously; results arrive as `probe:result` events. */
  probeMany(session: string, urls: string[]): Promise<void>
  /** Must be called directly from a click handler to open the Android WebView file picker. */
  importFile(): Promise<ImportItem[]>
  createBatch(req: BatchRequest): Promise<Batch>
  pause(ids: string[]): Promise<void>
  resume(ids: string[], allowHttp?: boolean): Promise<void>
  remove(ids: string[], deleteFiles: boolean): Promise<void>
  retryFailed(batchId: string): Promise<void>
  openFile(id: string): Promise<void>
  exportFile(id: string): Promise<void>
  destination(): string
  chooseDestination(useDefault: boolean): void
  showDownloads(): Promise<void>
  updateSettings(s: Settings): Promise<Settings>
  setSpeedLimit(bps: number): Promise<void>
  diskFree(dir: string): Promise<number>
  /** URLs from native Android text sharing (returned once). */
  pendingURLs(): Promise<string[]>
  // ---- network ----
  networkStatus(): Promise<NetworkStatus>
  // ---- app ----
  appInfo(): Promise<AppInfo>
  on(event: string, cb: (data: any) => void): () => void
}

declare global {
  interface Window {
    /** Called by Android's back button; returns true if the UI handled it. */
    __admBack?: () => boolean
  }
}

function receiveNativePort(): Promise<{ token: string; port: MessagePort; destination: string }> {
  return new Promise((resolve, reject) => {
    const timeout = setTimeout(() => {
      window.removeEventListener('message', receive)
      reject(new Error('Android native bridge unavailable'))
    }, 10000)
    function receive(event: MessageEvent) {
      if (event.source !== null || event.ports.length !== 1 || typeof event.data !== 'string') return
      let hello
      try { hello = JSON.parse(event.data) } catch { return }
      if (hello?.kind !== 'fluxlink-native' || typeof hello.token !== 'string' ||
          !/^[a-f0-9]{64}$/.test(hello.token) || typeof hello.destination !== 'string') return
      clearTimeout(timeout)
      window.removeEventListener('message', receive)
      resolve({ token: hello.token, port: event.ports[0], destination: hello.destination })
    }
    window.addEventListener('message', receive)
  })
}

async function createAndroidBackend(): Promise<Backend> {
  const native = await receiveNativePort()
  const auth = { Authorization: `Bearer ${native.token}` }
  const res = await fetch('api/ping', { cache: 'no-store', headers: auth })
  if (!res.ok) throw new Error(`Android engine unavailable (${res.status} ${res.statusText})`)
  const ping = await res.json()
  if (ping.kind !== 'android') throw new Error('Unexpected API kind; expected Android loopback API')
  let destination = native.destination
  let pasteId = 0
  let pendingPaste: { id: string; complete: (url: string | null) => void } | undefined
  native.port.onmessage = (event) => {
    if (typeof event.data !== 'string') return
    try {
      const update = JSON.parse(event.data)
      if (pendingPaste && update?.pasteId === pendingPaste.id &&
          (update.url === null || typeof update.url === 'string')) {
        pendingPaste.complete(update.url)
        return
      }
      if (typeof update?.destination !== 'string') return
      destination = update.destination
      window.dispatchEvent(new Event('destinationchange'))
    } catch { /* Reject malformed messages. */ }
  }
  const nativeAction = (action: string, value?: string | boolean) =>
    native.port.postMessage(JSON.stringify({ action, value }))

  async function call<T = any>(method: string, ...args: unknown[]): Promise<T> {
    return request(method, args)
  }

  async function request<T>(method: string, args: unknown[], signal?: AbortSignal): Promise<T> {
    const res = await fetch(`api/call/${method}`, {
      method: 'POST',
      headers: { ...auth, 'Content-Type': 'application/json' },
      body: JSON.stringify(args),
      signal,
    })
    if (!res.ok) throw new Error(`${res.status} ${res.statusText}`)
    const body = await res.json()
    if (body.error) throw new Error(body.error)
    return body.result as T
  }

  const listeners = new Map<string, Set<(d: any) => void>>()
  const dispatch = (name: string, data: any) => listeners.get(name)?.forEach((cb) => cb(data))
  let eventController: AbortController | undefined
  async function events(synchronize: (signal: AbortSignal) => Promise<void>) {
    while (true) {
      const controller = new AbortController()
      eventController = controller
      // A suspended WebView can keep a stream open without receiving data.
      // The engine sends a heartbeat every five seconds, even when idle.
      let watchdog = setTimeout(() => controller.abort(), 15000)
      try {
        const res = await fetch('api/events', { headers: auth, cache: 'no-store', signal: controller.signal })
        if (!res.ok || !res.body) throw new Error(`events ${res.status}`)
        // Go registers this subscriber before flushing headers. Events arriving
        // during the snapshot are buffered in the stream and read afterwards.
        await synchronize(controller.signal)
        dispatch('connection:restored', null)
        const reader = res.body.getReader()
        const decoder = new TextDecoder()
        let buffer = ''
        while (true) {
          const chunk = await reader.read()
          if (chunk.done) break
          clearTimeout(watchdog)
          watchdog = setTimeout(() => controller.abort(), 15000)
          buffer += decoder.decode(chunk.value, { stream: true })
          const records = buffer.split('\n\n')
          buffer = records.pop() ?? ''
          for (const record of records) {
            const line = record.split('\n').find((x) => x.startsWith('data:'))
            if (line) {
              const event = JSON.parse(line.slice(5))
              dispatch(event.name, event.data)
            }
          }
        }
      } catch {
        // Reconnect on read, decode or snapshot failure.
      } finally {
        clearTimeout(watchdog)
        eventController = undefined
        controller.abort()
        dispatch('connection:lost', null)
      }
      await new Promise((resolve) => setTimeout(resolve, 1000))
    }
  }

  return {
    startEvents: (synchronize) => { void events(synchronize) },
    reconnectEvents: () => eventController?.abort(),
    getState: (signal) => request('GetState', [], signal),
    addDownload: (r) => call('AddDownload', r),
    pasteUrl: () => new Promise((resolve, reject) => {
      pendingPaste?.complete(null)
      const id = String(++pasteId)
      const timer = setTimeout(() => {
        pendingPaste = undefined
        reject(new Error('Clipboard request timed out'))
      }, 3000)
      pendingPaste = { id, complete: (url) => {
        clearTimeout(timer)
        pendingPaste = undefined
        resolve(url)
      } }
      try {
        nativeAction('pasteUrl', id)
      } catch (error) {
        clearTimeout(timer)
        pendingPaste = undefined
        reject(error)
      }
    }),
    probe: (u, h) => call('Probe', u, h ?? {}),
    probeMany: (s, u) => call('ProbeMany', s, u),
    importFile: () =>
      new Promise((resolve, reject) => {
        const input = document.createElement('input')
        input.type = 'file'
        input.accept = '.txt,.csv,.json,.list,text/plain'
        input.onchange = async () => {
          const f = input.files?.[0]
          if (!f) return resolve([])
          try {
            resolve(await call('ParseImport', f.name, await f.text()))
          } catch (e) {
            reject(e)
          }
        }
        input.oncancel = () => resolve([])
        input.click()
      }),
    createBatch: (r) => call('CreateBatch', r),
    pause: (ids) => call('Pause', ids),
    resume: (ids, allowHttp = false) => call('Resume', ids, allowHttp),
    remove: (ids, del) => call('Remove', ids, del),
    retryFailed: (b) => call('RetryFailed', b),
    openFile: async (id) => {
      nativeAction('openFile', id)
    },
    exportFile: async (id) => {
      nativeAction('exportFile', id)
    },
    destination: () => destination,
    chooseDestination: (useDefault) => nativeAction('chooseDestination', useDefault),
    showDownloads: async () => nativeAction('showDownloads'),
    updateSettings: (s) => call('UpdateSettings', s),
    setSpeedLimit: (b) => call('SetSpeedLimit', b),
    diskFree: (d) => call('DiskFree', d),
    pendingURLs: () => call('PendingURLs'),
    networkStatus: () => call('NetworkStatus'),
    appInfo: () => call('AppInfo'),
    on(ev, cb) {
      if (!listeners.has(ev)) listeners.set(ev, new Set())
      listeners.get(ev)!.add(cb)
      return () => listeners.get(ev)?.delete(cb)
    },
  }
}

/** The active backend; assigned by initApi() before the app mounts. */
export let api: Backend

export async function initApi() {
  api = await createAndroidBackend()
}
