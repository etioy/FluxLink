import { arrange, readOrder, type Order } from './library'
import { categoryIndex, categoryLimit, loadCategories, preferenceKey, type Preferences } from './categories'
import { SvelteSet } from 'svelte/reactivity'
import { display, type Display } from './display.svelte'
import { api } from './api'
import type { AppInfo, Batch, CellularObservation, Job, LinkKind, NetLink, PathStat, Progress, Settings, Status } from './types'

export type Filter =
  | { kind: 'all' }
  | { kind: 'status'; status: 'active' | 'queued' | 'completed' | 'failed' | 'paused' }
  | { kind: 'category'; category: string }
  | { kind: 'batch'; id: string }

export type Row = { type: 'job'; job: Job } | { type: 'batch'; batch: Batch; jobs: Job[] }

export interface Toast {
  id: number
  kind: 'info' | 'success' | 'error'
  title: string
  body?: string
  action?: { label: string; run: () => void; key?: string }
}

export interface BatchStats {
  total: number
  completed: number
  failed: number
  active: number
  paused: number
  queued: number
  size: number
  downloaded: number
  knownSize: boolean
  speed: number
}

export type StatusCounts = { all: number; active: number; queued: number; paused: number; completed: number; failed: number }

export type Sample = { time:number; combined:number; wifi:number; cellular:number }

class AppStore {
  jobs = $state<Record<string, Job>>({})
  batches = $state<Record<string, Batch>>({})
  settings = $state<Settings>({
    downloadDir: '',
    maxActive: 3,
    defaultConnections: 16,
    speedLimit: 0,
    maxRetries: 6,
    perHostLimit: 32,
    globalConnectionLimit: 32,
    userAgent: '',
    theme: 'system',
    categorizeByType: false,
    multiLink: true,
    links: ['kind:wifi', 'kind:cellular'],
    cellularConsent: true,
  })
  app = $state<AppInfo | null>(null)
  /** The device's network connections (refreshed by the Network panel). */
  links = $state<NetLink[]>([])
  cellular = $state<CellularObservation>('unknown')
  private linkRequest = 0
  /** Live per-route stats for each running download. */
  paths = $state<Record<string, PathStat[]>>({})
  speed = $state<Record<string, number>>({})
  conns = $state<Record<string, number>>({})
  history = $state.raw<Sample[]>([])
  resetStats = $state(false)

  private sample() {
    const time = Math.floor(performance.now()/1000)
    const combined = this.totalSpeed
    const last = this.history.at(-1)
    if (!combined && !last?.combined) return
    const point = {time, combined, wifi:this.bandStats.wifi?.speed ?? 0, cellular:this.bandStats.cellular?.speed ?? 0}
    // Coalesce events within each second, keeping the peak and its corresponding paths.
    if (last?.time === time && combined && last.combined >= combined) return
    this.history = [...this.history.filter(p=>p.time >= time-60 && p.time !== time),point]
  }
  loaded = $state(false)
  online = $state(false)
  syncFailed = $state(false)
  lastIssue = $state('')
  lastSync = $state<number>()
  private failureTimer?: ReturnType<typeof setTimeout>
  private initFailed = false

  initializationFailed() {
    this.initFailed = true
    this.lastIssue = 'Local interface initialisation failed'
    this.waitForRecovery()
  }

  private waitForRecovery() {
    if (this.failureTimer || this.syncFailed) return
    this.failureTimer = setTimeout(() => {
      this.failureTimer = undefined
      if (!this.online) this.syncFailed = true
    }, 5000)
  }

  retrySync() {
    if (!this.syncFailed) return
    if (this.initFailed) return location.reload()
    this.syncFailed = false
    this.waitForRecovery()
    api.reconnectEvents()
  }

