// Run after vite build with CHROME_PATH pointing to a local Chromium browser.
import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { readFile, writeFile, mkdir, mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { execFile, spawn } from 'node:child_process'
import { once } from 'node:events'
import { promisify } from 'node:util'

async function scenario() {
  const preview = new URLSearchParams(location.search)
  window.addEventListener('error', e => { document.body.dataset.jsError = e.message })
  const job = { id: 'a', filename: 'sample.bin', url: 'https://example.com/sample.bin',
    category: 'other', status: 'queued', downloaded: 0, size: 100, segments: [], position: 1 }
  let jobs = JSON.parse(sessionStorage.jobs || '[]')
  const settings = { theme: preview.get('theme') || 'light', links: [], defaultConnections: 4,
    maxActive: 3, globalConnectionLimit: 32, perHostLimit: 16, maxRetries: 6,
    speedLimit: 0, multiLink: true, cellularConsent: true, allowVpn: false }
  if (preview.has('active')) {
    jobs = [{ ...job, filename: 'sample-file-1.zip', status: 'downloading', size: 263821722,
      downloaded: 16462643, dir: '/Download/FluxLink', connections: 16,
      resumable: true, probed: true, createdAt: Date.now() }]
  }
  const detailTest = ['Details','Expanded','Finished','Stopped','Retry'].includes(preview.get('screen'))
  if (detailTest) {
    const state = {Finished:'completed',Stopped:'paused',Retry:'failed'}[preview.get('screen')]
    jobs[0] = {...jobs[0], filename:preview.get('screen') === 'Expanded' ? 'verylong'.repeat(25)+'.zip' : 'sample-file-1.zip',
      url:'https://user:secret@example.com/secret-path?token=secret-key', finalUrl:'https://cdn.example.com/secret-value',
      createdAt:Date.now()-60000, probed:true, resumable:true, connections:16,
      segments:[{start:0,end:99999999,done:10000000},{start:100000000,end:263821721,done:6462643}],
      ...(state ? {status:state} : {}),
      ...(state === 'completed' ? {id:'1234567890abcdef'} : {}),
      ...(state === 'completed' ? {completedAt:Date.now(),downloaded:jobs[0].size,segments:[]} : {})}
  }
  if (preview.get('screen') === 'ResumeExisting') jobs = [{ ...job, status:'paused', downloaded:45, resumable:true }]
  const managing = ['Selection','Editing','Removal','Bulk','Swipe','SwipeOff'].includes(preview.get('screen'))
  if (managing) jobs = [
    {...job, filename:'long'.repeat(50)+'.bin', status:'paused', downloaded:45, resumable:true},
    {...job, id:'b', filename:'second.bin', url:'https://example.com/b', position:2},
    {...job, id:'c', filename:'third.bin', url:'https://example.com/c', status:'completed', downloaded:100, position:3}
  ]
  if (preview.get('screen') === 'CategoryScroll') {
    sessionStorage.removeItem('mockCategories')
    localStorage.setItem('fluxlink.categories.v1',JSON.stringify({names:Array.from({length:50},(_,i) => 'Folder '+i),assigned:[]}))
  }
  if (preview.get('screen') === 'CategoryReload') localStorage.removeItem('fluxlink.categories.v1')
  const library = ['Library','Order','Many','Categories','Custom','CategoryReload','CategoryScroll'].includes(preview.get('screen'))
  if (library) {
    const now = new Date().setHours(12,0,0,0)
    jobs = Array.from({length:preview.get('screen') === 'Many' ? 400 : 6}, (_,i) => ({
      ...job, id:String(i), filename:['Session 10.mkv','Session 2.bin','Session theme.mp3','Lecture.pdf','Backup.zip','App.apk'][i] || 'File '+i+'.zip',
      position:i, createdAt:now - i*86400000, contentType:i === 1 ? 'video/webm' : undefined,
      category:['video','other','music','documents','archives','programs'][i] || 'archives',
      status:['paused','paused','completed','failed','queued','downloading'][i] || 'paused',
      completedAt:i === 2 ? now : undefined, size:100+i, downloaded:i === 2 ? 102 : i
    }))
  }
  if (['Custom','CategoryReload'].includes(preview.get('screen'))) jobs[0].id = '0123456789abcdef'
  const links = preview.has('screen') ? [
    { id: 'wifi', kind: 'wifi', label: 'Wi-Fi', state: 'connected', enabled: true },
    { id: 'cell', kind: 'cellular', label: 'Mobile data', state: 'connected', enabled: true },
  ] : []
  let stream
  const setTimer = window.setTimeout.bind(window)
  // Advance the production inactivity deadline without waiting 15 seconds.
  if (!preview.has('screen')) window.setTimeout = (fn, ms, ...args) => setTimer(fn, ms === 15000 ? 1500 : ms, ...args)
  const token = 'a'.repeat(64)
  let inspectedLeaf = ''
  if (['Organise','Folders'].includes(preview.get('screen')))
    sessionStorage.mockCategories = JSON.stringify({names:['Tools','Misc'],assigned:[],rules:[['Tools','bin'],['Misc','bin']],folders:[['Tools','Packages']],subfolders:true})
  let statistics = {wifi:1048576,cellular:2097152,other:0,completed:5,average:4200000,peak:6300000,since:1700000000000}
  const prefKey = ['Swipe','SwipeOff'].includes(preview.get('screen')) ? 'gestureTest'
    : ['Display','RestoreDisplay'].includes(preview.get('screen')) ? 'displayTest' : null
  let pastes = 0, starts = 0, opened = 0, lastRequest
  const folder = 'a'.repeat(64), match = 'b'.repeat(64)
  const exits=[]
  const bootstrap = setInterval(() => {
    const channel = new MessageChannel()
    channel.port1.onmessage = ({data}) => {
      if (data.startsWith('categories:')) {
        sessionStorage.setItem('mockCategories',data.slice('categories:'.length))
        channel.port1.postMessage(JSON.stringify({categoriesSaved:true}))
        return
      }
      const request = JSON.parse(data)
      if (request.action === 'exitApp') {
        exits.push(request.value)
        if (request.value==='check' && !jobs.length) return
        channel.port1.postMessage(JSON.stringify({exitResult:request.value==='check'?'confirm':
          request.value==='background'?'background':'failed'}))
        return
      }
      if (request.action === 'watchStatistics' || request.action === 'resetStatistics') {
        if (request.action === 'resetStatistics') {
          statistics = {wifi:0,cellular:0,other:0,completed:0,peak:0,since:Date.now()}
          channel.port1.postMessage(JSON.stringify({statisticsReset:true}))
        }
        if (request.value !== false) channel.port1.postMessage(JSON.stringify({statistics}))
        return
      }
      if (request.action === 'displayPreferences') {
        if (prefKey) sessionStorage.setItem(prefKey, request.value)
        return
      }
      if (request.action === 'renameCompleted') {
        if (request.value !== jobs[0].id || request.previous !== jobs[0].filename || 'url' in request) throw Error('Wrong rename request')
        const ok = request.name === 'renamed.zip'
        if (ok) {
          jobs[0].filename = request.name
          stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({name:'job',data:jobs[0]}) + '\n\n'))
        }
        channel.port1.postMessage(JSON.stringify({renamed:request.ticket,ok,error:ok ? '' : 'Filename conflict'}))
        return
      }
      if (request.action === 'openFile' || request.action === 'shareFile' || request.action === 'showDownloads') lastRequest = request
      if (request.action === 'libraryOrder') lastRequest = request.value
      if (request.action === 'inspectFile' || request.action === 'openExisting') {
        inspectedLeaf = request.leaf
        if (request.action === 'openExisting' && request.match === match) opened++
        if (preview.get('screen') === 'Denied') {
          channel.port1.postMessage(JSON.stringify({ inspection: request.value, error:'Cannot inspect the download folder.' }))
          return
        }
        const hit = preview.get('screen') === 'Conflict' && ['sample.bin', 'sample (1).bin'].includes(request.name)
        channel.port1.postMessage(JSON.stringify({ inspection: request.value, folder,
          ...(hit ? { match, size: 300, replaceable: true } : {}) }))
        return
      }
      if (request.action !== 'pasteUrl') return
      pastes++
      channel.port1.postMessage(JSON.stringify({ pasteId: request.value, url: job.url }))
    }
    window.dispatchEvent(new MessageEvent('message', { ports: [channel.port2], data: JSON.stringify({
      kind: 'fluxlink-native', token, order:library ? 'name:asc:flat' : '', destination: 'Downloads / FluxLink',
      categories:sessionStorage.getItem('mockCategories'),
      display:preview.get('screen')==='MotionOff' ? JSON.stringify({theme:'amoled',animations:false}) :
        preview.get('screen')==='Notices' ? JSON.stringify({theme:'amoled',accent:'teal'}) : prefKey && sessionStorage.getItem(prefKey),
    }) }))
  }, 25)
  let failSnapshot = preview.get('screen') === 'Startup', snapshots = 0
  window.fetch = async (url, init) => {
    if (init?.headers?.Authorization !== 'Bearer ' + token) throw Error('Missing bearer')
    if (url === 'api/events') return new Response(new ReadableStream({
      start(c) {
        stream = c
        init.signal.addEventListener('abort', () => c.error(init.signal.reason), { once: true })
      },
    }))
    if (url === 'api/ping') {
      clearInterval(bootstrap)
      return Response.json({ kind: 'android' })
    }
    const method = url.split('/').pop()
    if (method === 'GetState') {
      snapshots++
      if (preview.get('screen')==='Reconnect' && snapshots===2)
        return Response.json({result:{jobs:[],batches:null,settings}})
      if (failSnapshot) return new Response('',{status:503})
    }
    if (method === 'AddDownload' || method === 'CreateBatch') { starts++; lastRequest = JSON.parse(init.body)[0] }
    if (method === 'EditPaused') {
      lastRequest = JSON.parse(init.body)[0]
      return Response.json({result:{restartRequired:true}})
    }
    if (method === 'ResolveTargets') return Response.json({result: JSON.parse(init.body)[0]})
    if (method === 'Probe') return Response.json({result: {...job, resumable:true}})
    if (method === 'ProbeMany') {
      const [session, urls] = JSON.parse(init.body)
      urls.forEach((url,index) => stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({
        name: 'probe:result', data:{ session,index,result:{url,size:100,filename:'sample.bin',resumable:true} }
      }) + '\n\n')))
    }
    if (method === 'Pause' || method === 'Resume') {
      const [ids] = JSON.parse(init.body)
      for (const item of jobs.filter(j => ids.includes(j.id))) {
        if (preview.get('screen') === 'Bulk' && method === 'Resume' && item.id === 'b') continue
        item.status = method === 'Pause' ? 'paused' : 'downloading'
        if (preview.get('screen') === 'Bulk' && method === 'Pause') continue // Miss the pause event.
        stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({name: 'job', data: item}) + '\n\n'))
      }
    }
    if (method === 'Remove') {
      const [ids] = JSON.parse(init.body)
      if (managing) lastRequest = JSON.parse(init.body)
      jobs = jobs.filter(j => !ids.includes(j.id))
      stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({name: 'jobs:removed', data: ids}) + '\n\n'))
    }
    if (method === 'AddDownload') jobs = [job] // Deliberately omit job SSE.
    if (method === 'UpdateSettings') Object.assign(settings, JSON.parse(init.body)[0])
    const result = { GetState: { jobs, batches: [], settings }, AddDownload: job, UpdateSettings: settings,
      PendingURLs: [], NetworkStatus: { links, cellular: 'unknown' }, AppInfo: { version: preview.has('screen') ? '1.0.0' : 'test' } }
    return Response.json({ result: result[method] })
  }
  const until = async (check) => {
    for (let i = 0; i < 300; i++) {
      if (check()) return
      await new Promise(resolve => setTimeout(resolve, 25))
    }
    throw Error('UI timeout: ' + check.toString() + ' ' + document.body.dataset.jsError)
  }
  const rows = () => document.querySelectorAll('.download-card')
  const toggle = () => document.querySelector('.dial .trigger').click()
  async function choose(label) {
    toggle()
    await until(() => document.querySelector('.dial.expanded'))
    button(label).click()
  }
  const button = label => [...document.querySelectorAll('button')].find(b => b.textContent.trim() === label)
  try {
    await until(() => document.body)
    if (preview.has('screen')) {
      if (preview.get('screen') === 'Startup') {
        for (const tab of ['Downloads','Dashboard','Network']) {
          await until(()=>button(tab))
          button(tab).click()
          await until(()=>snapshots && document.querySelector('.screen-scroll[aria-label="'+tab+'"] .placeholders'))
          if (document.querySelector('.toolbar-slot,.empty-downloads,.dial,.problem') ||
            /No downloads yet|Updating|Loading FluxLink|Reconnecting|synchronized/.test(document.body.innerText)) throw Error('Premature status')
        }
        await until(()=>button('Retry'))
        button('Settings').click()
        await until(()=>document.querySelector('[data-page^=Advanced]'))
        document.querySelector('[data-page^=Advanced]').click()
        await until(()=>document.body.innerText.includes('Download snapshot failed'))
        button('Downloads').click()
        await until(()=>document.querySelector('.problem button'))
        failSnapshot=false
        document.querySelector('.problem button').click()
        await until(()=>document.body.innerText.includes('No downloads yet') && !document.querySelector('.sync-state'))
        document.body.dataset.test='passed'
        return
      }
      if (preview.get('screen') === 'RestoreDisplay') {
        await until(()=>document.querySelector('.dashboard-screen') && document.body.innerText.includes('Mbps'))
        if (document.documentElement.dataset.accent !== 'green' || document.documentElement.dataset.motion !== 'off') throw Error('Preferences lost')
        document.body.dataset.test = 'passed'
        return
      }
      await until(() => library ? rows().length === jobs.length : managing ? rows().length === 3 : preview.has('active') || preview.get('screen') === 'ResumeExisting' ? rows().length === 1 : document.body.innerText.includes('No downloads yet'))
      if (preview.has('active') && jobs[0].status === 'downloading') {
        for (const scale of [0, 0, .8, 1, .95, 1]) {
          if (preview.get('screen') === 'Stats') await new Promise(resolve=>setTimer(resolve,350))
          const paths = links.map((link, i) => ({ id: link.id, kind: link.kind, label: link.label,
            speed: scale * (i ? 1.2 : 2.8) * 1048576, conns: 8, bytes: 5000000 }))
          const data = [{ ...jobs[0], speed: scale * 4 * 1048576, conns: 16, paths }]
          stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({ name: 'progress', data }) + '\n\n'))
        }
      }
      const screen = preview.get('screen')
      if (['Navigation','Still','MotionOff'].includes(screen)) {
        const pane=document.querySelector('.screen-scroll')
        const nav=document.querySelector('.flux-nav')
        const top=nav.getBoundingClientRect().top
        const tab=name=>[...nav.querySelectorAll('button')].find(b=>b.textContent.trim()===name).click()
        const emit=(name,data)=>stream.enqueue(new TextEncoder().encode('data: '+JSON.stringify({name,data})+'\n\n'))
        const sleep=ms=>new Promise(r=>setTimer(r,ms))
        const motion=sign=>{
          const animations=pane.getAnimations()
          if (screen!=='Navigation') {
            if (animations.length) throw Error('Motion not disabled: '+animations.map(a=>a.constructor.name+' '+a.transitionProperty))
          } else if (animations.length!==1 || !animations[0].effect.getKeyframes()[0].transform.includes(sign+'px')) {
            throw Error('Wrong or overlapping slide '+sign)
          }
          if (nav.getBoundingClientRect().top!==top) throw Error('Navigation moved')
        }
        for(let i=1;i<=15;i++) emit('job',{...job,id:'extra'+i,position:i+1})
        await until(()=>rows().length===16)
        pane.scrollTop=180
        tab('Network')
        motion(16)
        button('Wi-Fi').click()
        tab('Dashboard')
        motion(-16)
        document.querySelectorAll('.disclosure .row')[1].click()
        await sleep(260)
        tab('Settings')
        pane.scrollTop=70
        const parent=pane.scrollTop
        document.querySelector('[data-page^=About]').click()
        motion(32)
        pane.scrollTop=120
        const about=pane.scrollTop
        if (!about || !parent) throw Error('Missing scroll fixture')
        button('Open-source licences').click()
        button('Third-party acknowledgements').click()
        window.__admBack()
        motion(-32)
        if (!document.querySelector('.licence')) throw Error('Lost licence parent')
        window.__admBack()
        if (pane.scrollTop!==about) throw Error('Lost About scroll')
        tab('Network')
        if (button('Wi-Fi').getAttribute('aria-pressed')!=='true') throw Error('Lost network draft')
        emit('job',{...jobs[0],filename:'continued.zip'})
        await sleep(60)
        tab('Settings')
        if (!document.querySelector('.identity') || pane.scrollTop!==about) throw Error('Lost subpage')
        document.querySelector('.back-page').click()
        if (pane.scrollTop!==parent) throw Error('Lost Settings scroll')
        for (const name of ['Dashboard','Network','Settings','Network','Dashboard']) tab(name)
        if (!document.querySelector('.disclosure [aria-expanded=true]')) throw Error('Lost disclosure')
        window.__admBack()
        await sleep(320)
        if (pane.scrollTop!==180 || !pane.textContent.includes('continued.zip') || snapshots!==1 ||
            pane.getAnimations().length || document.querySelectorAll('.screen-scroll').length!==1 ||
            nav.querySelector('[aria-current]')?.textContent.trim()!=='Downloads') throw Error('Lost downloads or duplicate subscription '+pane.scrollTop)
        const center=n=>n.getBoundingClientRect().left+n.getBoundingClientRect().width/2
        if (Math.abs(center(nav.querySelector('.tab-marker'))-center(nav.querySelector('[aria-current]')))>1) throw Error('Indicator offset')
        document.body.dataset.test='passed'
        return
      }
      if (screen === 'Exit') {
        button('Settings').click()
        await until(()=>button('Exit App'))
        const open=async()=>{
          button('Exit App').click()
          button('Exit App').click()
          await until(()=>button('Continue in background'))
        }
        if (!jobs.length) {
          button('Exit App').click()
          await until(()=>exits.length===1)
          if (exits[0]!=='check' || button('Continue in background')) throw Error('Unexpected confirmation')
        } else {
          for (const action of ['Cancel','Back','Continue in background','Pause downloads and exit']) {
            await open()
            if (action==='Back') window.__admBack()
            else button(action).click()
            await until(()=>!button('Continue in background') && !document.querySelector('.flux-main').inert)
          }
          if (exits.join()!=='check,check,check,background,check,pause') throw Error('Exit choices duplicated or lost')
          await until(()=>document.querySelector('.flux-toast'))
        }
        document.body.dataset.test='passed'
        return
      }
      if (screen === 'Reconnect') {
        const before = snapshots
        const top = rows()[0].getBoundingClientRect().top
        stream.close()
        await new Promise(resolve=>setTimer(resolve,120))
        if (rows().length!==1 || button('Retry') || document.querySelector('.sync-state') ||
            document.body.innerText.includes('Updating') || rows()[0].getBoundingClientRect().top!==top) throw Error('Disruptive reconnect')
        await until(()=>snapshots>before)
        await new Promise(resolve=>setTimer(resolve,100))
        if (rows().length!==1 || document.querySelector('.sync-state')) throw Error('Invalid snapshot replaced cached data')
        await until(()=>snapshots>before+1 && !document.querySelector('.sync-state') && rows().length===1)
        document.body.dataset.test='passed'
        return
      }
      if (['About','Licences','Notices'].includes(screen)) {
        button('Settings').click()
        await until(()=>document.querySelector('[data-page^=About]'))
        document.querySelector('[data-page^=About]').click()
        await until(()=>document.querySelector('.identity svg path') && document.querySelector('.identity').innerText.includes('Version 1.0.0'))
        if (screen!=='About') {
          button('Open-source licences').click()
          await until(()=>document.querySelector('.licence'))
          if (screen==='Notices') {
            window.__admBack()
            await until(()=>button('Third-party acknowledgements') && document.querySelector('.identity'))
            button('Third-party acknowledgements').click()
            await until(()=>document.querySelectorAll('details .licence').length>=11)
            document.querySelector('details summary').click()
          }
        }
        await new Promise(resolve=>setTimer(resolve,350))
        if (document.querySelector('.screen-scroll .clay-panel').getBoundingClientRect().top < document.querySelector('.flux-brand').getBoundingClientRect().bottom-1) throw Error('Header clipping')
        document.body.dataset.test='passed'
        return
      }
      if (screen === 'Folders') {
        button('Settings').click()
        await until(()=>document.querySelector('[data-page^=Storage]'))
        document.querySelector('[data-page^=Storage]').click()
        await until(()=>document.querySelector('[aria-label=Organisation] select'))
        const field=document.querySelector('[aria-label=Organisation] input[type=text], [aria-label=Organisation] input[maxlength]')
        field.value='../escape'
        field.dispatchEvent(new Event('input',{bubbles:true}))
        await until(()=>button('Save folder').disabled && document.body.innerText.includes('path separators'))
        field.value='Cinema'
        field.dispatchEvent(new Event('input',{bubbles:true}))
        await until(()=>!button('Save folder').disabled)
        button('Save folder').click()
        await until(()=>JSON.parse(sessionStorage.mockCategories).folders.some(([n,v])=>n==='Videos' && v==='Cinema'))
        document.body.dataset.test='passed'
        return
      }
      if (screen === 'Organise') {
        await choose('Paste from clipboard')
        await until(()=>document.body.innerText.includes('FluxLink / Packages') && button('Download') && !button('Download').disabled)
        const field=document.querySelector('.flux-sheet select')
        field.value='Audio'
        field.dispatchEvent(new Event('change',{bubbles:true}))
        await until(()=>document.body.innerText.includes('FluxLink / Audio'))
        button('Download').click()
        await until(()=>starts===1 && JSON.parse(sessionStorage.mockCategories).assigned.some(([id,n])=>id===job.id && n==='Audio'))
        if (inspectedLeaf!=='Audio' || lastRequest.chosenCategory) throw Error('Destination mismatch')
        sessionStorage.removeItem('mockCategories')
        document.body.dataset.test='passed'
        return
      }
      if (screen === 'Stats' || screen === 'Overview') {
        button('Dashboard').click()
        const rows = ()=>document.querySelectorAll('.disclosure .row')
        await until(()=>rows()[0]?.innerText.includes('3.0 MB'))
        if (screen === 'Stats' && [...document.querySelectorAll('.transfer-hero path[data-band]')].filter(p=>p.getAttribute('d').includes('L')).length !== 3)
          throw Error('Missing measured graph lines')
        if (document.querySelector('.expanded')) throw Error('Expanded by default')
        rows()[0].click()
        await until(()=>document.querySelector('dl')?.innerText.includes('4.2 MB/s'))
        if (screen === 'Overview') {
          button('Reset statistics').click()
          await until(()=>document.querySelector('.btn-danger'))
          window.__admBack()
          await until(()=>!document.querySelector('.btn-danger'))
          if (!rows()[0].innerText.includes('3.0 MB')) throw Error('Back reset totals')
          button('Reset statistics').click()
          await until(()=>document.querySelector('.btn-danger'))
          document.querySelector('.btn-danger').click()
          await until(()=>rows()[0].innerText.includes('0 B downloaded'))
          rows()[1].click()
          await until(()=>!document.querySelector('dl') && document.querySelectorAll('.count').length === 5)
          document.querySelector('.count').click()
          await until(()=>document.querySelector('.download-card'))
          button('Dashboard').click()
          await until(()=>rows()[0]?.innerText.includes('0 B downloaded'))
          rows()[1].click()
          await until(()=>document.querySelector('.count strong')?.innerText==='1')
        }
        await new Promise(resolve=>setTimer(resolve,260))
        document.body.dataset.test='passed'
        return
      }
      if (screen === 'Swipe' || screen === 'SwipeOff') {
        const sleep = ms => new Promise(resolve => setTimer(resolve,ms))
        const liveRail = () => document.querySelector('.rail:not([inert])')
        const swipe = async (i,dx,dy=0,end='pointerup') => {
          const row = rows()[i]
          for (const type of ['pointerdown','pointermove',end]) {
            const moved = type !== 'pointerdown'
            row.dispatchEvent(new PointerEvent(type,{bubbles:true,isPrimary:true,pointerType:'touch',pointerId:9,
              clientX:150+(moved?dx:0),clientY:100+(moved?dy:0),button:0}))
          }
          await sleep(40)
        }
        const preference = async () => {
          button('Settings').click()
          // The second visit resumes the Gestures subpage directly.
          document.querySelector('[data-page^=Gestures]')?.click()
          await until(() => document.querySelector('[aria-label=Gestures] input'))
          document.querySelector('[aria-label=Gestures] input').click()
          button('Downloads').click()
          await until(() => rows().length === 3)
        }
        if (screen === 'SwipeOff') {
          await swipe(0,95)
          if (liveRail()) throw Error('Preference lost after reload')
          await preference()
          await swipe(1,96)
          if (!liveRail()?.innerText.includes('Pause')) throw Error('Queued pause unavailable')
        } else {
          await swipe(0,20,80)
          await swipe(0,-18)
          await swipe(0,90,0,'pointercancel')
          await swipe(2,95)
          if (liveRail() || document.querySelector('.selection')) throw Error('Invalid gesture activation')
          await swipe(0,95)
          if (!liveRail()?.innerText.includes('Resume')) throw Error('Resume unavailable')
          liveRail().querySelector('button').click()
          await until(() => jobs[0].status === 'downloading' && rows()[0].querySelector('[title=Pause]'))
          await swipe(0,-120)
          if (liveRail()?.querySelectorAll('button').length !== 1) throw Error('Active edit allowed')
          await swipe(1,95)
          if (document.querySelectorAll('.rail:not([inert])').length !== 1 || !rows()[1].contains(liveRail())) throw Error('Multiple cards open')
          window.__admBack()
          await sleep(50)
          if (liveRail()) throw Error('Back ignored')
          await swipe(0,95)
          liveRail().querySelector('button').click()
          await until(() => jobs[0].status === 'paused' && rows()[0].querySelector('[title=Resume]'))
          await swipe(0,-125)
          liveRail().querySelector('button').click()
          await until(() => document.querySelector('[aria-label="Edit download"]'))
          window.__admBack()
          await until(() => !document.querySelector('.flux-sheet'))
          await swipe(2,-110)
          if (!liveRail()?.innerText.includes('Rename') || document.querySelector('.flux-sheet')) throw Error('Unexpected removal')
          liveRail().querySelector('.remove').click()
          await until(() => document.querySelector('.btn-danger'))
          if (document.querySelector('.flux-sheet input').checked || jobs.length !== 3) throw Error('Unconfirmed removal')
          button('Cancel').click()
          await until(() => !document.querySelector('.flux-sheet'))
          await swipe(0,90)
          document.body.dispatchEvent(new PointerEvent('pointerdown',{isPrimary:true}))
          await sleep(60)
          if (liveRail()) throw Error('Outside tap ignored')
          rows()[0].dispatchEvent(new PointerEvent('pointerdown',{isPrimary:true,button:0,pointerType:'touch'}))
          await until(() => button('Select all'))
          rows()[0].dispatchEvent(new PointerEvent('pointerup'))
          await swipe(1,90)
          if (liveRail() || !button('Select all')) throw Error('Swipe during selection')
          window.__admBack()
          await until(() => !button('Select all'))
          await swipe(0,-90)
          document.querySelector('.category-select').click()
          await until(() => document.querySelector('.category-row'))
          if (liveRail()) throw Error('Swipe left open under categories')
          window.__admBack()
          await until(() => !document.querySelector('.bottom'))
          await preference()
          await swipe(0,95)
          if (liveRail()) throw Error('Swipe not disabled')
          await preference()
        }
        await sleep(280)
        document.body.dataset.test = 'passed'
        return
      }
      if (['Snackbar','Keyboard','NoticeDial','NoticeSheet','NoticeSelection','NoticeNetwork'].includes(screen)) {
        const sleep = ms => new Promise(resolve => setTimer(resolve,ms))
        const emit = (name,data) => stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({name,data}) + '\n\n'))
        const toast = () => document.querySelector('.flux-toast')
        const bounds = selector => document.querySelector(selector).getBoundingClientRect()
        const heading = bounds('.flux-brand')
        const feed = bounds('.screen-scroll')
        const notice = () => {
          const r = bounds('.flux-toast')
          if (!document.querySelector('.notice.placed') || r.left < 11 || r.right > innerWidth-11 ||
              r.top < bounds('.flux-brand').bottom || r.bottom > bounds('.flux-nav').top - 10 ||
              bounds('.flux-brand').height !== heading.height ||
              getComputedStyle(document.querySelector('.flux-wordmark')).opacity !== '1' ||
              toast().scrollWidth > toast().clientWidth + 1 ||
              bounds('[aria-label="Dismiss notification"]').height < 48 ||
              document.querySelectorAll('.flux-toast').length !== 1) throw Error('Snackbar alignment')
        }
        if (screen.startsWith('Notice')) {
          if (screen === 'NoticeSelection') {
            rows()[0].dispatchEvent(new PointerEvent('pointerdown',{isPrimary:true,button:0,pointerType:'touch'}))
            await until(() => button('Select all'))
            rows()[0].dispatchEvent(new PointerEvent('pointerup'))
          }
          if (screen === 'NoticeNetwork') button('Network').click()
          await sleep(240)
          const before = bounds('.screen-scroll')
          emit('removal:failed',2)
          await until(() => document.querySelector('.notice.placed'))
          await sleep(260)
          notice()
          if (before.top !== bounds('.screen-scroll').top || before.bottom !== bounds('.screen-scroll').bottom) throw Error('Page moved')
          if (screen === 'NoticeDial' || screen === 'NoticeSheet') {
            if (screen === 'NoticeDial') toggle()
            else await choose('Add download')
            await sleep(400)
            notice()
            const limit = bounds(screen === 'NoticeDial' ? '#download-actions' : '.flux-sheet')
            if (bounds('.flux-toast').bottom > limit.top - 10) throw Error('Overlay collision')
            const controls = bounds('.file-actions')
            if (bounds('.flux-toast').bottom > controls.top && bounds('.flux-toast').top < controls.bottom)
              throw Error('Download controls covered')
          }
        } else if (screen === 'Snackbar') {
          const file = {...job,filename:'download'.repeat(30)+'.zip'}
          for (let i=0; i<6; i++) emit('job:done',file)
          await until(() => toast())
          emit('removal:failed',1)
          await sleep(300)
          notice()
          if (!button('Open') || bounds('.flux-toast').bottom > bounds('.trigger').top - 10 ||
              bounds('.screen-scroll').top !== feed.top || bounds('.screen-scroll').bottom !== feed.bottom ||
              bounds('.trigger').bottom > bounds('.flux-nav').top) throw Error('Snackbar overlaps controls')
          const start = performance.now()
          await until(() => toast()?.textContent.includes('Could not delete'))
          if (performance.now()-start < 2300) throw Error('Short success duration')
          await sleep(3300)
          notice()
          document.querySelector('[aria-label="Dismiss notification"]').click()
          await until(() => !toast())
          await sleep(250)
          if (toast() || document.querySelector('.notice')) throw Error('Stale or duplicate alert')
          emit('job:done',file)
          await until(() => toast())
          await sleep(300)
        } else {
          await choose('Add download')
          await until(() => document.querySelector('#add-url'))
          document.querySelector('#add-url').focus()
          await sleep(260)
          const panel = bounds('.flux-sheet')
          emit('removal:failed',1)
          await until(() => toast())
          await sleep(400)
          const rect = bounds('.sheet-footer')
          if (rect.bottom > innerHeight || panel.top !== bounds('.flux-sheet').top || document.querySelector('.notice.placed') ||
              bounds('#add-url').bottom > rect.top || document.querySelector('.dial')) throw Error('Short viewport obstruction')
          document.querySelector('.flux-sheet button[aria-expanded]').click()
          await sleep(240)
          document.querySelector('#add-headers').focus()
          await sleep(180)
          if (bounds('#add-headers').bottom > rect.top + 1 || bounds('#add-headers').top < bounds('.sheet-header').bottom - 1)
            throw Error('Advanced input obscured')
          if (!window.__admBack()) throw Error('Back ignored')
          await until(() => !document.querySelector('.flux-sheet'))
          if (document.querySelector('main').inert || !document.querySelector('.trigger')) throw Error('Restore failed')
          document.body.dataset.keyboardClosed = 'true'
          await until(() => innerHeight === 820)
          await until(() => document.querySelector('.notice.placed'))
          await sleep(240)
          if (bounds('.flux-toast').bottom > bounds('.trigger').top - 10) throw Error('Keyboard restoration collision')
          await choose('Batch downloads')
          await until(() => document.querySelector('.sheet-footer'))
          await sleep(320)
        }
        document.body.dataset.test = 'passed'
        return
      }
      if (screen === 'Appearance' || screen === 'Display') {
        button('Settings').click()
        const open = async prefix => {
          await until(()=>document.querySelectorAll('[data-page]').length === 8)
          document.querySelector('[data-page^='+prefix+']').click()
          await until(()=>document.querySelector('.back-page'))
        }
        for (const prefix of ['Storage','Network','Advanced','About','Gestures','Download']) {
          await open(prefix)
          window.__admBack()
        }
        await open('Appearance')
        document.querySelector('[aria-label="Pause preview"]').click()
        await until(()=>document.querySelector('[aria-label="Resume preview"]'))
        document.querySelector('[aria-label="Resume preview"]').click()
        button('AMOLED Black').click()
        await until(()=>document.documentElement.dataset.theme === 'amoled')
        for (const swatch of document.querySelectorAll('[data-tone]')) {
          swatch.click()
          await until(()=>document.documentElement.dataset.accent === swatch.dataset.tone)
        }
        button('Restore default appearance').click()
        await until(()=>button('System default').getAttribute('aria-pressed')==='true' && document.documentElement.dataset.accent==='purple')
        document.querySelector('[data-tone=green]').click()
        button('AMOLED Black').click()
        if (screen === 'Display') {
          document.querySelector('.back-page').click()
          await open('Gestures')
          document.querySelectorAll('[aria-label=Gestures] input')[1].click()
          window.__admBack()
          await open('Display')
          button('Compact').click()
          await until(()=>document.querySelector('.download-card.compact'))
          button('Detailed').click()
          await until(()=>document.body.innerText.includes('16 active connections'))
          document.querySelector('.preferences input').click()
          await until(()=>!document.querySelector('.file-tile'))
          button('MiB/s').click()
          await until(()=>document.body.innerText.includes('11.8 MiB/s'))
          button('Mbps').click()
          await until(()=>document.body.innerText.includes('99.2 Mbps'))
          Array.from(document.querySelectorAll('.preferences button')).find(b=>b.textContent.trim()==='Dashboard').click()
          await until(()=>JSON.parse(sessionStorage.getItem(prefKey)).start==='Dashboard')
        }
        document.body.dataset.test = 'passed'
        return
      }
      if (screen === 'SettingsEdit') {
        button('Settings').click()
        await until(()=>document.querySelector('[data-page^=Download]'))
        document.querySelector('[data-page^=Download]').click()
        await until(() => document.querySelector('.stepper'))
        const edit = () => document.querySelector('.stepper button:nth-child(2)').click()
        edit()
        edit()
        await until(() => document.querySelector('#setting-value'))
        await new Promise(resolve => setTimer(resolve,260))
        if (document.querySelectorAll('.flux-sheet').length !== 1 || !document.querySelector('nav').inert)
          throw Error('Settings overlay duplication')
        window.__admBack()
        await until(() => !document.querySelector('.flux-sheet'))
        if (document.querySelector('nav').inert || document.querySelector('.screen-stack').inert)
          throw Error('Settings still inert')
        edit()
        await until(() => document.querySelector('#setting-value'))
        await new Promise(resolve => setTimer(resolve,260))
        document.body.dataset.test = 'passed'
        return
      }
      if (library) {
        const wait = () => new Promise(resolve => setTimer(resolve,250))
        const sort = () => document.querySelector('[aria-label="Sort downloads"]').click()
        const trigger = () => document.querySelector('.category-select')
        const option = name => [...document.querySelectorAll('.category-row')].find(b => b.querySelector('.name').textContent === name)
        const openCategories = async () => {
          trigger().click()
          await until(() => option('Videos'))
          await wait()
        }
        const total = name => Number(option(name)?.querySelector('.count').textContent)
        const closed = async () => {
          await until(() => !document.querySelector('.bottom'))
          if (document.querySelector('.flux-main').inert || !document.querySelector('.dial .trigger')) throw Error('Overlay still blocking')
        }
        const setName = async name => {
          const field = document.querySelector('.flux-sheet input')
          field.value = name
          field.dispatchEvent(new Event('input',{bubbles:true}))
          await wait()
        }
        if (screen === 'Categories') {
          await openCategories()
          if (total('All Downloads') !== 6 || total('Other') !== 0 || total('Videos') !== 2) throw Error('Wrong default totals')
          if (!window.__admBack()) throw Error('Back ignored')
          await closed()
          await openCategories()
          document.querySelector('.bottom').dispatchEvent(new MouseEvent('mousedown',{bubbles:true}))
          await closed()
          await openCategories()
          const grip = document.querySelector('.handle')
          for (const [type,clientY] of [['pointerdown',0],['pointermove',72],['pointerup',98]])
            grip.dispatchEvent(new PointerEvent(type,{bubbles:true,isPrimary:true,pointerId:2,clientY,button:0}))
          await closed()
          await openCategories()
        } else if (screen === 'Custom') {
          await openCategories()
          button('Create Category').click()
          await wait()
          await setName('videos')
          if (!button('Save').disabled) throw Error('Duplicate allowed')
          await setName('Projects')
          const rule = document.querySelector('.flux-sheet input[maxlength="160"]')
          rule.value = '.TEST, test, xyz'
          rule.dispatchEvent(new Event('input',{bubbles:true}))
          await wait()
          button('Save').click()
          await until(() => total('Projects') === 0)
          await until(()=>JSON.parse(sessionStorage.mockCategories).rules[0][1]==='test,xyz')
          window.__admBack()
          await closed()
          document.querySelector('[aria-label="Actions for Session 10.mkv"]').click()
          await until(() => button('Change category'))
          button('Change category').click()
          await until(() => option('Projects'))
          await wait()
          option('Projects').click()
          await closed()
          await openCategories()
          if (total('Projects') !== 1 || total('Videos') !== 1 || total('All Downloads') !== 6) throw Error('Duplicate assignment')
          document.querySelector('[aria-label="Rename Projects"]').click()
          await wait()
          await setName('Projects'.repeat(8))
          button('Save').click()
          await until(() => option('Projects'.repeat(8)))
          for (const n of ['Travel','Work','School']) {
            button('Create Category').click()
            await until(() => document.querySelector('.flux-sheet input'))
            await setName(n)
            button('Save').click()
            await until(() => option(n))
          }
          if (button('Create Category') || !document.body.innerText.includes('Limit of four')) throw Error('Limit missing')
          option('Projects'.repeat(8)).click()
          await closed()
          if (rows().length !== 1 || trigger().querySelector('.total').textContent !== '1') throw Error('Missing custom result')
          await openCategories()
        } else if (screen === 'CategoryReload') {
          await openCategories()
          if (total('Projects'.repeat(8)) !== 1) throw Error('Assignment lost on page reload')
          if (button('Create Category') || total('School') !== 0) throw Error('Limit lost on reload')
          document.querySelector('[aria-label^="Delete Projects"]').click()
          await until(() => button('Delete category'))
          button('Delete category').click()
          await until(() => total('Videos') === 2)
          await until(() => JSON.parse(sessionStorage.mockCategories).assigned.length === 0)
          if (!button('Create Category') || total('All Downloads') !== 6) throw Error('Delete did not release slot')
          const emit = (name,data) => stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({name,data}) + '\n\n'))
          const added = {...job,id:'new',filename:'example.mp3'}
          emit('job',added)
          emit('job',added)
          await until(() => total('Audio') === 2 && total('All Downloads') === 7)
          emit('job',{...added,filename:'example.pdf'})
          await until(() => total('Audio') === 1 && total('Documents') === 2)
          emit('jobs:removed',['new'])
          await until(() => total('Documents') === 1 && total('All Downloads') === 6)
        } else if (screen === 'CategoryScroll') {
          await openCategories()
          const list = document.querySelector('.bottom .scrollable')
          list.scrollTop = list.scrollHeight
          await wait()
          if (list.scrollTop < 100 || list.scrollWidth > list.clientWidth || total('Folder 49') !== 0) throw Error('Category scroll failed')
          if (button('Create Category') || JSON.parse(sessionStorage.mockCategories).names.length !== 50 ||
              localStorage.getItem('fluxlink.categories.v1')) throw Error('Legacy migration failed')
          sessionStorage.removeItem('mockCategories')
        } else if (screen === 'Many') {
          const pane = document.querySelector('.download-feed')
          pane.scrollTop = pane.scrollHeight
          await wait()
          if (pane.scrollTop === 0) throw Error('List cannot scroll')
          pane.scrollTop = 0
        } else {
          if (!rows()[0].textContent.includes('App.apk')) throw Error('Stored order ignored')
          const input = document.querySelector('input[type=search]')
          input.value = 'SESSION'
          input.dispatchEvent(new Event('input',{bubbles:true}))
          await until(() => rows().length === 3)
          await openCategories()
          if (total('All Downloads') !== 6 || total('Audio') !== 1) throw Error('Search changed category totals')
          option('Videos').click()
          await closed()
          await until(() => rows().length === 2)
          document.querySelector('.statuses button:nth-child(4)').click()
          await wait()
          if (rows().length !== 2 || !rows()[0].textContent.includes('Session 2.bin')) throw Error('MIME, natural sort or combined filters')
          document.querySelector('.statuses button:last-child').click()
          await until(() => document.body.innerText.includes('Videos · Failed'))
          await openCategories()
          if (total('Videos') !== 2 || total('All Downloads') !== 6) throw Error('Status changed category totals')
          window.__admBack()
          await closed()
          button('Clear').click()
          await until(() => rows().length === 6)
          sort()
          await wait()
          document.querySelector('input[value="size"]').click()
          button('Descending').click()
          document.querySelector('.flux-sheet input[type=checkbox]').click()
          button('Apply').click()
          await until(() => lastRequest === 'size:desc:day')
          await wait()
          if (document.querySelectorAll('.entry h2').length !== 3 || !rows()[2].textContent.includes('App.apk')) throw Error('Day groups or sorting')
          if (screen === 'Order') sort()
        }
        await wait()
        const pane = document.querySelector('.download-feed')
        if (pane.scrollWidth > pane.clientWidth || document.documentElement.scrollWidth > innerWidth) throw Error('Library overflow')
        document.body.dataset.test = 'passed'
        return
      }
      if (managing) {
        const delay = () => new Promise(resolve => setTimer(resolve, 320))
        const menu = i => document.querySelector('[aria-label="Actions for '+jobs[i].filename+'"]').click()
        if (screen === 'Editing') {
          menu(1)
          await until(() => button('Edit'))
          if (!button('Edit').disabled) throw Error('Queued edit enabled')
          window.__admBack()
          await delay()
          menu(0)
          await until(() => button('Edit'))
          button('Edit').click()
          await delay()
          const input = document.querySelector('.flux-sheet input')
          const source = document.querySelector('.flux-sheet textarea')
          if (input.value !== jobs[0].filename || source.value !== job.url) throw Error('Incorrect defaults')
          for (const [field,value] of [[input,'renamed'],[source,'https://example.com/new']]) {
            field.value = value
            field.dispatchEvent(new Event('input',{bubbles:true}))
          }
          await until(() => !button('Save').disabled)
          button('Save').click()
          await until(() => button('Save and reset'))
          if (lastRequest.restart || lastRequest.filename !== 'renamed.bin') throw Error('Unsafe edit')
        } else {
          const row = rows()[0]
          row.dispatchEvent(new PointerEvent('pointerdown',{isPrimary:true,button:0,pointerType:'touch'}))
          await until(() => button('Select all'))
          row.dispatchEvent(new PointerEvent('pointerup'))
          const restored = async () => {
            await until(() => !button('Select all') && document.querySelector('.dial .trigger') && document.querySelector('.download-toolbar'))
            if (document.querySelector('.item.selected,.selection,.item.selecting')) throw Error('Stale selection')
          }
          const reselect = async () => {
            row.dispatchEvent(new PointerEvent('pointerdown',{isPrimary:true,button:0,pointerType:'touch'}))
            await until(() => button('Select all'))
            row.dispatchEvent(new PointerEvent('pointerup'))
          }
          button('Deselect all').click()
          await restored()
          if (screen === 'Selection') {
            await reselect()
            row.querySelector('.pick').click()
            await restored()
            await reselect()
            button('Select all').click()
            await until(() => document.querySelectorAll('.item.selected').length === 3)
            rows()[1].querySelector('.pick').click()
            await until(() => document.querySelectorAll('.item.selected').length === 2)
            rows()[2].querySelector('.pick').click()
            await until(() => document.querySelectorAll('.item.selected').length === 1)
            rows()[0].querySelector('.pick').click()
            await restored()
            await reselect()
            document.querySelector('[aria-label="Exit selection"]').click()
            await restored()
          }
          await reselect()
          button('Select all').click()
          await until(() => document.querySelectorAll('.item.selected').length === 3)
          if (screen === 'Bulk') {
            const all = async () => {
              await until(() => !button('Select all'))
              menu(0)
              await until(() => button('Select'))
              button('Select').click()
              await delay()
              button('Select all').click()
              await until(() => document.querySelectorAll('.item.selected').length === 3)
            }
            button('Pause').click()
            await until(() => jobs[1].status === 'paused' && document.querySelector('[aria-label="Resume second.bin"]'))
            await all()
            button('Resume').click()
            await until(() => document.body.innerText.includes('Could not resume 1 of 2'))
            if (jobs[0].status !== 'downloading' || !document.querySelector('.item.selected [title="second.bin"]')) throw Error('Partial failure lost')
            button('Select all').click()
            await delay()
          }
          document.querySelector('.bulk-actions button:last-child').click()
          await delay()
          const check = document.querySelector('.flux-sheet input[type=checkbox]')
          if (!check || check.checked) throw Error('Deletion must be opt-in')
          if (screen === 'Bulk') {
            document.querySelector('.sheet-footer .btn-danger').click()
            await until(() => rows().length === 0 && !button('Select all'))
            if (lastRequest[0].length !== 3 || lastRequest[1] !== false) throw Error('Wrong removal scope')
            document.body.dataset.test = 'passed'
            return
          }
          button('Cancel').click()
          await delay()
          if (!window.__admBack()) throw Error('Selection Back ignored')
          await delay()
          if (button('Select all')) throw Error('Selection still visible')
          menu(0)
          await until(() => button('Select'))
          button(screen === 'Removal' ? 'Remove' : 'Select').click()
        }
        await delay()
        if (screen === 'Selection' && !document.querySelector('.item.selected')) throw Error('Menu selection lost')
        if (screen === 'Removal') {
          const box = document.querySelector('.sheet-header button').getBoundingClientRect()
          if (box.width < 48 || box.height < 48 || !document.body.innerText.includes('Remove download?')) throw Error('Bad close target or title')
        }
        if (document.documentElement.scrollWidth > innerWidth || [...document.querySelectorAll('.flux-sheet,.selection,.item')].some(el => el.scrollWidth > el.clientWidth + 1)) throw Error('Management overflow')
        document.body.dataset.test = 'passed'
        return
      }
      if (screen === 'Dial') {
        for (let i = 0; i < 9; i++) toggle()
        await until(() => document.querySelector('.dial.expanded'))
        if (!window.__admBack()) throw Error('Back was ignored')
        await until(() => !document.querySelector('.dial.expanded'))
        toggle()
        await until(() => document.querySelector('.dial.expanded'))
        document.querySelector('.dial .shade').click()
        await until(() => !document.querySelector('.dial.expanded'))
        if (pastes) throw Error('Unrequested paste')
        await choose('Paste from clipboard')
        await until(() => document.querySelector('#add-url')?.value === job.url)
        window.__admBack()
        await until(() => !document.querySelector('.flux-sheet'))
        await choose('Batch downloads')
        await until(() => document.querySelector('textarea'))
        window.__admBack()
        await until(() => !document.querySelector('.flux-sheet'))
        const file = document.querySelector('input[type=file]')
        let picked = false
        file.onclick = e => { e.preventDefault(); picked = true }
        await choose('Import download links')
        if (!picked) throw Error('Missing file picker')
        const dt = new DataTransfer()
        dt.items.add(new File([job.url, '\njunk\nhttps://example.org/other?sig=a%2Bb!\nftp://example.org/a\nftps://example.org/b\nsftp://example.org/c\nsftp://u:pw@example.org/bad\n', job.url], 'links.txt'))
        file.files = dt.files
        file.dispatchEvent(new Event('change', { bubbles: true }))
        await until(() => document.querySelector('.flux-sheet')?.textContent.includes('5 unique links found'))
        button('Review').click()
        await until(() => document.querySelectorAll('fieldset input[type=password]').length === 2)
        if (!document.querySelector('.flux-sheet .btn-primary').disabled) throw Error('Missing SSH pin accepted')
        const sshFields = [...document.querySelectorAll('fieldset')].find(f => f.innerText.includes('sftp://'))
        for (const [i, value] of ['tester', 'test-password', 'SHA256:' + 'A'.repeat(43)].entries()) {
          const field = sshFields.querySelectorAll('input')[i]
          field.value = value
          field.dispatchEvent(new Event('input', { bubbles: true }))
        }
        await until(() => !document.querySelector('.flux-sheet .btn-primary').disabled)
        if ([...document.querySelectorAll('fieldset')].some(f => f !== sshFields && f.querySelector('input').value)) throw Error('Credential scope leaked')
        if (starts || pastes !== 1) throw Error('Unexpected download or clipboard access')
        window.__admBack()
        await until(() => !document.querySelector('.flux-sheet'))
      }
      if (screen === 'ResumeExisting' || screen === 'Denied') {
        await choose('Paste from clipboard')
        await until(() => document.querySelector('#add-url')?.value === job.url && button('Download') && !button('Download').disabled)
        button('Download').click()
        if (screen === 'ResumeExisting') {
          await until(() => button('Resume existing download'))
          button('Resume existing download').click()
          await until(() => jobs[0].status === 'downloading')
        } else await until(() => document.body.innerText.includes('Cannot inspect the download folder.'))
        if (starts) throw Error('Duplicate submitted')
        document.body.dataset.test = 'passed'
        return
      }
      if (screen === 'Conflict') {
        await choose('Paste from clipboard')
        const show = async () => {
          await until(() => document.querySelector('#add-url')?.value === job.url && button('Download') && !button('Download').disabled)
          button('Download').click()
          button('Download').click()
          await until(() => button('Open existing file'))
        }
        await show()
        button('Open existing file').click()
        await until(() => opened === 1 && !button('Open existing file'))
        await show()
        button('Replace existing file').click()
        await until(() => button('Confirm replacement'))
        if (starts) throw Error('Submitted without confirmation')
        window.__admBack()
        await until(() => !button('Confirm replacement'))
        await show()
        if (preview.get('theme') === 'dark') {
          button('Replace existing file').click()
          await until(() => button('Confirm replacement'))
          button('Confirm replacement').click()
        } else button('Download with a new filename').click()
        await until(() => starts && !document.querySelector('.flux-sheet'))
        if (starts !== 1 || (preview.get('theme') === 'dark' ? lastRequest.destinationProof !== folder + ':' + match :
            lastRequest.filename !== 'sample (2).bin')) throw Error('Wrong duplicate decision')
        document.body.dataset.test = 'passed'
        return
      }
      if (detailTest) {
        const wait = () => new Promise(resolve => setTimer(resolve,330))
        const open = async () => {
          rows()[0].querySelector('.file-heading').click()
          await wait()
          return document.querySelector('.details-sheet')
        }
        let sheet = await open()
        if (screen !== 'Finished' && button('Share')) throw Error('Unfinished share action exposed')
        if (sheet.innerHTML.includes('secret') || sheet.innerHTML.includes('user:')) throw Error('Private link leaked')
        if (screen === 'Details') {
          if (!sheet.innerText.includes('Estimated finish') || !sheet.innerText.includes('70%') || !sheet.innerText.includes('30%') || !sheet.innerText.includes('4.2 MB/s')) throw Error('Live route data missing: '+sheet.innerText)
          const grip = sheet.querySelector('.grip')
          for (const [type,clientY] of [['pointerdown',0],['pointermove',65],['pointerup',110]])
            grip.dispatchEvent(new PointerEvent(type,{clientY,pointerId:1,isPrimary:true,button:0,bubbles:true}))
          await wait()
          await until(() => !document.querySelector('.details-sheet'))
          sheet = await open()
        } else {
          const h = sheet.clientHeight
          sheet.querySelector('.grip').click()
          await wait()
          if (sheet.clientHeight <= h) throw Error('Sheet did not expand')
          if (screen === 'Expanded') {
            sheet.querySelector('.advanced').click()
            await wait()
            if (!sheet.innerText.includes('Segments') || sheet.innerHTML.includes('secret')) throw Error('Technical details incorrect')
            sheet.querySelector('.content').scrollTop = 1000
          } else if (screen === 'Stopped') {
            button('Edit').click()
            await until(() => document.querySelector('[aria-label="Edit download"]'))
            window.__admBack()
            await wait()
            sheet.querySelector('[aria-label="Remove download"]').click()
            await until(() => button('Cancel'))
            window.__admBack()
            await wait()
            if (!window.__admBack()) throw Error('Back ignored')
            await wait()
            if (document.querySelector('.details-sheet')) throw Error('Back failed')
            sheet = await open()
          } else if (screen === 'Finished') {
            if (!button('Open') || !button('Export') || !button('Share')) throw Error('Missing completed actions')
            button('Rename file').click()
            await wait()
            const input = document.querySelector('.flux-sheet input')
            if (!input || input.value !== jobs[0].filename || document.querySelector('.flux-sheet textarea')) throw Error('Unsafe completed edit')
            for (const name of ['busy','renamed']) {
              input.value = name
              input.dispatchEvent(new Event('input',{bubbles:true}))
              await until(() => !button('Save').disabled)
              button('Save').click()
              if (name === 'busy') {
                await until(() => document.body.innerText.includes('Filename conflict'))
                if (jobs[0].filename !== 'sample-file-1.zip') throw Error('Conflict changed download')
              } else await until(() => sheet.querySelector('h2').innerText === 'renamed.zip' && !button('Save'))
            }
            for (const [action,control] of [['openFile',button('Open')],['shareFile',button('Share')],['showDownloads',sheet.querySelector('[aria-label="Open download folder"]')]]) {
              control.click()
              await until(() => lastRequest?.action === action)
              if (lastRequest.value !== jobs[0].id || Object.keys(lastRequest).length !== 2) throw Error('Expected only the download ID')
            }
          }
          else if (screen === 'Retry' && !button('Retry')) throw Error('Missing retry')
        }
        for (const el of [sheet, sheet.querySelector('.content'),sheet.querySelector('footer')]) {
          if (el.scrollWidth > el.clientWidth + 1 || el.getBoundingClientRect().bottom > innerHeight + 1) throw Error('Detail layout overflow')
        }
        document.body.dataset.test = 'passed'
        return
      }
      else if (screen === 'Add') await choose('Add download')
      else if (screen === 'Batch') await choose('Batch downloads')
      else if (screen === 'Dial') {
        toggle()
        await until(() => document.querySelector('.dial.expanded'))
        const disc = document.querySelector('.dial .disc')
        const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches
        if (reduced) {
          if (getComputedStyle(disc).transitionProperty !== 'none') throw Error('Motion preference ignored')
        } else {
          const opacity = () => Number(getComputedStyle(disc).opacity)
          await until(() => opacity() > 0 && opacity() < 1)
          toggle()
          await new Promise(resolve => setTimeout(resolve, 45))
          toggle()
        }
      }
      else if (screen !== 'Downloads') button(screen).click()
      const target = { Dial: '.dial.expanded', Details: '.details-sheet', Add: '.flux-sheet', Batch: '.flux-sheet' }[screen]
      await until(() => target ? document.querySelector(target) : document.querySelector('h1')?.textContent === screen)
      await new Promise(resolve => setTimeout(resolve, 300))
      const pane = document.querySelector('.screen-scroll')
      if (screen === 'Dial') {
        if (document.querySelectorAll('.dial .disc').length !== 4 ||
            [...document.querySelectorAll('.dial .disc,.dial .caption')].some(e => getComputedStyle(e).opacity !== '1'))
          throw Error('Incomplete dial transition')
        let bottom = document.querySelector('.flux-nav').getBoundingClientRect().top
        for (const item of document.querySelectorAll('.dial .trigger,.dial .action')) {
          const r = item.getBoundingClientRect()
          if (r.top < 0 || r.bottom > bottom || r.left < 0 || r.right > innerWidth || r.height < 48) throw Error('Invalid action bounds')
          bottom = r.top
        }
      }
      if (pane.scrollWidth > pane.clientWidth + 1) throw Error('Screen overflows horizontally')
      document.body.dataset.test = 'passed'
      return
    }
    if (!sessionStorage.jobs) {
      await until(() => document.body.innerText.includes('No downloads yet'))
      button('Network').click()
      await until(() => button('Wi-Fi'))
      button('Wi-Fi').click()
      await until(() => button('Save changes') && !button('Save changes').disabled)
      button('Save changes').click()
      await until(() => document.querySelector('.save-network [role="status"]')?.textContent.includes('Applying'))
      await until(() => document.querySelector('.save-network [role="status"]')?.textContent.includes('Applied'))
      if (button('Wi-Fi').getAttribute('aria-pressed') !== 'true') throw Error('Applied mode is not selected')
      button('Settings').click()
      await until(()=>document.querySelector('[data-page=Appearance]'))
      document.querySelector('[data-page=Appearance]').click()
      await until(() => button('Light')?.getAttribute('aria-pressed') === 'true')
      button('Dark').click()
      await until(() => document.documentElement.dataset.theme === 'dark' && button('Dark')?.getAttribute('aria-pressed') === 'true')
      button('Downloads').click()
      await until(() => document.querySelector('.dial'))
      await choose('Add download')
      await until(() => document.querySelector('#add-url'))
      const input = document.querySelector('#add-url')
      input.value = job.url
      input.dispatchEvent(new Event('input', { bubbles: true }))
      await until(() => document.querySelector('.flux-sheet .btn-primary:enabled'))
      document.querySelector('.flux-sheet .btn-primary').click()
      await until(() => rows().length === 1)
      const tick = { id: job.id, status: 'downloading', downloaded: 42, size: 100,
        conns: 1, speed: 2, segments: [], paths: [] }
      stream.enqueue(new TextEncoder().encode('data: ' + JSON.stringify({name: 'progress', data: [tick]}) + '\n\n'))
      await until(() => rows()[0]?.textContent.includes('42%'))
      button('Dashboard').click()
      await until(() => document.querySelector('.transfer-hero'))
      await until(() => document.querySelector('.transfer-hero').textContent.includes('1 active connections'))
      button('Downloads').click()
      await until(() => rows().length === 1)
      jobs = [{ ...job, status: 'downloading', downloaded: 73 },
        { ...job, id: 'b', filename: 'missed.bin', status: 'paused' }]
      // Leave the stream open and silent while the engine keeps changing.
      await until(() => rows().length === 2 && rows()[0].textContent.includes('73%'))
      sessionStorage.jobs = JSON.stringify(jobs)
      location.reload()
    } else {
      await until(() => rows().length === 2)
      document.querySelector('[aria-label="Pause sample.bin"]').click()
      await until(() => document.querySelector('[aria-label="Resume sample.bin"]'))
      document.querySelector('.statuses button:nth-child(4)').click()
      document.querySelector('[aria-label="Resume sample.bin"]').click()
      await until(() => document.querySelector('[aria-label="Pause sample.bin"]'))
      await until(() => rows().length === 2)
      document.querySelector('[aria-label="Delete sample.bin"]').click()
      await until(() => document.querySelector('.btn-danger'))
      document.querySelector('.btn-danger').click()
      await until(() => rows().length === 1 && rows()[0].textContent.includes('missed.bin'))
      document.body.dataset.test = 'passed'
    }
  } catch (e) { document.body.dataset.error = String(e) }
}

