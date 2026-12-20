// Mirrors internal/core types (JSON field names).
export type Status = 'queued' | 'probing' | 'downloading' | 'paused' | 'completed' | 'failed'

export interface Segment {
  start: number
  end: number
  done: number
  /** Route (network link) this segment uses when downloading over several. */
  path?: string
}

export interface Job {
  elapsedSeconds?: number
  allowHttp?: boolean
  id: string
  batchId?: string
  url: string
  finalUrl?: string
  filename: string
  dir: string
  category: string
  size: number
  downloaded: number
  status: Status
  error?: string
  resumable: boolean
  singleConn?: boolean
  probed: boolean
  etag?: string
  lastModified?: string
  contentType?: string
  connections: number
  segments: Segment[] | null
  position: number
  retries: number
  createdAt: number
  completedAt?: number
}

export interface Batch {
  id: string
  name: string
  dir: string
  maxParallel: number
  sequential: boolean
  createdAt: number
}

export interface Settings {
  downloadDir: string
  maxActive: number
  defaultConnections: number
  speedLimit: number
  maxRetries: number
  perHostLimit: number
  globalConnectionLimit: number
  userAgent: string
  theme: 'system' | 'dark' | 'light'
  categorizeByType: boolean
  multiLink: boolean
  links: string[] | null
  cellularConsent: boolean
}

export interface AppInfo {
  version: string
  os: string
  arch: string
  repoUrl: string
}

export type LinkKind = 'ethernet' | 'wifi' | 'cellular' | 'usb' | 'vpn' | 'other'

export interface NetLink {
  id: string
  name: string
  label: string
  kind: LinkKind
  addrs: string[] | null
  dnsServers?: string[] | null
  enabled: boolean
  policyBlocked: boolean
  state?: 'connecting' | 'available' | 'requested' | 'connected' | 'unavailable' | 'policy-blocked'
}

export type CellularObservation = 'unknown' | 'standby' | 'connecting' | 'disconnected' | 'policy-blocked'
export interface NetworkStatus {
  links: NetLink[]
  cellular: CellularObservation
}

export interface PathStat {
  generation?: number
  workers: number
  established: number
  id: string
  label: string
  kind: string
  speed: number
  conns: number
  bytes: number
}

export interface Progress {
  elapsedSeconds?: number
  id: string
  status: Status
  downloaded: number
  size: number
  speed: number
  segments: Segment[] | null
  conns: number
  paths?: PathStat[] | null
}

export interface ProbeResult {
  url: string
  finalUrl: string
  filename: string
  size: number
  resumable: boolean
  etag?: string
  contentType?: string
  category: string
  error?: string
}

export interface AddRequest {
  destinationProof?: string
  allowHttp?: boolean
  url: string
  filename?: string
  dir?: string
  connections?: number
  headers?: Record<string, string>
  paused?: boolean
  size?: number
}

export interface BatchRequest {
  name: string
  dir?: string
  maxParallel: number
  sequential: boolean
  connections: number
  paused: boolean
  items: AddRequest[]
}

export interface ImportItem {
  url: string
  filename?: string
  dir?: string
}

export interface State {
  jobs: Job[]
  batches: Batch[]
  settings: Settings
}
