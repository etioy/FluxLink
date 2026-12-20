// Observe only while a notice is queued. Geometry stays outside the page's layout.
export function positionSnackbar(host: HTMLElement, visibility: (visible: boolean) => void) {
  const root = host.closest('.workspace')!
  const viewport = window.visualViewport
  const gap = 12
  let frame = 0
  let visible = false
  let obstacles: HTMLElement[] = []

  function place() {
    frame = 0
    const bounds = host.getBoundingClientRect()
    const top = Math.max(bounds.top, viewport?.offsetTop ?? 0)
    let bottom = Math.min(bounds.bottom, viewport ? viewport.offsetTop + viewport.height : innerHeight)
    const brand = root.querySelector('.flux-brand')!
    const ceiling = Math.max(top, brand.getBoundingClientRect().bottom) + gap
    const bars: [number,number][] = []
    for (const el of obstacles) {
      if (el.matches('.flux-sheet,.dock')) {
        // Target layout coordinates ignore the entrance transform and drag offset.
        bottom = Math.min(bottom, el.offsetTop)
      } else if (el.matches('.flux-nav,.dial .trigger,.expanded #download-actions')) {
        bottom = Math.min(bottom, el.getBoundingClientRect().top)
      } else {
        // Disabled background toolbars must not starve errors from the active form.
        if (el.closest('[inert]') && !el.matches('.file-actions')) continue
        if (el.checkVisibility && !el.checkVisibility({contentVisibilityAuto:true})) continue
        const r = el.getBoundingClientRect()
        if (r.bottom > ceiling && r.top < bottom && r.height) bars.push([r.top,r.bottom])
      }
    }
    // Prefer the lowest free interval. A tall message may scroll within it.
    const desired = Math.min(116, Math.max(50,(host.querySelector('.message')?.scrollHeight ?? 0) + 2))
    let best = 0, anchor = bottom
    for (const [start,end] of bars.sort((a,b) => b[1]-a[1]).concat([[ceiling,ceiling]])) {
      const room = Math.floor(bottom - gap - Math.max(ceiling,end + 5))
      if (room > best) { best = room; anchor = bottom }
      if (best >= desired) break
      bottom = Math.min(bottom,start)
    }
    const fits = best >= 50
    if (fits) {
      host.style.paddingBottom = Math.ceil(bounds.bottom - anchor + gap) + 'px'
      host.style.setProperty('--room', best + 'px')
    }
    if (fits !== visible) {
      visible = fits
      host.inert = !fits
      host.classList.toggle('placed', fits)
      visibility(fits)
    }
  }

  function schedule() {
    if (!frame) frame = requestAnimationFrame(place)
  }
  const resize = new ResizeObserver(schedule)
  const selector = [
    '.flux-brand','.flux-nav','.toolbar-slot','.organize','.dial .trigger','.expanded #download-actions',
    '.flux-sheet','.dock','.file-actions','.rail','.item.selecting','.file-top > .icon-btn',
    '.screen-stack button','.screen-stack label','.screen-stack input','.screen-stack h2',
  ].join(',')
  function refresh() {
    resize.disconnect()
    obstacles = Array.from(root.querySelectorAll<HTMLElement>(selector))
    for (const el of obstacles) if (!el.closest('.entry.lazy')) resize.observe(el)
    resize.observe(host)
    schedule()
  }
  const changes = new MutationObserver(records => {
    for (const record of records) {
      if (host.contains(record.target)) continue
      if (record.type === 'attributes') {
        if (!(record.target as Element).matches('.dial,.item,.flux-main,.layer')) continue
      } else if (![...record.addedNodes,...record.removedNodes].some(n => n instanceof Element &&
        (n.matches(selector) || n.querySelector(selector)))) continue
      refresh()
      break
    }
  })
  changes.observe(root,{subtree:true,childList:true,attributes:true,attributeFilter:['class','inert']})
  root.addEventListener('scroll',schedule,true)
  viewport?.addEventListener('resize',schedule)
  viewport?.addEventListener('scroll',schedule)
  refresh()
  return { destroy() {
    changes.disconnect()
    resize.disconnect()
    cancelAnimationFrame(frame)
    root.removeEventListener('scroll',schedule,true)
    viewport?.removeEventListener('resize',schedule)
    viewport?.removeEventListener('scroll',schedule)
    visibility(false)
  }}
}