const root = new URL('../dist/', import.meta.url)
const server = createServer(async (req, res) => {
  const path = new URL(req.url, 'http://127.0.0.1').pathname.slice(1)
  if (path && !/^assets\/[\w.-]+$/.test(path)) { res.writeHead(404).end(); return }
  const data = await readFile(new URL(path || 'index.html', root))
  res.setHeader('Content-Type', !path ? 'text/html' : path.endsWith('.js') ? 'text/javascript' : path.endsWith('.css') ? 'text/css' : 'application/octet-stream')
  res.end(path ? data : data.toString().replace('<head>', '<head><script>(' + scenario.toString() + ')()</script>'))
})
await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
const profile = await mkdtemp(join(tmpdir(), 'flux-sync-'))
try {
  const render = process.env.FLUX_RENDER_DIR
  if (render) {
    await mkdir(render, { recursive: true })
    const chrome = spawn(process.env.CHROME_PATH, ['--headless', '--disable-gpu', '--no-first-run',
      '--user-data-dir=' + profile, '--remote-debugging-port=0', 'about:blank'], { stdio: 'ignore', windowsHide: true })
    let socket
    async function waitFor(check) {
      for (let i = 0; i < 100; i++) {
        const result = await check()
        if (result) return result
        await new Promise(resolve => setTimeout(resolve, 100))
      }
      throw Error('Browser preview timed out')
    }
    try {
      const endpoint = await waitFor(async () => (await readFile(join(profile, 'DevToolsActivePort'), 'utf8').catch(() => '')).split('\n')[0])
      const pages = await (await fetch('http://127.0.0.1:' + endpoint + '/json/list')).json()
      socket = new WebSocket(pages.find(page => page.type === 'page').webSocketDebuggerUrl)
      await once(socket, 'open')
      let sequence = 0
      function send(method, params = {}) {
        const id = ++sequence
        return new Promise((resolve, reject) => {
          const callback = event => {
            const message = JSON.parse(event.data)
            if (message.id !== id) return
            socket.removeEventListener('message', callback)
            if (message.error) reject(Error(message.error.message))
            else resolve(message.result)
          }
          socket.addEventListener('message', callback)
          socket.send(JSON.stringify({ id, method, params }))
        })
      }
      for (const [screen, theme, active, width] of [
      ['Exit','dark',true,320], ['Exit','light',false,360],
      ['Navigation','dark',true,360], ['Still','light',true,320], ['MotionOff','dark',true,393],
      ['Startup','dark',false,320], ['Reconnect','light',true,360],
      ['About','dark',false,360], ['Licences','light',false,320], ['Notices','dark',false,393],
      ['Folders','dark',false,320], ['Organise','light',false,360],
      ['Stats','dark',true,320], ['Overview','light',true,360],
      ['Appearance','dark',false,360], ['Display','light',false,320], ['RestoreDisplay','light',false,393],
      ['Snackbar','dark',false,320], ['Keyboard','light',false,320],
      ['NoticeDial','dark',true,360], ['NoticeSheet','light',true,393],
      ['NoticeSelection','dark',true,320], ['NoticeNetwork','light',true,412],
      ['Swipe','dark',false,320], ['SwipeOff','light',false,393],
      ['SettingsEdit','dark',false,320],
      ['Categories','light',false,320], ['Custom','dark',false,360], ['CategoryReload','light',false,393], ['CategoryScroll','dark',false,320],
      ['Details','dark',true,320], ['Expanded','dark',true,320], ['Stopped','light',true,393], ['Finished','light',true,320], ['Retry','dark',true,412],
      ['Library','dark',false,320], ['Order','light',false,360], ['Many','light',false,412],
      ['Bulk','light',false,393], ['Selection','dark',false,320], ['Removal','dark',false,320], ['Editing','light',false,360],
      ['Dashboard', 'dark', false, 390], ['Dashboard', 'dark', true, 390],
      ['Downloads', 'dark', false, 390], ['Downloads', 'dark', true, 390],
      ['Network', 'dark', true, 390], ['Settings', 'dark', false, 390],
      ['Dashboard', 'light', true, 360], ['Network', 'light', true, 360],
      ['Settings', 'light', false, 360], ['Add', 'light', false, 360],
      ['Batch', 'dark', false, 360], ['Details', 'light', true, 360],
      ['Denied', 'light', false, 320], ['ResumeExisting', 'dark', false, 360],
      ['Conflict', 'dark', false, 320], ['Conflict', 'light', false, 393],
      ['Dial', 'dark', false, 320], ['Dial', 'light', true, 393],
      ]) {
        const name = [screen.toLowerCase(), theme, active ? 'active' : 'idle'].join('-')
        const url = 'http://127.0.0.1:' + server.address().port + '/?screen=' + screen + '&theme=' + theme + (active ? '&active' : '')
        await send('Emulation.setEmulatedMedia', { features: [
          { name: 'prefers-reduced-motion', value: screen==='Still' || (screen === 'Dial' && active) || screen === 'Retry' || screen === 'SwipeOff' || screen === 'CategoryReload' ? 'reduce' : 'no-preference' },
        ] })
        await send('Emulation.setDeviceMetricsOverride', { width, height: ['Keyboard','SettingsEdit','Navigation','Still','MotionOff'].includes(screen) ? 360 : 820, deviceScaleFactor: 1, mobile: true })
        await send('Page.navigate', { url })
        if (screen === 'Keyboard') {
          await waitFor(async () => (await send('Runtime.evaluate',{expression:"document.body?.dataset.keyboardClosed === 'true' || !!document.body?.dataset.error"})).result.value)
          await send('Emulation.setDeviceMetricsOverride', {width,height:820,deviceScaleFactor:1,mobile:true})
        }
        await waitFor(async () => {
          const { result } = await send('Runtime.evaluate', {
            expression: `location.href === ${JSON.stringify(url)} && document.body && { status: document.body.dataset.test, error: document.body.dataset.error, width: innerWidth,
              overflow: [...document.querySelectorAll('.scrollable,.sheet-header,.sheet-footer,.screen-scroll,.flux-toast,.details-sheet,.selection,.result-line,.flux-nav,.download-toolbar')].find(n => n.scrollWidth > n.clientWidth + 1)?.className }`,
            returnByValue: true,
          })
          if (result.value?.error) throw Error(name + ': ' + result.value.error)
          if (result.value?.status !== 'passed') return false
          if (result.value.overflow) throw Error(name+' overflow: '+result.value.overflow)
          assert.equal(result.value.width, width, name)
          return true
        })
        if (screen==='Licences') {
          const {result}=await send('Runtime.evaluate',{expression:"Array.from(document.querySelectorAll('.licence p'),p=>p.textContent).join(' ')"})
          const normalize = s=>s.replace(/\s+/g,' ').trim()
          assert.equal(normalize(result.value),normalize(await readFile(new URL('../../LICENSE',import.meta.url),'utf8')))
        }
        if (screen === 'Swipe') {
          const { result } = await send('Runtime.evaluate',{expression:"document.querySelector('.item').getBoundingClientRect().top+26"})
          await send('Emulation.setTouchEmulationEnabled',{enabled:true})
          for (const x of [235,210,180,125,90,0]) {
            await send('Input.dispatchTouchEvent',{type:x===235?'touchStart':x?'touchMove':'touchEnd',
              touchPoints:x?[{x,y:result.value}]:[]})
          }
          await send('Emulation.setTouchEmulationEnabled',{enabled:false})
          await waitFor(async () => (await send('Runtime.evaluate',{expression:"!!document.querySelector('.rail:not([inert]) .remove') && !document.querySelector('.details-sheet')"})).result.value)
          await new Promise(resolve => setTimeout(resolve,300))
        }
        const { data } = await send('Page.captureScreenshot', { format: 'png' })
        if (screen === 'Swipe') {
          await send('Runtime.evaluate',{expression:"document.querySelector('nav button:last-child').click()"})
          // Settings should still show the previously visited Gestures controls.
          await waitFor(async () => (await send('Runtime.evaluate',{expression:"!!document.querySelector('[aria-label=Gestures] input')"})).result.value)
          await send('Runtime.evaluate',{expression:"document.querySelector('[aria-label=Gestures] input').click()"})
        }
        await writeFile(join(render, name + '.png'), Buffer.from(data, 'base64'))
        console.log('Rendered ' + name)
      }
    } finally {
      socket?.close()
      const closed = once(chrome, 'close')
      chrome.kill()
      await closed
      await rm(join(profile, 'DevToolsActivePort'), { force: true })
    }
  }
  const { stdout } = await promisify(execFile)(process.env.CHROME_PATH, ['--headless', '--disable-gpu',
    '--no-first-run', '--user-data-dir=' + profile, '--virtual-time-budget=20000', '--dump-dom',
    'http://127.0.0.1:' + server.address().port + '/'], { timeout: 45000 })
  assert.match(stdout.match(/<body[^>]*(?:>(?![^<]*"))?/g)?.at(-1) ?? '', /data-test="passed"/)
  console.log('Passed add without SSE, silent-stream recovery, reload and resume from Paused filter')
} finally {
  server.close()
  await rm(profile, { recursive: true, force: true, maxRetries: 5 })
}