  filter = $state<Filter>({ kind: 'all' })
  search = $state('')
  selected = new SvelteSet<string>()
  selecting = $derived(this.selected.size > 0)
  swipeEnabled = $derived(display.swipe)
  setDisplay(change: Partial<Display>) {
    Object.assign(display,change)
    try { api.saveDisplay(JSON.stringify(display)) }
    catch { this.toast('error','Could not save display preferences.') }
  }
  editId = $state<string | null>(null)
  editSaving = $state(false)
  actionId = $state<string | null>(null)
  bulkBusy = $state(false)

  exitSelection() {
    this.selected.clear()
  }

  toggleSelected(id: string) {
    if (this.bulkBusy) return
    if (this.selected.has(id)) this.selected.delete(id)
    else this.selected.add(id)
  }

  async bulk(kind: 'pause' | 'resume' | 'remove', ids: string[], deleteFiles = false) {
    if (this.bulkBusy || !ids.length) return
    const allow = kind === 'resume' && ids.some(id => /^(http|ftp):/i.test(this.jobs[id]?.url ?? '') && !this.jobs[id]?.allowHttp)
    if (allow && !window.confirm('Resume over unencrypted HTTP or FTP? Data may be read or modified in transit.')) return
    this.bulkBusy = true
    try {
      try {
        if (kind === 'remove') await api.remove(ids, deleteFiles)
        else if (kind === 'pause') await api.pause(ids)
        else await api.resume(ids, allow)
      } catch {
        // A response can be lost after some or all jobs have already changed.
      }
      const state = await api.getState()
      const status = new Map(state.jobs.map(j => [j.id, j.status]))
      // Use the existing event-stream recovery path if the command's update was missed.
      if (ids.some(id => this.jobs[id]?.status !== status.get(id))) api.reconnectEvents()
      const failed = ids.filter(id => {
        const s = status.get(id)
        if (kind === 'remove') return !!s
        if (kind === 'pause') return s !== 'paused'
        return !s || s === 'failed' || s === 'paused'
      })
      if (failed.length) {
        this.toast('error', 'Could not ' + kind + ' ' + failed.length + ' of ' + ids.length + ' downloads')
        if (this.selecting) {
          this.selected.clear()
          const visible = new Set(this.visibleIds)
          for (const id of failed) if (status.has(id) && visible.has(id)) this.selected.add(id)
        }
      } else {
        this.exitSelection()
        if (kind === 'remove') this.toast('success', ids.length === 1 ? 'Download removed' : ids.length + ' downloads removed')
        if (kind === 'resume' && this.filter.kind === 'status') this.filter = { kind: 'all' }
      }
      if (kind === 'remove') this.confirmRemove = null
    } catch {
      this.toast('error', 'Could not verify the download list. Check it before trying again.')
    } finally {
      this.bulkBusy = false
    }
  }
  collapsed = new SvelteSet<string>()
  detailsId = $state<string | null>(null)
  /** Sidebar drawer on narrow screens. */
  navOpen = $state(false)

  /** The add dialog, optionally initialized with an explicit URL and request options. */
  addOpen = $state<{ url?: string; filename?: string; size?: number; headers?: Record<string, string> } | null>(null)
  batchOpen = $state<{ text?: string; tab?: 'paste' | 'pattern' | 'import' } | null>(null)
  settingsOpen = $state(false)
  networkOpen = $state(false)
  confirmRemove = $state<{ ids: string[]; label: string } | null>(null)
  toasts = $state<Toast[]>([])
  private toastSeq = 0

  // ---------- derived ----------
  ordered = $derived(Object.values(this.jobs).sort((a, b) => a.position - b.position || a.createdAt - b.createdAt))

  totalSpeed = $derived(Object.values(this.speed).reduce((a, b) => a + b, 0))

  /** Live speed per network link across all downloads. */
  linkSpeed = $derived.by(() => {
    const out: Record<string, number> = {}
    for (const list of Object.values(this.paths)) for (const p of list) out[p.id] = (out[p.id] ?? 0) + p.speed
    return out
  })

  linkConnections = $derived.by(() => {
    const out: Record<string, number> = {}
    for (const list of Object.values(this.paths)) for (const p of list) out[p.id] = (out[p.id] ?? 0) + p.conns
    return out
  })

