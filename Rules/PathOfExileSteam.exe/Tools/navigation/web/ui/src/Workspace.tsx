import { useEffect, useRef, useState } from 'react'
import {
  align,
  around,
  alignPoint,
  projection,
  waypoint,
  identity,
  type Catalog,
  type Frame,
  type Layers,
  type Point,
  type Transform,
  type Zone,
} from './model'
import { canOverlay, hasTerrain } from './register'
import { combined as mapTrace, type Board } from './memory'
import type { useMemory } from './useMemory'
import { useRegistration } from './useRegistration'
import { Icon } from './icons'
import { Chart } from './Chart'
import { Inspector } from './Inspector'

interface Props {
  visit?: ReturnType<typeof useMemory>
  zone?: Zone
  frame: Frame
  show: boolean
  open: () => void
  close: () => void
  preview: boolean
  catalog: Catalog
  choose: (id: string) => void
  layers: Layers
  setLayers: (l: Layers) => void
}

const instructions = [
  '在實測圖選第一個地標',
  '在參考圖選同一個地標',
  '在實測圖選第二個地標',
  '在參考圖選第二個地標',
]

export function Workspace({
  visit,
  zone,
  frame,
  show,
  close,
  open,
  preview,
  catalog,
  choose,
  layers,
  setLayers,
}: Props) {
  const board = visit?.board
  const [relink, link] = useState<{ prior: Board; current?: Point }>()
  const [saved] = useState(() => board?.view)
  const [lock, setLock] = useState<Point | undefined>(saved?.lock)
  const [single, setSingle] = useState(false)
  const [attempt, retry] = useState(0)
  const beforePair = useRef<null | (() => void)>(null)
  const [chosen, chooseVersion] = useState<number | null>(saved?.chosen ?? null)
  const [manual, setManual] = useState<Transform | null>(saved?.manual ?? null)
  const [editing, setEditing] = useState(false)
  const [combined, setJoined] = useState<boolean | null>(saved?.combined ?? null)
  const [picks, mark] = useState<Point[] | null>(null)
  const [problem, warn] = useState('')
  const [selected, select] = useState('')
  const [opacity, setAlpha] = useState<number | null>(saved?.opacity ?? null)
  const [focus, setFocus] = useState<{ index: number } | null>(null)
  const real = Boolean(!preview && (frame.tiles?.length || frame.player))
  const fit = useRegistration(
    zone,
    frame,
    catalog,
    real && !manual,
    chosen,
    attempt,
    attempt === 0 ? saved?.result : undefined,
  )
  const result = fit?.kind === 'matched' ? fit.result : undefined
  const variant = chosen ?? result?.best.variant ?? 0
  const layout = zone?.layouts[variant]
  const auto = !!layout && (hasTerrain(layout) || !!result?.best.route || !!manual?.aspect)
  const wp = frame.waypoints?.length === 1 ? frame.waypoints[0] : undefined
  const publicWP = waypoint(layout)
  const suggested =
    result?.strong || result?.best.route || (zone?.slug !== 'The_Halani_Gates' && canOverlay(result))
  const working = fit?.kind === 'working' && !!frame.tiles?.length
  const joined = real && !working && (combined ?? (auto && (!!manual || !!suggested)))
  const compare = Boolean(real && layout && layers.reference && !joined && (combined === false || !auto))
  const overlay = joined && layers.reference
  const waiting = real && auto && !joined && !compare && layers.reference
  useEffect(() => {
    if (board && real && !picks && zone && layout)
      board.view = { chosen, manual, combined, opacity, result, lock }
  }, [board, real, picks, zone, layout, chosen, manual, combined, opacity, result, lock])
  const alpha = !overlay
    ? (opacity ?? 0.95)
    : (opacity ?? (result?.best.route ? 0.87 : result?.strong ? 0.67 : 0.51))
  const alternative =
    result && !result.strong && result.second && result.second.support >= 0.35 && result.second.score >= 0.36
      ? result.second
      : undefined
  const tryOther = () => {
    if (!alternative) return
    const other = zone?.layouts[alternative.variant]
    if (!other?.size) return
    chooseVersion(alternative.variant)
    setManual(alternative.transform)
    setJoined(true)
    setLock(alternative.anchored ? wp : undefined)
    setFocus(null)
    select('')
  }
  const transform = manual ?? result?.best.transform ?? identity
  const pivotLock = lock ?? (result?.best.anchored ? wp : undefined)
  const setTransform = (t: Transform) => {
    chooseVersion(variant)
    setAlpha(alpha)
    setManual(t)
    if (pivotLock) setLock(pivotLock)
  }
  const change = (patch: Partial<Pick<Transform, 'angle' | 'flip' | 'ratio'>>) => {
    const pivot = pivotLock ?? frame.player ?? frame.trail?.at(-1)?.at(-1)
    setTransform(pivot && joined ? around(transform, patch, pivot) : { ...transform, ...patch })
  }
  const hint =
    fit?.kind === 'working'
      ? '比對中'
      : result?.best.route
        ? '地標推估'
        : fit?.kind === 'failed'
          ? '比對失敗'
          : fit?.kind === 'insufficient'
            ? '未校準'
            : result?.strong
              ? result.best.anchored
                ? '傳送點對齊'
                : '自動疊合'
              : result
                ? '試疊'
                : '手動疊合'
  const reset = () => {
    retry((n) => n + 1)
    setManual(null)
    setLock(undefined)
    setSingle(false)
    setEditing(false)
    setJoined(null)
    setAlpha(null)
    mark(null)
    warn('')
    setFocus(null)
  }
  const resume = () => {
    chooseVersion(null)
    reset()
    setLayers({ ...layers, measured: true, reference: true })
  }
  const changeVariant = (n: number) => {
    chooseVersion(n)
    reset()
    select('')
    setLayers({ ...layers, reference: true })
  }
  const isNarrow = () => window.matchMedia('(max-width: 800px)').matches
  const onFocus = (index: number) => {
    if (waiting) setJoined(false)
    setLayers({ ...layers, pins: true, reference: true })
    setFocus({ index })
    if (isNarrow()) close()
  }
  const toggle = (key: keyof Layers) => {
    if (key === 'reference') setEditing(false)
    if (key === 'reference' || key === 'measured') mark(null)
    setLayers({ ...layers, [key]: !layers[key] })
  }
  const fixPoint = (actual: Point, source: Point) => {
    setTransform(alignPoint(transform, source, actual))
    setLock(actual)
    setJoined(true)
    setFocus(null)
    setAlpha(0.58)
    setLayers({ ...layers, measured: true, reference: true })
    mark(null)
    warn('')
    setEditing(true)
    beforePair.current = null
    if (isNarrow()) close()
  }
  const startPair = (one = false) => {
    if (one && wp && publicWP && layout) {
      fixPoint(wp, projection(layout, transform).mapPoint(publicWP))
      return
    }
    setSingle(one)
    beforePair.current = () => {
      setManual(manual)
      setLock(lock)
      chooseVersion(chosen)
      setJoined(combined)
      setAlpha(opacity)
      setLayers(layers)
      mark(null)
      warn('')
    }
    setTransform(transform)
    setLock(undefined)
    mark(one && wp ? [wp] : [])
    warn('')
    setJoined(false)
    setEditing(false)
    setAlpha(0.95)
    setLayers({ ...layers, measured: true, reference: true })
    close()
  }
  const pick = (point: Point) => {
    if (!picks) return
    const next = [...picks, point]
    if (single) {
      if (next.length === 1 && publicWP && layout) {
        fixPoint(point, projection(layout, transform).mapPoint(publicWP))
      } else if (next.length === 2) {
        fixPoint(next[0], next[1])
      } else mark(next)
      return
    }
    if (next.length < 4) {
      mark(next)
      return
    }
    const result = align(next, transform)
    if (!result) {
      warn('兩點距離太短或比例超出範圍，請重選第二組。')
      mark(picks.slice(0, 2))
      return
    }
    beforePair.current = null
    setTransform(result)
    setLock(undefined)
    setJoined(true)
    setFocus(null)
    setAlpha(0.5)
    mark(null)
  }
  const adjust = () => {
    setTransform(transform)
    setJoined(true)
    setAlpha(joined ? alpha : 0.58)
    mark(null)
    setEditing(!editing)
    if (isNarrow()) close()
  }
  const switchView = (next: boolean) => {
    setJoined(next)
    setAlpha(null)
    setLayers({ ...layers, measured: true, reference: true })
    setEditing(false)
    mark(null)
  }
  const chart = {
    zone,
    layers,
    transform,
    setTransform,
    finish: () => setEditing(false),
    lock: pivotLock,
    waitLabel: waiting
      ? working
        ? '比對中'
        : fit?.kind === 'failed'
          ? '比對失敗'
          : result
            ? '地形未吻合'
            : '等候地標'
      : undefined,
    historyLabel: visit?.prior
      ? '實測 · 待接回'
      : board?.method === 'waypoint'
        ? '傳送點接回'
        : board?.method === 'walls'
          ? '牆線接回'
          : board?.method === 'manual'
            ? '手動接回'
            : undefined,
    overlayLabel: overlay && (fit || manual) ? hint : undefined,
    alpha,
    focus,
    selected,
    select: (name: string) => {
      select(name)
      if (name) open()
    },
    choose,
    catalog,
    reveal: () => toggle('reference'),
  }
  const activeChart = (picks?.length ?? 0) % 2
  if (relink && visit?.prior === relink.prior) {
    const { current, prior } = relink
    const measured = {
      ...chart,
      overlayLabel: undefined,
      waitLabel: undefined,
      editing: false,
      preview: false,
      layers: { ...layers, measured: true, trail: true, pins: true, reference: false },
    }
    return (
      <div className="workspace">
        <div className="maps">
          <div className="pairing">
            <span role="status">{current ? '在上次實測圖點選同一位置' : '在本次實測圖點選共同地標'}</span>
            {current ? <button onClick={() => link({ prior })}>上一步</button> : null}
            <button onClick={() => link(undefined)}>取消</button>
          </div>
          <div className="charts compare">
            <Chart
              {...measured}
              key="now"
              frame={frame}
              historyLabel="本次實測"
              marks={current ? [current] : []}
              pick={current ? undefined : (p) => link({ prior, current: p })}
            />
            <Chart
              {...measured}
              key="previous"
              frame={{ status: 'previous', at: 0, ...mapTrace(prior) }}
              historyLabel="上次實測"
              marks={[]}
              pick={
                current
                  ? (p) => {
                      visit.reconnect(p, current)
                      link(undefined)
                    }
                  : undefined
              }
            />
          </div>
        </div>
      </div>
    )
  }
  return (
    <div className={'workspace' + (show ? ' show' : '')}>
      <div className="maps">
        {real && layout && !picks && !editing && layout.mode !== 'note' && layout.mode !== 'clue' ? (
          <div className="displayMode" role="group" aria-label="地圖顯示方式">
            <button
              aria-pressed={overlay && layers.measured}
              aria-label="疊圖顯示"
              disabled={working}
              onClick={() => switchView(true)}
            >
              <Icon name="layers" size={18} />
              {waiting ? '試疊' : '疊圖'}
            </button>
            <button aria-pressed={compare} aria-label="分開顯示" onClick={() => switchView(false)}>
              <Icon name="panel" size={18} />
              分開
            </button>
            {overlay && alternative ? (
              <button aria-label="試另一組疊圖" onClick={tryOther}>
                換一組
              </button>
            ) : overlay && manual && zone?.layouts.some(hasTerrain) ? (
              <button aria-label="重新自動疊圖" onClick={resume}>
                自動
              </button>
            ) : null}
            <button
              aria-label="微調參考圖"
              onClick={() => {
                setLayers({ ...layers, measured: true, reference: true })
                adjust()
              }}
            >
              微調
            </button>
          </div>
        ) : null}
        {picks ? (
          <div className="pairing">
            <span role="status">
              {problem ||
                (single
                  ? picks.length
                    ? wp
                      ? '在參考圖點選傳送點'
                      : '在參考圖選同一個地標'
                    : publicWP
                      ? '在實測圖點選傳送點'
                      : '在實測圖選地標'
                  : instructions[picks.length])}
            </span>
            {problem ? (
              <button onClick={() => warn('')}>重選</button>
            ) : (
              <button disabled={!picks.length || !!(single && wp)} onClick={() => mark(picks.slice(0, -1))}>
                上一步
              </button>
            )}
            <button onClick={() => beforePair.current?.()}>取消</button>
          </div>
        ) : null}
        <div className={'charts' + (compare ? ' compare' : '')}>
          <Chart
            {...chart}
            frame={frame}
            preview={preview}
            layout={compare || waiting ? undefined : layout}
            editing={editing}
            marks={picks?.filter((_, i) => i % 2 === 0)}
            pick={picks && !problem && activeChart === 0 ? pick : undefined}
          />
          {compare ? (
            <Chart
              {...chart}
              frame={{ status: 'reference', at: 0, from: frame.from }}
              preview={true}
              layout={layout}
              editing={false}
              marks={picks?.filter((_, i) => i % 2 === 1)}
              pick={picks && !problem && activeChart === 1 ? pick : undefined}
            />
          ) : null}
        </div>
      </div>
      {show ? (
        <>
          <button className="scrim" aria-label="關閉側欄" onClick={close} />
          <Inspector
            zone={zone}
            frame={frame}
            layers={layers}
            toggle={toggle}
            variant={variant}
            changeVariant={changeVariant}
            transform={transform}
            editing={editing}
            startEdit={adjust}
            alpha={alpha}
            setAlpha={setAlpha}
            preview={preview}
            focus={onFocus}
            selected={selected}
            select={select}
            catalog={catalog}
            choose={choose}
            real={real}
            joined={joined}
            startPair={() => startPair()}
            point={() => startPair(true)}
            reconnect={() => {
              if (visit?.prior) {
                link({ prior: visit.prior })
                close()
              }
            }}
            lock={lock}
            unlock={() => setLock(undefined)}
            visit={visit}
            waiting={waiting}
            fit={fit}
            pinned={chosen !== null}
            resume={resume}
            change={change}
            reset={reset}
          />
        </>
      ) : null}
    </div>
  )
}
