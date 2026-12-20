import { api, type Inspection } from './api'
import { store } from './store.svelte'
import { splitName } from './batchutil'
import { suggested, subfolder } from './categories'
import type { AddRequest, Job } from './types'

type Choice = 'cancel' | 'copy' | 'replace' | 'open' | 'resume'
interface Conflict {
  name: string
  size?: number
  file: Inspection
  job?: Job
  sameUrl: boolean
  resumable: boolean
  reserved: boolean
  choose: (choice: Choice) => void
}

export const duplicate = $state<{ current: Conflict | null }>({ current: null })
let checking = false

// Hold the guard through submission. Abandon a late response if Back, a new
// share or a dialog dismissal changed the initiating form.
export async function checked<T>(items: (AddRequest & {chosenCategory?:string})[], submit: (items: AddRequest[]) => Promise<T>, editing?: string) {
  if (checking) return
  checking = true
  const form = store.addOpen ?? store.batchOpen
  const active = () => editing ? store.editId === editing : form && form === (store.addOpen ?? store.batchOpen)
  try {
    const [targets, snapshot] = await Promise.all([api.resolveTargets(items), api.getState()])
    if (targets.length !== items.length) throw Error('Unable to resolve file names.')
    const jobs = snapshot.jobs.filter(job => job.id !== editing)
    const reserved = new Set(jobs.filter(j => j.status !== 'completed').map(j => j.filename.toLowerCase()))
    const accepted: AddRequest[] = []
    const urls = new Set<string>()
    let parent = ''
    for (const [index, target] of targets.entries()) {
      if (!active()) return
      const {chosenCategory,...item} = items[index]
      let name = target.filename
      const key = name.toLowerCase()
      const same = jobs.filter(j => j.url === target.url || j.finalUrl === target.url)
      const sameJob = same.find(j => j.status !== 'completed')
      const job = sameJob ??
        jobs.find(j => j.status !== 'completed' && j.filename.toLowerCase() === key) ?? same[0]
      const busy = reserved.has(key)
      const category = chosenCategory || (editing && store.categoryIndex.byId.get(editing)) || suggested(store.preferences,name)
      const leaf = subfolder(store.preferences,category)
      let file = await api.inspectFile(name,undefined,leaf)
      if (!active()) return
      const folder = file.folder
      parent ||= file.base ?? folder
      if ((file.base ?? folder) !== parent) throw Error('Download folder changed. Try again.')
      let proof = folder
      if (file.match || job || busy || urls.has(target.url)) {
        const choice = await new Promise<Choice>(resolve => {
          duplicate.current = {
            name, file, job, size: item.size, reserved: busy,
            sameUrl: job ? same.includes(job) : urls.has(target.url),
            resumable: !editing && !!sameJob?.resumable && (sameJob.status === 'paused' || sameJob.status === 'failed') &&
              !(sameJob.size > 0 && item.size && item.size > 0 && sameJob.size !== item.size),
            choose: value => { duplicate.current = null; resolve(value) },
          }
        })
        if (!active() || choice === 'cancel') return
        if (choice === 'open') {
          await api.inspectFile(name, file.match, leaf)
          return
        }
        if (choice === 'resume' && job) {
          await store.resume([job.id])
          if (items.length === 1) {
            if (store.addOpen === form) store.addOpen = null
            if (store.batchOpen === form) store.batchOpen = null
          }
          continue
        }
        if (choice === 'replace') {
          if (busy || !file.replaceable || !file.match || file.pending) throw Error('Cannot safely replace this file.')
          proof += ':' + file.match
        } else {
          const [base, ext] = splitName(name)
          for (let n = 1; ; n++) {
            if (n > 999 || !active()) throw Error('No free filename available.')
            name = base + ' (' + n + ')' + (ext ? '.' + ext : '')
            if (reserved.has(name.toLowerCase())) continue
            file = await api.inspectFile(name,undefined,leaf)
            if (file.folder !== folder) throw Error('Download folder changed. Try again.')
            if (!file.match) break
          }
        }
      }
      reserved.add(name.toLowerCase())
      urls.add(target.url)
      accepted.push({ ...item, filename: name, destinationProof: proof })
    }
    if (active() && accepted.length) return await submit(accepted)
  } finally {
    checking = false
  }
}
