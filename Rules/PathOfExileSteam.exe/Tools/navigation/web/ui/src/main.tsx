import { useEffect, useState, useRef } from 'react'
import { createRoot } from 'react-dom/client'
import { chapter, search, zoneName, type Frame, type Catalog, type Layers } from './model'
import { Icon, Rose } from './icons'
import { useMemory } from './useMemory'
import { Workspace } from './Workspace'
import { prepareCampaign } from './campaign'
import { Signal } from './Signal'

import './style.css'

const waiting: Frame = { at: 0, status: 'offline' }

function useLive() {
  const [frame, setFrame] = useState(waiting)
  useEffect(() => {
    let stopped = false,
      ws: WebSocket | undefined,
      retry: number,
      timeout: number
    function connect() {
      const socket = (ws = new WebSocket('ws://' + location.host + '/api/live'))
      const watchdog = () => {
        clearTimeout(timeout)
        timeout = window.setTimeout(() => {
          setFrame({ at: 0, status: 'disconnected' })
          socket.close()
        }, 4500)
      }
      watchdog()
      socket.onmessage = (e) => {
        if (stopped) return
        watchdog()
        const f: Frame = JSON.parse(e.data)
        setFrame((prev) => (prev.at === f.at && prev.status === f.status ? prev : f))
      }
      socket.onclose = () => {
        clearTimeout(timeout)
        if (!stopped) {
          setFrame({ at: 0, status: 'disconnected' })
          retry = window.setTimeout(connect, 2000)
        }
      }
    }
    connect()
    return () => {
      stopped = true
      ws?.close()
      clearTimeout(retry)
      clearTimeout(timeout)
    }
  }, [])
  return frame
}

function Picker({
  catalog,
  selected,
  choose,
  close,
}: {
  catalog: Catalog
  selected: string
  choose: (id: string) => void
  close: () => void
}) {
  const [query, setQuery] = useState('')
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    dialog.current?.showModal()
  }, [])
  return (
    <dialog
      ref={dialog}
      aria-label="選擇區域"
      onCancel={close}
      onClick={(e) => {
        if (e.target === dialog.current) close()
      }}
    >
      <div className="picker">
        <div className="row">
          <h2>劇情地圖</h2>
          <button aria-label="關閉" onClick={close}>
            <Icon name="close" />
          </button>
        </div>
        <input
          aria-label="搜尋區域"
          placeholder="搜尋區域、頭目或區域 ID"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <div className="results">
          <button onClick={() => choose('')} className="return">
            跟隨遊戲區域
            <Icon name="cross" />
          </button>
          {[1, 2, 3, 4, 5, 6].map((n) => {
            const items = search(catalog, query, n)
            return items.length ? (
              <section key={n}>
                <h3>{chapter(n)}</h3>
                {items.map(([id, z]) => (
                  <button key={id} onClick={() => choose(id)} aria-current={selected === id}>
                    <span>
                      {z.zh || z.name}
                      <small>{z.name}</small>
                    </span>
                    <small>{id}</small>
                  </button>
                ))}
              </section>
            ) : null
          })}
          <p className="none">沒有符合的區域</p>
        </div>
      </div>
    </dialog>
  )
}

function App() {
  const visit = useMemory(useLive())
  const live = visit.frame
  const [catalog, setCatalog] = useState<Catalog>({})
  const [failed, setFailed] = useState(false)
  const [picker, setPicker] = useState(false)
  const [manual, setManual] = useState('')
  const [show, setShow] = useState(() => window.innerWidth > 800)
  const [layers, setLayers] = useState<Layers>({ measured: true, reference: true, trail: true, pins: true })
  useEffect(() => {
    fetch('/api/campaign')
      .then((r) => {
        if (!r.ok) throw Error()
        return r.json()
      })
      .then(prepareCampaign)
      .then(setCatalog)
      .catch(() => setFailed(true))
    const media = window.matchMedia('(max-width: 800px)')
    const resize = () => setShow(!media.matches)
    media.addEventListener('change', resize)
    return () => media.removeEventListener('change', resize)
  }, [])
  const choose = (id: string) => {
    setManual(id)
    setPicker(false)
    if (id) setLayers((l) => ({ ...l, reference: true }))
    if (window.innerWidth <= 800) setShow(false)
  }
  const id = manual || live.area || ''
  const zone = catalog[id]
  const frame = manual ? waiting : live
  return (
    <main>
      <header>
        <div className="brand">
          <Rose />
          <strong>POE II</strong>
          <span>同步地圖</span>
        </div>
        <button className="area" onClick={() => setPicker(true)} aria-label="選擇區域" title={zone?.zh || id}>
          {zone ? <span>{chapter(zone.act)}</span> : null}
          <b>{zone?.name ?? zoneName(id)}</b>
          <Icon name="down" />
        </button>
        <Signal live={live} preview={Boolean(manual)} resume={() => choose('')} catalog={catalog} />
        <button className="panel" aria-label="事件與圖層" onClick={() => setShow(!show)} aria-expanded={show}>
          <Icon name="panel" size={32} />
        </button>
      </header>
      {failed ? <div role="alert">公開區域資料載入失敗，請重新整理。</div> : null}
      <Workspace
        key={manual ? 'preview-' + id : 'game-' + id + '-' + (frame.segment ?? 0) + '-' + visit.revision}
        visit={manual ? undefined : visit}
        frame={frame}
        zone={zone}
        preview={Boolean(manual)}
        show={show}
        close={() => setShow(false)}
        open={() => setShow(true)}
        catalog={catalog}
        choose={choose}
        layers={layers}
        setLayers={setLayers}
      />
      {picker ? (
        <Picker selected={id} catalog={catalog} choose={choose} close={() => setPicker(false)} />
      ) : null}
    </main>
  )
}
createRoot(document.getElementById('root')!).render(<App />)
