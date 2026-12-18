import { useState } from 'react'
import {
  align,
  identity,
  type Catalog,
  type Frame,
  type Layers,
  type Point,
  type Transform,
  type Zone,
} from './model'
import { Chart } from './Chart'
import { Inspector } from './Inspector'

interface Props {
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
  const [variant, setVariant] = useState(0)
  const [transform, setTransform] = useState<Transform>(identity)
  const [editing, setEditing] = useState(false)
  const [joined, setJoined] = useState(false)
  const [picks, mark] = useState<Point[] | null>(null)
  const [problem, warn] = useState('')
  const [selected, select] = useState('')
  const [alpha, setAlpha] = useState(0.95)
  const [focus, setFocus] = useState<{ index: number } | null>(null)
  const layout = zone?.layouts[variant]
  const real = Boolean(!preview && (frame.tiles?.length || frame.player))
  const compare = Boolean(real && layout && layers.reference && !joined)
  const reset = () => {
    setTransform(identity)
    setEditing(false)
    setJoined(false)
    setAlpha(0.95)
    mark(null)
    warn('')
    setFocus(null)
  }
  const changeVariant = (n: number) => {
    setVariant(n)
    reset()
    select('')
    setLayers({ ...layers, reference: true })
  }
  const isNarrow = () => window.matchMedia('(max-width: 800px)').matches
  const onFocus = (index: number) => {
    setLayers({ ...layers, pins: true, reference: true })
    setFocus({ index })
    if (isNarrow()) close()
  }
  const toggle = (key: keyof Layers) => {
    if (key === 'reference') setEditing(false)
    if (key === 'reference' || key === 'measured') mark(null)
    setLayers({ ...layers, [key]: !layers[key] })
  }
  const startPair = () => {
    mark([])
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
    setTransform(result)
    setJoined(true)
    setFocus(null)
    setAlpha(0.5)
    mark(null)
  }
  const adjust = () => {
    setJoined(true)
    if (!joined) setAlpha(0.5)
    mark(null)
    setEditing(!editing)
    if (isNarrow()) close()
  }
  const separate = () => {
    setJoined(false)
    setAlpha(0.95)
    setEditing(false)
    mark(null)
  }
  const chart = {
    zone,
    layers,
    transform,
    setTransform,
    finish: () => setEditing(false),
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
  return (
    <div className={'workspace' + (show ? ' show' : '')}>
      <div className="maps">
        {picks ? (
          <div className="pairing">
            <span role="status">{problem || instructions[picks.length]}</span>
            {problem ? (
              <button onClick={() => warn('')}>重選</button>
            ) : (
              <button disabled={!picks.length} onClick={() => mark(picks.slice(0, -1))}>
                上一步
              </button>
            )}
            <button onClick={() => mark(null)}>取消</button>
          </div>
        ) : null}
        <div className={'charts' + (compare ? ' compare' : '')}>
          <Chart
            {...chart}
            frame={frame}
            preview={preview}
            layout={compare ? undefined : layout}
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
            setTransform={setTransform}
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
            startPair={startPair}
            separate={separate}
            reset={reset}
          />
        </>
      ) : null}
    </div>
  )
}
