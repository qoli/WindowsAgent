import { add, distance, origin, sub, type Frame, type Transform, type Point } from './model.ts'
import type { Result } from './register.ts'

export const freshness = 10 * 60 * 1000
export type View = {
  chosen: number | null
  manual: Transform | null
  combined: boolean | null
  opacity: number | null
  result?: Result
  lock?: Point
}
type Trace = Pick<
  Frame,
  'bounds' | 'tiles' | 'trail' | 'trailStarts' | 'waypoints' | 'transitions' | 'beacons'
>
type Method = 'waypoint' | 'walls' | 'manual'
export interface Board {
  area: string
  id: number
  seen: number
  source: number
  delta: Point
  base?: Trace
  current: Trace
  method?: Method
  view?: View
}
export type Visit = { frame: Frame; board?: Board; prior?: Board }
export type MapState = Visit & { revision: number }

// V9 can keep the same segment through a long pause. Remount the controls
// when its saved map expires, even when the next frame has the same ID.
export function nextVisit(previous: MapState, next: Visit): MapState {
  return { ...next, revision: previous.revision + Number(previous.board !== next.board) }
}

function unique(points: Point[]) {
  const merged: Point[] = []
  for (const p of points) if (!merged.some((q) => distance(q, p) <= 8)) merged.push(p)
  return merged
}
function trace(f: Trace, delta: Point): Trace {
  const shift = (p: Point) => add(p, delta)
  return {
    bounds: f.bounds?.map(shift),
    tiles: f.tiles?.map((t) => ({ origin: shift(t.origin), mask: t.mask })),
    // Never bridge the gap between two distinct runs.
    trail: f.trail?.map((line) => line.map(shift)),
    waypoints: f.waypoints?.map(shift),
    transitions: f.transitions?.map(shift),
    beacons: f.beacons?.map(shift),
  }
}
export function combined(b: Board): Trace {
  const { base, current } = b
  if (!base) return current
  // Keep the per-map history bounded like the producer even after many
  // returns. Repeated identical observations need only one rendered tile.
  const tiles = [
    ...new Map(
      [...(base.tiles ?? []), ...(current.tiles ?? [])].map((t) => [t.origin.join(',') + ':' + t.mask, t]),
    ).values(),
  ].slice(-512)
  const points = (k: 'waypoints' | 'transitions' | 'beacons') =>
    unique([...(base[k] ?? []), ...(current[k] ?? [])]).slice(-96)
  const trail = [...(base.trail ?? []), ...(current.trail ?? [])]
  const skip = Math.max(0, trail.length - 512)
  const starts = [...(base.trailStarts ?? [0]), base.trail?.length ?? 0]
  return {
    bounds: [...(base.bounds ?? []), ...(current.bounds ?? [])],
    tiles,
    trail: trail.slice(skip),
    trailStarts: [...new Set(starts.filter((i) => i < trail.length).map((i) => Math.max(0, i - skip)))],
    waypoints: points('waypoints'),
    transitions: points('transitions'),
    beacons: points('beacons'),
  }
}

function display(f: Frame, b: Board): Frame {
  if (!b.base) return f
  return {
    ...f,
    ...combined(b),
    segment: b.id,
    from: undefined,
    player: f.player ? add(f.player, b.delta) : undefined,
    doors: f.doors?.map((p) => add(p, b.delta)),
  }
}

// A visit holds typed map geometry only. No player, direction, timestamped
// game log, future action or stale observation may become live on return.
export class MapMemory {
  private boards: Board[] = []
  private lastAt = 0
  expire(now: number) {
    this.boards = this.boards.filter((b) => now >= b.seen && now - b.seen < freshness)
  }
  clear(area: string) {
    this.boards = this.boards.filter((b) => b.area !== area)
    this.lastAt = 0
  }
  snapshot(now: number) {
    this.expire(now)
    return JSON.stringify(this.boards)
  }
  load(raw: string, now: number) {
    const rows: Board[] = JSON.parse(raw)
    this.boards = rows.filter((b) => b.area && b.source && b.id && b.current && Array.isArray(b.delta))
    this.expire(now)
  }
  visit(f: Frame, now: number): Visit {
    this.expire(now)
    const { area, segment } = f
    if (!area || !segment) return { frame: f }
    let b = this.boards.find((b) => b.area === area && b.source === segment)
    const live = f.status === 'live' && !!f.player
    if (live && f.at !== this.lastAt) {
      this.lastAt = f.at
      if (!b) {
        b = { area, id: segment, source: segment, seen: now, current: {}, delta: origin }
        this.boards.push(b)
      }
      b.seen = now
      // A waypoint can become visible well after wall overlap was found.
      // Correct this visit's origin only. The saved calibration stays fixed.
      if (b.method === 'walls' && b.base?.waypoints?.length === 1 && f.waypoints?.length === 1) {
        b.delta = sub(b.base.waypoints[0], f.waypoints[0])
        b.method = 'waypoint'
      }
      b.current = trace(f, b.delta)
    }
    if (!b) return { frame: f }
    if (!live || b.base) return { frame: display(f, b), board: b }
    // Prefer a common *identified* waypoint, even if a brief intervening
    // visit ended without enough wall evidence to restore that map.
    const older = this.boards
      .filter((p) => p.area === area && p !== b && p.id < b!.id)
      .sort((a, b) => b.seen - a.seen)
    if (f.waypoints?.length === 1) {
      for (const prior of older) {
        const wp = combined(prior).waypoints
        if (wp?.length === 1) return this.join(f, prior, sub(wp[0], f.waypoints[0]), 'waypoint', now)
      }
    }
    // A short unmatched stop should not displace a larger saved map.
    const prior = older.sort(
      (a, b) =>
        Number(!!b.view?.manual) - Number(!!a.view?.manual) ||
        (b.current.tiles?.length ?? 0) - (a.current.tiles?.length ?? 0),
    )[0]
    return { frame: display(f, b), board: b, prior }
  }
  join(f: Frame, prior: Board, delta: Point, method: Method, now: number): Visit {
    this.expire(now)
    const current = this.boards.find((b) => b.source === f.segment && b.area === f.area)
    if (
      !current ||
      current.base ||
      !this.boards.includes(prior) ||
      prior.area !== f.area ||
      prior.id >= current.id ||
      !f.player ||
      f.status !== 'live'
    )
      return this.visit(f, now)
    const base = combined(prior)
    const restored: Board = {
      area: prior.area,
      id: prior.id,
      source: current.source,
      delta,
      base,
      method,
      seen: current.seen,
      current: trace(f, delta),
      view: prior.view,
    }
    this.boards = this.boards.filter((b) => b !== prior && b !== current)
    this.boards.push(restored)
    return { frame: display(f, restored), board: restored }
  }
}