  bandStats = $derived.by(() => {
    const out: Partial<Record<LinkKind, { speed: number; conns: number }>> = {}
    for (const list of Object.values(this.paths)) for (const p of list) {
      const band = (out[p.kind as LinkKind] ??= { speed: 0, conns: 0 })
      band.speed += p.speed
      band.conns += p.conns
    }
    return out
  })

  /** Links that multi-link downloads will use right now. */
  activeLinks = $derived(this.settings.multiLink ? this.links.filter((l) => l.enabled) : [])

  counts = $derived.by(() => {
    const c: StatusCounts = { all: 0, active: 0, queued: 0, paused: 0, completed: 0, failed: 0 }
    const cats: Record<string, number> = {}
    for (const j of this.ordered) {
      c.all++
      const g = group(j.status)
      c[g]++
      cats[j.category] = (cats[j.category] ?? 0) + 1
    }
    return { ...c, cats }
  })

  batchList = $derived(Object.values(this.batches).sort((a, b) => a.createdAt - b.createdAt))

  batchStats = $derived.by(() => {
    const out: Record<string, BatchStats> = {}
    for (const b of Object.values(this.batches)) {
      out[b.id] = { total: 0, completed: 0, failed: 0, active: 0, paused: 0, queued: 0, size: 0, downloaded: 0, knownSize: true, speed: 0 }
    }
    for (const j of this.ordered) {
      const s = j.batchId ? out[j.batchId] : undefined
      if (!s) continue
      s.total++
      const g = group(j.status)
      if (g === 'completed') s.completed++
      else if (g === 'failed') s.failed++
      else if (g === 'active') s.active++
      else if (g === 'paused') s.paused++
      else s.queued++
      if (j.size > 0) s.size += j.size
      else s.knownSize = false
      s.downloaded += j.downloaded
      s.speed += this.speed[j.id] ?? 0
    }
    return out
  })

  category = $state('All')
  categorySheet = $state<{ jobId?: string } | null>(null)
  preferences = $state.raw<Preferences>(loadCategories('{}'))
  categoryIndex = $derived(categoryIndex(Object.values(this.jobs), this.preferences))

  saveCategories(change: Partial<Preferences>) {
    const next = {...this.preferences,...change}
    const {names,assigned,rules,folders} = next
    if (names.length > Math.max(categoryLimit, this.preferences.names.length)) return false
    try {
      const value = JSON.stringify({...next, assigned:[...assigned], rules:[...rules], folders:[...folders]})
      if (value.length > 512 * 1024) throw Error('Category preferences too large')
      api.saveCategories(value)
    } catch {
      this.toast('error','Could not save categories.')
      return false
    }
    this.preferences = next
    return true
  }

  pruneAssignments() {
    const {names, assigned} = this.preferences
    if (!assigned.size) return
    const remaining = new Map([...assigned].filter(([id]) => Object.prototype.hasOwnProperty.call(this.jobs,id)))
    if (remaining.size !== assigned.size) this.saveCategories({names,assigned:remaining})
  }
  order = $state<Order>(readOrder(''))
  sorting = $state(false)
  midnight = $state(new Date().setHours(0,0,0,0))

  setOrder(order: Order) {
    this.order = order
    api.saveOrder([order.key, order.descending ? 'desc' : 'asc', order.grouped ? 'day' : 'flat'].join(':'))
    this.sorting = false
  }

  clearFilters() {
    this.search = ''
    this.category = 'All'
    this.filter = { kind: 'all' }
  }

  candidates = $derived.by(() => {
    const q = this.search.trim().toLowerCase()
    return this.ordered.filter(j => (!q || j.filename.toLowerCase().includes(q)) &&
      (this.category === 'All' || this.categoryIndex.byId.get(j.id) === this.category))
  })

  filterCounts = $derived.by(() => {
    const c: StatusCounts = { all: this.candidates.length, active: 0, queued: 0, paused: 0, completed: 0, failed: 0 }
    for (const j of this.candidates) c[group(j.status)]++
    return c
  })

