// The Halani Gates has a winding, unbranched public route with an explicit
// waypoint. Fit its turns to a traversed path only when the terrain example
// does not agree. This yields an approximate route, never a wall match.
import {
  add,
  bounds,
  distance,
  rotate,
  sub,
  waypoint,
  type Layout,
  type Point,
  type Transform,
} from './model.ts'
import type { Result } from './register.ts'

function deviation([x, y]: Point, [a, b]: Point, [c, d]: Point) {
  const u = c - a,
    v = d - b
  const along = Math.max(0, Math.min(1, ((x - a) * u + (y - b) * v) / (u * u + v * v || 1)))
  return (x - a - along * u) ** 2 + (y - b - along * v) ** 2
}

export function gatesRoute(
  layout: Layout,
  variant: number,
  wp: Point | undefined,
  trail: Point[][] = [],
  starts: number[] = [],
): Result | null {
  if (!wp || starts.length < 2) return fitRoute(layout, variant, wp, trail)
  // A detour on one visit should not drown out a well-traversed route on
  // another. The visits already share a measured coordinate system.
  const visits = starts.flatMap((from, i) => {
    const fit = fitRoute(layout, variant, wp, trail.slice(from, starts[i + 1]))
    return fit ? [fit] : []
  })
  if (!visits.length) return fitRoute(layout, variant, wp, trail)
  const best = visits.sort((a, b) => b.best.score - a.best.score)[0]
  const t = best.best.transform
  const differs = (a: number, b: number) => Math.max(a, b) > 1.25 * Math.min(a, b)
  for (const visit of visits) {
    const p = visit.best.transform
    if (
      p.angle !== t.angle ||
      p.flip !== t.flip ||
      differs(p.ratio, t.ratio) ||
      differs(p.ratio * (p.aspect ?? 1), t.ratio * (t.aspect ?? 1))
    )
      return null
  }
  return best
}

function fitRoute(layout: Layout, variant: number, wp: Point | undefined, trail: Point[][]): Result | null {
  const pin = waypoint(layout)
  if (!pin || !wp || layout.source !== 'qutm' || layout.edges.length !== 6) return null
  const unique = new Map<string, Point>()
  for (const line of trail)
    for (const p of line) {
      if (line.length < 2) continue
      unique.set(Math.round(p[0] / 36) + ',' + Math.round(p[1] / 36), sub(p, wp))
    }
  const samples = [...unique.values()]
  const range = bounds(samples)
  const span = Math.max(range.w, range.h)
  if (samples.length < 24 || span < 600 || Math.min(range.w, range.h) < 350) return null
  const path = samples.filter((_, i) => i % Math.ceil(samples.length / 120) === 0)
  const source = layout.points.map((p) => sub(p, pin))
  const base = sub(bounds(layout.points).center, pin)
  const tolerance = Math.min(135, span * 0.095)
  const matches = []
  for (const flip of [false, true])
    for (const angle of [0, 90, 180, 270]) {
      const pose: Transform = { angle, flip, ratio: 1, offset: [0, 0] }
      const rotated = source.map((p) => rotate(p, pose))
      let score = -1,
        support = 0,
        sx = 1,
        sy = 1
      // Qutm stores fractions of the diagram width and height. Solve both
      // scales here. A photographic wall template always uses a uniform scale.
      for (const step of [0.25, 0.05, 0.01]) {
        const x0 = step === 0.25 ? 2.25 : sx,
          y0 = step === 0.25 ? 2.25 : sy
        const n = step === 0.25 ? 7 : 4
        for (let ix = -n; ix <= n; ix++)
          for (let iy = -n; iy <= n; iy++) {
            const x = x0 + ix * step,
              y = y0 + iy * step
            if (Math.min(x, y) < 0.45 || Math.max(x, y) > 2 * Math.min(x, y)) continue
            const points = rotated.map(([u, v]) => [u * x, v * y] as Point)
            let loss = 0,
              hits = 0
            for (const p of path) {
              let d2 = Infinity
              for (const [a, b] of layout.edges) d2 = Math.min(d2, deviation(p, points[a], points[b]))
              const error = Math.sqrt(d2) / tolerance
              if (error < 1) hits++
              loss += Math.min(1.5, error)
            }
            const extent = Math.max(...points.map((p) => distance(p, [0, 0])))
            if (extent > 1.7 * span || extent < 0.77 * span) continue
            const fit = 1 - loss / (1.5 * path.length)
            if (fit > score) {
              score = fit
              support = hits / path.length
              sx = x
              sy = y
            }
          }
      }
      const ratio = angle % 180 ? sy : sx
      const transform = { ...pose, ratio, aspect: (angle % 180 ? sx : sy) / ratio }
      transform.offset = add(wp, rotate(base, transform))
      matches.push({ score, support, transform, variant, anchored: true, route: true })
    }
  matches.sort((a, b) => b.score - a.score)
  const [best, other] = matches
  if (best.score < 0.55 || best.support < 0.7 || best.score - other.score < 0.08) return null
  return { best, strong: false }
}
