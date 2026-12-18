import { useLayoutEffect, useEffect, useReducer, useRef, useState } from 'react'
import { MapMemory, combined, nextVisit } from './memory'
import { sub, type Frame, type Point } from './model'
import type { Request } from './revisitWorker'

const storage = 'v9:maps:1'
function open() {
  const m = new MapMemory()
  try {
    const raw = sessionStorage.getItem(storage)
    sessionStorage.removeItem(storage)
    if (raw) m.load(raw, Date.now())
  } catch {
    /* A private tab may have storage disabled. The in-memory map still works. */
  }
  return m
}

export function useMemory(raw: Frame) {
  const [memory] = useState(open)
  const [visit, set] = useReducer(nextVisit, { frame: raw, revision: 0 })
  const latest = useRef(raw)
  const attempt = useRef<((f: Frame) => void) | null>(null)
  const [failure, setFailure] = useState(false)
  useEffect(() => {
    const save = () => {
      try {
        sessionStorage.setItem(storage, memory.snapshot(Date.now()))
      } catch {
        /* Keep this tab's memory if storage is unavailable. */
      }
    }
    window.addEventListener('pagehide', save)
    return () => window.removeEventListener('pagehide', save)
  }, [memory])
  useLayoutEffect(() => {
    latest.current = raw
    set(memory.visit(raw, Date.now()))
  }, [memory, raw])
  const { prior, board } = visit
  useEffect(() => {
    setFailure(false)
    if (!prior || !board) return
    const old = combined(prior).tiles
    if (!old?.length) return
    let worker: Worker
    try {
      worker = new Worker(new URL('./revisitWorker.ts', import.meta.url), { type: 'module' })
    } catch {
      setFailure(true)
      return
    }
    let busy = false,
      last = -Infinity
    let sampled: Frame['tiles']
    const stop = () => {
      attempt.current = null
      worker.onmessage = null
      worker.onerror = null
      worker.terminate()
    }
    const failed = () => {
      stop()
      setFailure(true)
    }
    worker.onerror = failed
    worker.onmessageerror = failed
    worker.onmessage = ({ data }: MessageEvent<{ failed?: boolean; shift?: Point }>) => {
      busy = false
      if (data.failed) {
        failed()
        return
      }
      const f = latest.current
      if (!data.shift || !f.player || board.source !== f.segment || board.area !== f.area) return
      set(memory.join(f, prior, data.shift, 'walls', Date.now()))
    }
    attempt.current = (f) => {
      if (busy || !f.player || !f.tiles?.length || f.at - last < 3000 || f.segment !== board.source) return
      if (
        sampled?.length === f.tiles.length &&
        f.tiles.every(
          (t, i) =>
            sampled![i].mask === t.mask &&
            sampled![i].origin[0] === t.origin[0] &&
            sampled![i].origin[1] === t.origin[1],
        )
      )
        return
      sampled = f.tiles
      busy = true
      last = f.at
      worker.postMessage({ old, fresh: f.tiles } satisfies Request)
    }
    return stop
  }, [memory, prior, board])
  useEffect(() => attempt.current?.(raw), [prior, board, raw])
  const clear = () => {
    if (!raw.area) return
    memory.clear(raw.area)
    set(memory.visit(raw, Date.now()))
  }
  const reconnect = (previous: Point, current: Point) => {
    if (prior && latest.current.player && latest.current.segment === board?.source) {
      set(memory.join(latest.current, prior, sub(previous, current), 'manual', Date.now()))
    }
  }
  return { ...visit, clear, reconnect, failure }
}