  matches = $derived.by(() => {
    const f = this.filter
    return this.candidates.filter(j => f.kind === 'all' ||
      (f.kind === 'batch' ? j.batchId === f.id : f.kind === 'category' ? j.category === f.category : group(j.status) === f.status))
  })

  rows = $derived.by((): (Row & {heading?:string})[] => {
    const batchView = this.order.key === 'queue' && !this.order.grouped &&
      this.filter.kind !== 'status' && !this.search.trim() && this.category === 'All'
    const rows: (Row & {heading?:string})[] = []
    const seen = new Map<string, Job[]>()
    for (const section of arrange([...this.matches], this.order, this.midnight)) {
      for (const j of section.items) {
        if (batchView && j.batchId && this.batches[j.batchId]) {
          let list = seen.get(j.batchId)
          if (!list) {
            list = []
            seen.set(j.batchId, list)
            rows.push({ type: 'batch', batch: this.batches[j.batchId], jobs: list })
          }
          list.push(j)
        } else rows.push({ type:'job', job:j, heading: section.items[0] === j ? section.title : '' })
      }
    }
    return rows
  })

  /** Flat list of job ids in display order (for keyboard/shift selection). */
  visibleIds = $derived(
    this.rows.flatMap((r) => (r.type === 'job' ? [r.job.id] : this.collapsed.has(r.batch.id) ? [] : r.jobs.map((j) => j.id))),
  )

  // ---------- lifecycle ----------
  /** Replaces all state with a fresh snapshot from the engine. */
  async resync(signal: AbortSignal) {
    const st = await api.getState(signal)
    signal.throwIfAborted()
    if (!Array.isArray(st?.jobs) || !Array.isArray(st.batches) || !st.settings) {
      throw new SyntaxError('Incomplete snapshot')
    }
    const jobs: Record<string, Job> = {}
    for (const j of st.jobs) {
      if (!j?.id) throw new SyntaxError('Invalid download')
      jobs[j.id] = j
    }
    const batches: Record<string, Batch> = {}
    for (const b of st.batches) {
      if (!b?.id) throw new SyntaxError('Invalid batch')
      batches[b.id] = b
    }
    this.jobs = jobs
    if (this.detailsId && !jobs[this.detailsId]) this.detailsId = null
    if (this.actionId && !jobs[this.actionId]) this.actionId = null
    if (this.editId && !jobs[this.editId]) this.editId = null
    if (this.categorySheet?.jobId && !jobs[this.categorySheet.jobId]) this.categorySheet = null
    this.pruneAssignments()
    for (const id of this.selected) if (!jobs[id]) this.selected.delete(id)
    this.batches = batches
    this.settings = st.settings
    if (!display.theme) this.setDisplay({ theme: st.settings.theme ?? 'system' })
    this.speed = {}
    this.conns = {}
    this.paths = {}
    this.loaded = true
  }

