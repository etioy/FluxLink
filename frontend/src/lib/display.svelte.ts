import { readSwipe } from './swipe'

export const themes = ['system','light','dark','amoled'] as const
export const accents = ['purple','blue','green','teal','orange','pink','red'] as const
export const layouts = ['Compact','Comfortable','Detailed'] as const
export const units = ['MB/s','MiB/s','Mbps'] as const
export const screens = ['Downloads','Dashboard'] as const
export const fields = {
  icons:'File-type icons', networks:'Individual network speeds', shares:'Network contribution',
  eta:'Time remaining', sizes:'File sizes', connections:'Active connections',
}
export type Layout = typeof layouts[number]
export type Display = {
  theme?: typeof themes[number]
  accent: typeof accents[number]
  layout: Layout
  unit: typeof units[number]
  start: typeof screens[number]
  animations: boolean
  swipe: boolean
} & Partial<Record<keyof typeof fields,boolean>>

export const display = $state<Display>({
  accent:'purple', layout:'Comfortable', unit:'MB/s', start:'Downloads', animations:true, swipe:readSwipe(),
})

export function restoreDisplay(raw?: string) {
  if (!raw) return
  try {
    const saved = JSON.parse(raw)
    if (!saved || typeof saved !== 'object') return
    for (const [key, choices] of Object.entries({theme:themes,accent:accents,layout:layouts,unit:units,start:screens})) {
      if ((choices as readonly string[]).includes(saved[key])) Object.assign(display,{[key]:saved[key]})
    }
    for (const key of ['animations','swipe',...Object.keys(fields)]) {
      if (typeof saved[key] === 'boolean') Object.assign(display,{[key]:saved[key]})
    }
  } catch { /* Keep defaults and legacy values if the preference is unreadable. */ }
}

export function shown(key: keyof typeof fields, mode = display.layout) {
  return display[key] ?? (key === 'icons' || key === 'sizes' || key === 'eta' || mode === 'Detailed')
}

const motion = matchMedia('(prefers-reduced-motion: reduce)')
export function reducedMotion() { return !display.animations || motion.matches }
