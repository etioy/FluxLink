import type { CellularObservation, NetLink } from './types'

export function observedStatus(link: NetLink): string {
  switch (link.state) {
    case 'connected': return 'Connected'
    case 'requested': return 'Requested · Android validation pending'
    case 'connecting': return 'Connecting'
    case 'available': return 'Available · validating'
    case 'policy-blocked': return 'Policy blocked'
    case 'unavailable': return 'Temporarily unavailable'
    default: return 'Status unknown'
  }
}

export const cellularStatus: Record<CellularObservation, string> = {
  standby: 'Standby · mobile data on',
  connecting: 'Connecting',
  disconnected: 'Disconnected · mobile data off',
  'policy-blocked': 'Policy blocked',
  unknown: 'Availability unknown',
}

export function routeStatus(link: NetLink, rate: number, conns: number): string {
  if (rate > 0) return 'Transferring'
  if (link.policyBlocked) return 'Policy blocked'
  if (conns > 0) return 'Connected · waiting for data'
  return link.enabled ? 'Eligible for downloads' : 'Inactive for downloads'
}
