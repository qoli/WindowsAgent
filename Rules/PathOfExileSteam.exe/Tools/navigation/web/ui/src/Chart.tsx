import { useEffect, useLayoutEffect, useRef, useState, type PointerEvent } from 'react'
import { Connections } from './Connections'
import { Icon, Rose } from './icons'
import {
  add,
  cameraBounds,
  entryPoint,
  clamp,
  identity,
  distance,
  matches,
  origin,
  pinName,
  projection,
  scale,
  sub,
  type Catalog,
  type Frame,
  type Layers,
  type Layout,
  type Point,
  type Transform,
  type Zone,
} from './model'

interface Props {
  marks?: Point[]
  pick?: (pt: Point) => void
  zone?: Zone
  frame: Frame
  preview: boolean
  layers: Layers
  layout?: Layout
  transform: Transform
  setTransform: (t: Transform) => void
  editing: boolean
  finish: () => void
  alpha: number
  focus: { index: number } | null
  selected: string
  select: (name: string) => void
  catalog: Catalog
  choose: (id: string) => void
  reveal: () => void
}
type Camera = { mode: 'fit' | 'follow' | 'free'; center: Point; zoom: number }
const initial: Camera = { mode: 'fit', center: origin, zoom: 1 }

function Reference({
  layout: l,
  base,
  t,
  alpha,
}: {
  layout: Layout
  base: Point
  t: Transform
  alpha: number
}) {
  const path = (points: Point[]) => points.map((p) => p.join(',')).join(' ')
  const flip = t.flip ? -1 : 1
  const framed = l.mode === 'layout' || l.mode === 'sample'
  const replace = l.pins.filter(
    ([idx, kind]) => l.replacements?.[idx] || kind === 'start' || l.image?.startsWith('g1_2-'),
  )
  const border = framed ? 4 : 0

  return (
    <g
      className="reference"
      opacity={alpha}
      transform={
        'translate(' +
        t.offset +
        ') rotate(' +
        t.angle +
        ') scale(' +
        [flip * t.ratio, t.ratio] +
        ') translate(' +
        scale(base, -1) +
        ')'
      }
    >
      {l.image && l.size ? (
        <>
          <defs>
            <mask
              id="source-mask"
              maskUnits="userSpaceOnUse"
              x="0"
              y="0"
              width={l.size[0]}
              height={l.size[1]}
            >
              <rect
                x={border}
                y={border}
                width={l.size[0] - 2 * border}
                height={l.size[1] - 2 * border}
                fill="white"
              />
              {replace.map(([idx, kind]) => {
                const [x, y] = l.points[idx],
                  radius = l.replacements?.[idx] ?? (kind === 'start' ? 22 : 31)
                return (
                  <rect
                    key={idx}
                    x={x - radius}
                    y={y - radius}
                    width={radius * 2}
                    height={radius * 2}
                    fill="black"
                  />
                )
              })}
            </mask>
            <filter id="gold" colorInterpolationFilters="sRGB">
              <feColorMatrix type="matrix" values="1.08 0 0 0 0  0 .84 0 0 0  0 0 .56 0 0  0 0 0 1 0" />
            </filter>
          </defs>
          <image
            width={l.size[0]}
            height={l.size[1]}
            mask="url(#source-mask)"
            filter={framed ? 'url(#gold)' : undefined}
            href={'/decoder/' + l.image}
          />
        </>
      ) : null}
      {l.outline ? <polygon points={path(l.outline)} className="edge" fill="url(#hatch)" /> : null}
      {l.edges.map(([a, b], i) => (
        <polyline key={i} points={path([l.points[a], l.points[b]])} className="edge" fill="none" />
      ))}
      {!l.image ? l.points.map(([x, y], i) => <circle key={i} cx={x} cy={y} r={6} fill="#deb471" />) : null}
    </g>
  )
}