  async init() {
    window.addEventListener('displaySaveFailed', () => this.toast('error','Could not save display preferences.'))
    this.order = readOrder(api.libraryOrder)
    window.addEventListener('categoriesSaved', event => {
      if (!(event as CustomEvent<boolean>).detail) {
        this.toast('error','Android could not save category changes.')
        return
      }
      try { localStorage.removeItem(preferenceKey) } catch { /* Legacy storage unavailable. */ }
    })
    // Never resurrect deleted categories from stale origin-specific storage.
    if (api.categories !== undefined) this.preferences = loadCategories(api.categories)
    else {
      let legacy: string | null = null
      try { legacy = localStorage.getItem(preferenceKey) } catch { /* No accessible legacy data. */ }
      if (legacy) {
        this.preferences = loadCategories(legacy)
        this.saveCategories(this.preferences)
      }
    }
    api.on('connection:lost', (reason:string) => {
      this.online = false
      this.history = []
      this.lastIssue = reason
      this.waitForRecovery()
    })
    api.on('connection:restored', () => {
      clearTimeout(this.failureTimer)
      this.failureTimer = undefined
      this.syncFailed = false
      this.lastSync = Date.now()
      this.online = true
      this.refreshLinks()
      if (!this.app) api.appInfo().then(info=>this.app=info).catch(()=>this.lastIssue='Version lookup failed')
    })

    api.on('job', (j: Job) => {
      this.jobs[j.id] = j
      if (j.status !== 'downloading' && j.status !== 'probing') {
        delete this.speed[j.id]
        delete this.conns[j.id]
        delete this.paths[j.id]
        if (!Object.keys(this.speed).length) this.sample()
      }
    })
    api.on('progress', (list: Progress[]) => {
      const live = new Set<string>()
      for (const p of list) {
        const j = this.jobs[p.id]
        if (!j) throw new Error('Download missing from snapshot') // Reconnect and fetch the complete job.
        j.elapsedSeconds = p.elapsedSeconds
        if (p.status !== 'downloading') continue
        live.add(p.id)
        j.status = p.status
        j.downloaded = p.downloaded
        if (p.size > 0) j.size = p.size
        j.segments = p.segments
        this.speed[p.id] = p.speed
        this.conns[p.id] = p.conns
        if (p.paths?.length) this.paths[p.id] = p.paths
        else delete this.paths[p.id]
      }
      for (const k of Object.keys(this.speed)) if (!live.has(k)) delete this.speed[k]
      for (const k of Object.keys(this.paths)) if (!live.has(k)) delete this.paths[k]
      for (const k of Object.keys(this.conns)) if (!live.has(k)) delete this.conns[k]
      this.sample()
    })
    api.on('removal:failed', (count: number) => this.toast('error', 'Could not delete ' + count + ' local file(s) after removing downloads.'))
    api.on('jobs:removed', (ids: string[]) => {
      for (const i of ids) {
        delete this.jobs[i]
        delete this.speed[i]
        delete this.paths[i]
        delete this.conns[i]
        this.selected.delete(i)
        if (this.categorySheet?.jobId === i) this.categorySheet = null
        if (this.editId === i) this.editId = null
        if (this.actionId === i) this.actionId = null
        if (this.detailsId === i) this.detailsId = null
      }
      this.sample()
      this.pruneAssignments()
    })
    api.on('batch', (b: Batch) => (this.batches[b.id] = b))
    api.on('batch:removed', (bid: string) => {
      delete this.batches[bid]
      if (this.filter.kind === 'batch' && this.filter.id === bid) this.filter = { kind: 'all' }
    })
    api.on('settings', (s: Settings) => {
      this.settings = s
      this.refreshLinks()
    })
    api.on('links', () => this.refreshLinks())
    api.on('job:done', (j: Job) => {
      const b = j.batchId ? this.batchStats[j.batchId] : null
      if (b && b.completed + b.failed === b.total) {
        const bn = this.batches[j.batchId!]?.name ?? 'Batch'
        this.toast(b.failed ? 'info' : 'success', `${bn} finished`, `${b.completed} of ${b.total} files${b.failed ? ` · ${b.failed} failed` : ''}`)
      } else if (!j.batchId) {
        this.toast('success', 'Download complete', j.filename, { label: 'Open', key:j.id, run: () => api.openFile(j.id) })
      }
    })
    const openUrls = (urls: string[]) => {
      if (!urls?.length) return
      if (urls.length === 1) this.addOpen = { url: urls[0] }
      else this.batchOpen = { text: urls.join('\n') }
    }
    api.on('external:urls', openUrls)
    api.startEvents((signal) => this.resync(signal))
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible') api.reconnectEvents()
    })
    api.pendingURLs().then(openUrls).catch(() => {
      this.lastIssue = 'Shared link lookup failed'
      this.toast('error', 'Could not receive shared links')
    })
  }

  async refreshLinks() {
    const request = ++this.linkRequest
    const status = await api.networkStatus().catch(() => {
      if (request !== this.linkRequest) return
      this.lastIssue = 'Network status lookup failed'
      if (this.online) this.toast('error', 'Could not refresh network connections')
    })
    if (status && request === this.linkRequest) {
      this.links = status.links
      this.cellular = status.cellular
    }
  }

  // ---------- actions ----------
  toast(kind: Toast['kind'], title: string, body?: string, action?: Toast['action']) {
    if (this.toasts.some(t => t.kind === kind && t.title === title && t.body === body &&
      t.action?.key === action?.key && t.action?.label === action?.label)) return
    const t: Toast = { id: ++this.toastSeq, kind, title, body, action }
    // Keep the visible notice stable. Prioritise errors over queued confirmations.
    const [current, ...waiting] = this.toasts
    if (!current) this.toasts = [t]
    else {
      if (kind === 'error') waiting.splice(waiting.filter(w => w.kind === 'error').length, 0, t)
      else waiting.push(t)
      this.toasts = [current, ...waiting.slice(0, 3)]
    }
  }
  dismiss(id: number) {
    this.toasts = this.toasts.filter((t) => t.id !== id)
  }

  async run<T>(p: Promise<T>, err = 'Something went wrong'): Promise<T | undefined> {
    try {
      return await p
    } catch (e) {
      this.toast('error', err, String((e as Error)?.message ?? e))
    }
  }

  targetIds(id?: string): string[] {
    if (id && !this.selected.has(id)) return [id]
    return [...this.selected]
  }

  pause(ids: string[]) {
    return this.run(api.pause(ids))
  }
  resume(ids: string[]) {
    const allowHttp = ids.some(id => /^(?:http|ftp):\/\//i.test(this.jobs[id]?.url ?? '') && !this.jobs[id]?.allowHttp)
    if (allowHttp && !window.confirm('Resume over unencrypted HTTP or FTP? The link and download may be read or modified in transit.')) return
    return this.run(api.resume(ids, allowHttp).then(() => {
      if (this.filter.kind === 'status' && ['paused', 'failed', 'queued'].includes(this.filter.status)) {
        this.filter = { kind: 'all' }
      }
    }))
  }
  toggle(j: Job) {
    return isRunning(j.status) || j.status === 'queued' ? this.pause([j.id]) : this.resume([j.id])
  }
  pauseAll() {
    return this.pause(this.ordered.filter((j) => isRunning(j.status) || j.status === 'queued').map((j) => j.id))
  }
  resumeAll() {
    return this.resume(this.ordered.filter((j) => j.status === 'paused').map((j) => j.id))
  }
  askRemove(ids: string[]) {
    if (!ids.length) return
    const label = ids.length === 1 ? (this.jobs[ids[0]]?.filename ?? '1 download') : `${ids.length} downloads`
    this.confirmRemove = { ids, label }
  }
  async remove(ids: string[], deleteFiles: boolean) {
    await this.bulk('remove', ids, deleteFiles)
  }
  batchJobIds(bid: string) {
    return this.ordered.filter((j) => j.batchId === bid).map((j) => j.id)
  }

  select(id: string, e?: MouseEvent | KeyboardEvent) {
    if (e && (e.ctrlKey || e.metaKey)) {
      if (this.selected.has(id)) this.selected.delete(id)
      else this.selected.add(id)
      return
    }
    if (e?.shiftKey && this.selected.size) {
      const ids = this.visibleIds
      const last = [...this.selected].pop()!
      const a = ids.indexOf(last)
      const b = ids.indexOf(id)
      if (a >= 0 && b >= 0) {
        for (let i = Math.min(a, b); i <= Math.max(a, b); i++) this.selected.add(ids[i])
        return
      }
    }
    this.selected.clear()
    this.selected.add(id)
  }
}

export function group(s: Status): 'active' | 'queued' | 'paused' | 'completed' | 'failed' {
  if (s === 'downloading' || s === 'probing') return 'active'
  return s
}

export function isRunning(s: Status) {
  return s === 'downloading' || s === 'probing'
}

export const store = new AppStore()
