import { categories, category } from './library'
import type { Job } from './types'
import type { IconName } from './icons'

export const preferenceKey = 'fluxlink.categories.v1'
export const categoryLimit = 4
export type Preferences = {
  names: string[]; assigned: Map<string,string>
  automatic:boolean; subfolders:boolean
  rules:Map<string,string>; folders:Map<string,string>
}

export function extensions(text:string) {
  return [...new Set(text.toLowerCase().split(/[\s,]+/).filter(Boolean).map(v=>v.replace(/^\./,'')))]
}
export function validFolder(value:string) {
  return !!value && value.trim()===value && value.length<=64 && !/^[.]|[.]$|[\\/:*?"<>|\x00-\x1f\x7f-\x9f]|^(con|aux|prn|nul|com[1-9]|lpt[1-9])(\.|$)/i.test(value)
}
export function suggested(p:Preferences, filename:string, contentType?:string, fallback='other') {
  if (!p.automatic) return 'Other'
  const ext = /\.([a-z0-9]+)$/i.exec(filename)?.[1].toLowerCase()
  if (ext) for (const name of p.names) {
    if (p.rules.get(name)?.split(',').includes(ext)) return name
  }
  return category({filename,contentType,category:fallback})
}
export function subfolder(p:Preferences, name:string) {
  return p.subfolders ? p.folders.get(name) ?? (validFolder(name) ? name : 'Other') : ''
}
export function destination(parent:string, folder:string) {
  return folder ? parent+' / '+folder : parent
}
const icons = new Map<string,IconName>([
  ['All','inbox'], ['Videos','film'], ['Audio','music'], ['Documents','fileText'],
  ['Archives','archive'], ['Apps','package'], ['Other','file'],
])
export const iconFor = (name: string) => icons.get(name) ?? 'folder'
export const labelFor = (name: string) => name === 'All' ? 'All Downloads' : name

export function validName(name: string, names: string[]) {
  return !!name && name.length <= 64 && !/[\x00-\x1f\x7f]/.test(name) &&
    ![...categories,'All Downloads','Automatic',...names].some(n => n.toLowerCase() === name.toLowerCase())
}

// Only validated leaf names. Never store URIs, URLs or credentials.
export function loadCategories(value: string): Preferences {
  const names: string[] = []
  const assigned = new Map<string,string>()
  const prefs:Preferences = {names,assigned,automatic:true,subfolders:false,rules:new Map(),folders:new Map()}
  try {
    const saved = JSON.parse(value)
    if (Array.isArray(saved?.names)) for (const n of saved.names) {
      if (typeof n === 'string' && n.trim() === n && validName(n,names)) names.push(n)
    }
    const allowed = new Set([...categories.slice(1), ...names])
    prefs.automatic = saved?.automatic !== false
    prefs.subfolders = saved?.subfolders === true
    for (const key of ['rules','folders'] as const) {
      if (!Array.isArray(saved?.[key])) continue
      for (const pair of saved[key]) {
        if (!Array.isArray(pair) || !allowed.has(pair[0]) || typeof pair[1] !== 'string') continue
        if (key === 'rules' ? names.includes(pair[0]) && /^[a-z0-9]{1,16}(,[a-z0-9]{1,16})*$/.test(pair[1]) : validFolder(pair[1]))
          prefs[key].set(pair[0],pair[1])
      }
    }
    if (Array.isArray(saved?.assigned)) for (const pair of saved.assigned) {
      if (Array.isArray(pair) && typeof pair[0] === 'string' && allowed.has(pair[1])) assigned.set(pair[0],pair[1])
    }
  } catch { /* Storage unavailable or obsolete preferences. */ }
  return prefs
}

export function categoryIndex(jobs: Job[], prefs: Preferences) {
  const counts = new Map<string,number>()
  const byId = new Map<string,string>()
  for (const n of [...categories,...prefs.names]) counts.set(n,0)
  for (const job of jobs) {
    if (byId.has(job.id)) continue
    const name = prefs.assigned.get(job.id) ?? suggested(prefs,job.filename,job.contentType,job.category)
    byId.set(job.id,name)
    counts.set(name,(counts.get(name) ?? 0)+1)
  }
  counts.set('All',byId.size)
  return { counts, byId }
}