export function Chart(p: Props) {
  const { frame: f, layout, layers, transform: t, editing } = p
  const [camera, setCamera] = useState<Camera>(initial)
  const [size, setSize] = useState<Point>([960, 740])
  const element = useRef<HTMLDivElement>(null)
  const press = useRef<Point | null>(null)
  const touches = useRef(new Map<number, Point>())
  const [w, h] = size
  const ref = layers.reference ? layout : undefined
  const anchor = entryPoint(ref, f, p.zone, p.catalog)
  const overlay = ref && projection(ref, t, anchor)
  const extent = cameraBounds(f, overlay?.box)
  const canNavigate = Boolean(ref || f.player || f.tiles?.length)
  const fit = clamp(Math.min((w - 58) / extent.w, (h - 113) / extent.h), 0.04, 6)
  const zoom = camera.mode === 'fit' ? fit : camera.zoom
  const center =
    camera.mode === 'fit'
      ? extent.center
      : camera.mode === 'follow'
        ? (f.player ?? f.trail?.at(-1)?.at(-1) ?? camera.center)
        : camera.center
  const middle: Point = [w / 2, h / 2 - (camera.mode === 'fit' ? 19 : 0)]
  const offset = sub(middle, scale(center, zoom))
  const screen = (v: Point) => add(offset, scale(v, zoom))
  const world = (v: Point) => scale(sub(v, offset), 1 / zoom)
  const zoomAt = (factor: number, at: Point = middle) => {
    if (!canNavigate) return
    if (editing) {
      p.setTransform({ ...t, ratio: clamp(t.ratio * factor, 0.1, 8) })
      return
    }
    const z = clamp(zoom * factor, 0.04, 12)
    const c = add(world(at), scale(sub([w / 2, h / 2], at), 1 / z))
    setCamera({ mode: camera.mode === 'follow' && at === middle ? 'follow' : 'free', center: c, zoom: z })
  }
  const drag = (delta: Point) => {
    if (editing) p.setTransform({ ...t, offset: add(t.offset, scale(delta, 1 / zoom)) })
    else
      setCamera({
        mode: 'free',
        zoom,
        center: sub(center, scale(add(delta, sub(middle, [w / 2, h / 2])), 1 / zoom)),
      })
  }
  useLayoutEffect(() => {
    const el = element.current!
    const ob = new ResizeObserver(() => setSize([el.clientWidth, el.clientHeight]))
    ob.observe(el)
    return () => ob.disconnect()
  }, [])
  useEffect(() => {
    setCamera(initial)
  }, [layout])
  useEffect(() => {
    if (p.focus && overlay?.points[p.focus.index])
      setCamera({ mode: 'free', center: overlay.points[p.focus.index], zoom: Math.max(fit * 1.42, 0.75) })
  }, [p.focus])
  useEffect(() => {
    if (editing) setCamera({ mode: 'free', center, zoom })
  }, [editing])
  useEffect(() => {
    const el = element.current!
    function onWheel(e: WheelEvent) {
      e.preventDefault()
      const r = el.getBoundingClientRect()
      zoomAt(Math.exp(clamp(-e.deltaY * 0.002, -0.4, 0.4)), [e.clientX - r.left, e.clientY - r.top])
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  })
  function onDown(e: PointerEvent<HTMLDivElement>) {
    if (!canNavigate || e.button !== 0 || (e.target as Element).closest('button,input,a,.connections')) return
    e.currentTarget.setPointerCapture(e.pointerId)
    press.current = p.pick && !touches.current.size ? [e.clientX, e.clientY] : null
    touches.current.set(e.pointerId, [e.clientX, e.clientY])
  }
  function onMove(e: PointerEvent<HTMLDivElement>) {
    const points = touches.current
    const prev = points.get(e.pointerId)
    if (!prev) return
    const now: Point = [e.clientX, e.clientY]
    if (press.current && distance(now, press.current) < 5) return
    press.current = null
    points.set(e.pointerId, now)
    if (points.size === 1) drag(sub(now, prev))
    if (points.size === 2) {
      const other = [...points.entries()].find(([id]) => id !== e.pointerId)![1]
      const box = e.currentTarget.getBoundingClientRect()
      zoomAt(
        distance(now, other) / Math.max(1, distance(prev, other)),
        sub(scale(add(now, other), 0.5), [box.left, box.top]),
      )
    }
  }
  const cancel = (e: PointerEvent) => {
    press.current = null
    touches.current.delete(e.pointerId)
  }
  const up = (e: PointerEvent<HTMLDivElement>) => {
    if (press.current && p.pick && touches.current.size === 1 && touches.current.has(e.pointerId)) {
      const r = e.currentTarget.getBoundingClientRect()
      p.pick(world([e.clientX - r.left, e.clientY - r.top]))
    }
    cancel(e)
  }
  const picked = p.zone?.events.find((e) => e.name === p.selected)
  const used: Point[] = []
  const angle = f.aim ? (Math.atan2(f.aim[1], f.aim[0]) * 180) / Math.PI + 90 : 0
  const observed = [
    ...(f.transitions ?? []).map((v) => ({ v, type: 'exit' as const, title: '疑似出入口' })),
    ...(f.beacons ?? []).map((v) => ({ v, type: 'beacon' as const, title: '藍色標記' })),
    ...(f.doors ?? []).map((v) => ({ v, type: 'event' as const, title: '門' })),
  ]
  const blank = !p.preview && !canNavigate
  const observedWorld: Point[] = []
  const observedAt: Point[] = f.player ? [screen(f.player)] : []
  const hint =
    ref &&
    (f.status === 'reference' ? '公開參考' : p.preview ? '參考' : t !== identity ? '手動參考' : '未校準')
  const marker = (kind: (typeof observed)[number]['type'], v: Point, title: string, i: number) => {
    const [left, top] = screen(v)
    if (
      left < 0 ||
      top < 0 ||
      left > w ||
      top > h ||
      used.some((p) => distance(p, [left, top]) < 35) ||
      observedWorld.some((p) => distance(p, v) < 28) ||
      observedAt.some((p) => distance(p, [left, top]) < 32)
    )
      return null
    observedAt.push([left, top])
    observedWorld.push(v)
    return (
      <span key={i} title={title} aria-label={title} className={'observed ' + kind} style={{ left, top }}>
        <Icon name={kind} size={17} />
      </span>
    )
  }

  return (
    <div
      className={
        'chart' +
        (editing ? ' editing' : '') +
        (p.marks ? ' pairing-map' : '') +
        (p.pick ? ' point-target' : '')
      }
      ref={element}
      onPointerDown={onDown}
      onPointerMove={onMove}
      onPointerUp={up}
      onPointerCancel={cancel}
      onLostPointerCapture={cancel}
    >
      <svg
        width="100%"
        height="100%"
        className="map"
        aria-label={p.preview ? '公開參考圖' : 'V9 同步地圖'}
        role="img"
      >
        {ref?.outline ? (
          <defs>
            <pattern
              id="hatch"
              width="12"
              height="12"
              patternUnits="userSpaceOnUse"
              patternTransform="rotate(45)"
            >
              <path d="M0 0V12" stroke="#d5ad66" opacity=".4" />
            </pattern>
          </defs>
        ) : null}
        <g transform={'translate(' + offset + ') scale(' + zoom + ')'}>
          {overlay && ref ? <Reference layout={ref} base={overlay.base} t={t} alpha={p.alpha} /> : null}
          {layers.measured
            ? f.tiles?.map((tile) => (
                <image
                  className="terrain"
                  key={tile.origin.join()}
                  x={tile.origin[0]}
                  y={tile.origin[1]}
                  width="256"
                  height="256"
                  href={'data:image/png;base64,' + tile.mask}
                />
              ))
            : null}
          {layers.trail
            ? f.trail?.map((line, i) =>
                line.length > 1 ? <polyline key={i} points={line.join(' ')} className="track" /> : null,
              )
            : null}
        </g>
        {f.player ? (
          <g
            className={'player ' + (f.mode === 'RETURN' ? 'back' : '')}
            transform={'translate(' + screen(f.player) + ') rotate(' + angle + ')'}
          >
            <circle r="31" fill="currentColor" opacity=".07" />
            <circle r="22" fill="currentColor" opacity=".13" />
            {f.aim ? (
              <path
                d="M0-17 12 12 0 7 -12 12Z"
                fill={f.shape === 'solid' ? 'currentColor' : '#102128'}
                stroke="currentColor"
                strokeWidth="2"
              />
            ) : (
              <>
                <circle r="10" fill="#041216" stroke="currentColor" strokeWidth="2" />
                <circle r="5" fill="currentColor" />
              </>
            )}
          </g>
        ) : null}
      </svg>
      {layers.pins && overlay && ref
        ? ref.pins.map(([idx, kind, text], i) => {
            const [x, y] = screen(overlay.points[idx])
            if (x < -15 || y < -15 || x > w + 15 || y > h + 15) return null
            const selected = picked && matches(picked, kind, text, p.zone)
            const event = p.zone?.events.find((e) => matches(e, kind, text, p.zone))
            const name =
              kind === 'start' && p.zone?.slug === 'Clearfell' && w >= 560
                ? 'Clearfell Encampment'
                : event && text === '頭目'
                  ? event.zh || event.name.split(',')[0]
                  : pinName(text)
            const compact =
              !selected &&
              (used.some((v) => Math.abs(v[1] - y) < 42 && Math.abs(v[0] - x) < 135) ||
                (w < 480 && kind === 'beacon') ||
                (ref.pins.length > 10 && !event))
            used.push([x, y])
            const tag = (
              <>
                <Icon name={event?.kind === 'chest' ? 'chest' : kind} size={21} />
                {compact ? null : name}
              </>
            )
            const maxLabel = Math.min(w - 28, Math.max(w - x, x) - 5, 246)
            const swap = x > w * 0.68 || (x > w * 0.5 && w - x < maxLabel)
            const cls =
              'pin ' + kind + (selected ? ' selected' : '') + (swap ? ' left' : '') + (y < 70 ? ' below' : '')
            const style = { left: x, top: y, maxWidth: Math.max(40, maxLabel) }
            return event ? (
              <button
                className={cls}
                key={i}
                title={'參考 · ' + name}
                aria-label={'參考 · ' + name}
                style={style}
                onClick={() => p.select(selected && window.innerWidth > 800 ? '' : event.name)}
              >
                {tag}
              </button>
            ) : (
              <span key={i} title={'參考 · ' + name} className={cls} style={style}>
                {tag}
              </span>
            )
          })
        : null}
      {layers.pins ? observed.map(({ v, type, title }, i) => marker(type, v, title, i)) : null}
      {p.preview && layout && !layers.reference ? (
        <div className="empty">
          <button className="link" onClick={p.reveal}>
            顯示公開地形
          </button>
        </div>
      ) : null}
      {p.preview && p.zone && !layout ? (
        <Connections zone={p.zone} catalog={p.catalog} choose={p.choose} />
      ) : null}
      {blank ? (
        <div className="empty">
          <Rose />
          <h2>{f.status === 'hidden' ? '等待小地圖重新出現' : '等待遊戲畫面'}</h2>
          {f.status === 'hidden' ? <p>關閉遊戲內的大地圖或傳送介面後，V9 會自動定位。</p> : null}
          {f.status === 'paused' ? <p>請將遊戲切回前景，使用 2560 × 1440 全螢幕。</p> : null}
          <button className="link" onClick={() => p.choose('G1_2')}>
            預覽第一章 · Clearfell <Icon name="next" size={16} />
          </button>
        </div>
      ) : null}
      {p.marks?.map((pt, i) => {
        const [left, top] = screen(pt)
        return (
          <span className="correspondence" key={i} style={{ left, top }}>
            {i + 1}
          </span>
        )
      })}
      {canNavigate && f.status !== 'reference' ? (
        <div className="north" aria-hidden="true">
          N<Rose />
        </div>
      ) : null}
      {editing ? (
        <div className="editnote">
          拖曳移動參考圖，滾輪或雙指調整比例<button onClick={p.finish}>完成</button>
        </div>
      ) : null}
      {canNavigate ? (
        <div className="toolbar">
          {!p.preview ? (
            <button
              className="follow"
              aria-label="跟隨玩家"
              aria-pressed={camera.mode === 'follow'}
              disabled={!f.player || editing || !!p.marks}
              onClick={() =>
                setCamera(
                  camera.mode === 'follow'
                    ? { mode: 'free', center, zoom }
                    : { mode: 'follow', center, zoom: Math.max(zoom, 1.35) },
                )
              }
            >
              <Icon name="cross" size={24} />
              <span>跟隨玩家</span>
            </button>
          ) : null}
          <button aria-label="放大" onClick={() => zoomAt(1.3)}>
            <Icon name="plus" />
          </button>
          <button aria-label="縮小" onClick={() => zoomAt(1 / 1.3)}>
            <Icon name="minus" />
          </button>
          <button
            aria-label="顯示全圖"
            onClick={() => {
              p.finish()
              setCamera(initial)
            }}
          >
            <Icon name="fit" />
          </button>
        </div>
      ) : null}
      {ref || (!p.preview && layers.measured && f.tiles?.length) ? (
        <div className="legend">
          {!p.preview && layers.measured && f.tiles?.length ? <span>實測</span> : null}
          {ref ? <span className="ref">{hint}</span> : null}
        </div>
      ) : null}
    </div>
  )
}
