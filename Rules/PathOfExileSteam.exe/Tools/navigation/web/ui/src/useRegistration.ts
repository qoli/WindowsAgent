import { useEffect, useMemo, useRef, useState } from 'react'
import { entryPoint, waypoint, type Frame, type Catalog, type Zone } from './model'
import { hasTerrain, type Result } from './register'
import type { Input, Output } from './alignmentWorker'

type Status = Output | { kind: 'working' }
export function useRegistration(
  zone: Zone | undefined,
  frame: Frame,
  catalog: Catalog,
  enabled: boolean,
  pinned: number | null,
  attempt: number,
  initial?: Result,
) {
  const from = frame.from
  const references = useMemo(
    () =>
      zone?.layouts.flatMap((l, variant) =>
        (pinned === null || pinned === variant) && hasTerrain(l)
          ? [
              {
                variant,
                image: l.image!,
                waypoint: waypoint(l),
                size: l.size!,
                entrance: entryPoint(l, { from, status: 'reference', at: 0 }, zone, catalog),
              },
            ]
          : [],
      ) ?? [],
    [zone, catalog, from, pinned, attempt],
  )
  const gates = useMemo(() => {
    if (zone?.slug !== 'The_Halani_Gates') return
    const variant = zone.layouts.findIndex((l) => l.source === 'qutm' && waypoint(l))
    if (variant < 0 || (pinned !== null && pinned !== variant)) return
    return { variant, layout: zone.layouts[variant] }
  }, [zone, pinned])
  const [value, update] = useState<{ references: Input['references']; output: Status } | undefined>(() =>
    initial ? { references, output: { kind: 'matched', result: initial } } : undefined,
  )
  const submit = useRef<((f: Frame) => void) | null>(null)
  const active = enabled && (references.length > 0 || !!gates)
  useEffect(() => {
    if (!active) {
      update(undefined)
      return
    }
    let worker: Worker
    const failed = () => {
      submit.current = null
      worker?.terminate()
      update({ references, output: { kind: 'failed' } })
    }
    try {
      worker = new Worker(new URL('./alignmentWorker.ts', import.meta.url), { type: 'module' })
    } catch {
      failed()
      return
    }
    let busy = false,
      started = 0
    let last = -Infinity,
      interval = 3000
    let sampled: Frame['tiles'],
      lastRoute = '',
      lastPoint = ''
    worker.onmessage = ({ data }: MessageEvent<Output>) => {
      busy = false
      if (data.kind === 'failed') {
        failed()
        return
      }
      interval = Math.max(
        data.kind === 'matched' && data.result.strong ? 6500 : 3000,
        Math.min(15000, (performance.now() - started) * 4),
      )
      update({ references, output: data })
    }
    worker.onerror = failed
    worker.onmessageerror = failed
    submit.current = (f) => {
      const tiles = f.tiles
      const observed = f.waypoints?.length === 1 ? f.waypoints[0] : undefined
      const key = observed?.join(',') ?? ''
      if (
        busy ||
        !tiles?.length ||
        (key === lastPoint && f.at - last < interval) ||
        (sampled && document.hidden)
      )
        return
      const route =
        gates && observed
          ? [f.trailStarts, f.trail?.map((line) => line.length), f.trail?.at(-1)?.at(-1)].join('|')
          : ''
      if (
        key === lastPoint &&
        route === lastRoute &&
        sampled?.length === tiles.length &&
        tiles.every(
          (t, i) =>
            t.mask === sampled![i].mask &&
            t.origin[0] === sampled![i].origin[0] &&
            t.origin[1] === sampled![i].origin[1],
        )
      )
        return
      started = performance.now()
      busy = true
      last = f.at
      sampled = tiles
      lastPoint = key
      lastRoute = route
      worker.postMessage({
        references,
        tiles,
        trail: f.trail,
        trailStarts: f.trailStarts,
        observed,
        gates,
      } satisfies Input)
    }
    return () => {
      submit.current = null
      worker.onmessage = null
      worker.onerror = null
      worker.onmessageerror = null
      worker.terminate()
    }
  }, [active, references, gates])
  useEffect(() => {
    const send = () => submit.current?.(frame)
    send()
    document.addEventListener('visibilitychange', send)
    return () => document.removeEventListener('visibilitychange', send)
  }, [frame, active, references])
  if (!active) return null
  return value?.references === references ? value.output : ({ kind: 'working' } as const)
}
