import type { Job } from './types'

export const categories = ['All','Videos','Audio','Documents','Archives','Apps','Other'] as const
export type Category = typeof categories[number]
export const sorts = {
  queue: 'Queue order', name: 'Filename', size: 'File size', added: 'Date added',
  completed: 'Completion date', progress: 'Progress', status: 'Status',
}
export type Order = { key: keyof typeof sorts; descending: boolean; grouped: boolean }

export function readOrder(value: string): Order {
  const [key, direction, group] = value.split(':')
  return { key: Object.prototype.hasOwnProperty.call(sorts, key) ? key as Order['key'] : 'queue',
    descending: direction === 'desc', grouped: group === 'day' }
}

const byType: Record<string, Category> = {
  video: 'Videos', music: 'Audio', documents: 'Documents', archives: 'Archives', programs: 'Apps',
}
export function category(j: Pick<Job,'filename'|'contentType'|'category'>): Category {
  const mime = j.contentType?.split(';')[0].trim().toLowerCase() ?? ''
  if (/\.(apk|apks|xapk|apkm|aab)$/i.test(j.filename)) return 'Apps'
  if (mime.startsWith('video/')) return 'Videos'
  if (mime.startsWith('audio/')) return 'Audio'
  if (mime === 'application/vnd.android.package-archive') return 'Apps'
  if (/^(text\/|application\/(pdf|msword|rtf|epub\+zip|vnd\.(openxmlformats|ms-|oasis)))/.test(mime)) return 'Documents'
  if (/^application\/(zip|gzip|x-7z-compressed|x-tar|vnd\.rar|x-rar-compressed|zstd)$/.test(mime)) return 'Archives'
  if (/\.(mp3|flac|ogg|opus|wav|m4a|aac|wma|m4b|oga|alac|aiff|amr)$/i.test(j.filename)) return 'Audio'
  if (/\.(mp4|mkv|webm|avi|mov|m4v|flv|wmv|ts|m2ts|ogv|3gp|m2v)$/i.test(j.filename)) return 'Videos'
  if (/\.(pdf|docx?|xlsx?|pptx?|epub|txt|md|csv|rtf|od[tps]|mobi|azw3)$/i.test(j.filename)) return 'Documents'
  if (/\.(zip|rar|7z|tar|gz|xz|zst|bz2|tgz|txz|iso|img|dmg)$/i.test(j.filename)) return 'Archives'
  if (j.category === 'programs' && /\.bin$/i.test(j.filename)) return 'Other'
  return byType[j.category] ?? 'Other'
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })
function metric(j: Job, key: Order['key']) {
  switch (key) {
    case 'size': return j.size > 0 ? j.size : undefined
    case 'added': return j.createdAt > 0 ? j.createdAt : undefined
    case 'completed': return j.completedAt && j.completedAt > 0 ? j.completedAt : undefined
    case 'progress': return j.status === 'completed' ? 1 : j.size > 0 ? j.downloaded / j.size : undefined
    default: return j.position
  }
}

// The caller supplies a filtered copy, never the manager's queue.
export function arrange(items: Job[], order: Order, midnight: number) {
  const {key, descending, grouped} = order
  const sign = descending ? -1 : 1
  if (key === 'queue') {
    if (descending) items.reverse()
  } else if (key === 'name' || key === 'status') {
    const prop = key === 'name' ? 'filename' : 'status'
    items.sort((a,b) => sign * collator.compare(a[prop], b[prop]))
  } else {
    const values = new Map(items.map(j => [j, metric(j, key)]))
    items.sort((a,b) => {
      const x = values.get(a), y = values.get(b)
      if (x == null || y == null) return Number(x == null) - Number(y == null)
      return sign * (x-y)
    })
  }
  if (!grouped) return [{title:'', items}]
  const yesterday = new Date(midnight)
  yesterday.setDate(yesterday.getDate()-1)
  const sections = ['Today','Yesterday','Older','Date unavailable'].map(title => ({title, items: [] as Job[]}))
  for (const j of items) {
    const i = !j.createdAt || j.createdAt < 0 ? 3 : j.createdAt >= midnight ? 0 : j.createdAt >= +yesterday ? 1 : 2
    sections[i].items.push(j)
  }
  return sections.filter(s => s.items.length)
}
