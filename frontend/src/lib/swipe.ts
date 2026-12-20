// One active gesture across standalone and batched downloads.
let active: { node: HTMLElement; close: () => void } | undefined

function outside(event: PointerEvent) {
  if (event.isPrimary && active && !active.node.contains(event.target as Node)) closeSwipe()
}

export function closeSwipe(node?: HTMLElement) {
  if (!active || (node && active.node !== node)) return false
  const { close } = active
  active = undefined
  document.removeEventListener('pointerdown', outside, true)
  close()
  return true
}

export function beginSwipe(node: HTMLElement, close: () => void) {
  if (active?.node === node) return
  closeSwipe()
  active = { node, close }
  document.addEventListener('pointerdown', outside, true)
}

// One-time fallback for builds before the native display preferences entry.
const key = 'fluxlink_swipe_v1'
export function readSwipe() {
  try {
    const saved = document.cookie.split('; ').find(c => c.startsWith(key + '='))
    if (saved) return saved === key + '=1'
  } catch { /* Cookies unavailable. */ }
  try { return localStorage.getItem(key) !== '0' } catch { return true }
}
