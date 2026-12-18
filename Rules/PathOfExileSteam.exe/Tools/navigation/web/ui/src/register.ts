// Register public wall contours to a partial, player-relative map. All
// coordinates below are map pixels, independent of the viewport and camera.
import { add, distance, rotate, sub, type Layout, type Point, type Transform } from './model.ts'

const padding = 50

export interface Template {
  variant: number
  entrance?: Point
  waypoint?: Point
  w: number
  h: number
  dist: Uint8Array
  wide: Int16Array
}

export function hasTerrain(l: Layout) {
  return l.source === 'act' && (l.mode === 'layout' || l.mode === 'sample') && !!l.image && !!l.size
}

// Chamfer distance in half pixels. The two sweeps use the eight neighbours.
function distanceField(d: Uint8Array, width: number) {
  for (const step of [1, -1]) {
    const row = width * step
    for (
      let i = step === 1 ? width + 1 : d.length - width - 2;
      i > width && i < d.length - width - 1;
      i += step
    ) {
      d[i] = Math.min(d[i], d[i - step] + 2, d[i - row] + 2, d[i - row - step] + 3, d[i - row + step] + 3)
    }
  }
}

export function makeTemplate(variant: number, pixels: Uint8ClampedArray, w: number, h: number): Template {
  if (pixels.length !== w * h * 4 || w < 32 || h < 32 || w > 1024 || h > 1024) throw Error('reference-size')
  const decorations = new Uint8Array(w * h).fill(255)
  const dist = new Uint8Array(w * h).fill(255)
  for (let y = 5; y < h - 5; y++)
    for (let x = 5; x < w - 5; x++) {
      const i = y * w + x,
        r = pixels[4 * i],
        g = pixels[4 * i + 1],
        b = pixels[4 * i + 2]
      // The purple legend squares have white edges which can look like rooms.
      if (r > 19 && b > 24 && g < 22 && r > g + 14 && b > g + 15) decorations[i] = 0
      if (g > 90 && Math.abs(r - g) < 24 && Math.abs(b - g) < 32 && pixels[4 * i + 3] > 128) dist[i] = 0
    }
  distanceField(decorations, w)
  for (let i = 0; i < dist.length; i++) if (decorations[i] <= 16) dist[i] = 255
  distanceField(dist, w)

  // Suppress the high accidental overlap of dense rooms. Compare a match
  // against the mean response in a local neighbourhood using a summed area.
  const sums = new Int32Array((w + 1) * (h + 1))
  const wide = new Int16Array(w * h)
  for (let y = 0; y < h; y++) {
    let sum = 0
    for (let x = 0; x < w; x++) {
      const i = y * w + x
      sum += wide[i] = Math.max(0, 30 - dist[i])
      const s = (y + 1) * (w + 1) + x + 1
      sums[s] = sums[s - w - 1] + sum
    }
  }
  for (let y = 0; y < h; y++)
    for (let x = 0; x < w; x++) {
      const x0 = Math.max(0, x - 36),
        x1 = Math.min(w, x + 37)
      const y0 = Math.max(0, y - 36),
        y1 = Math.min(h, y + 37)
      const sum =
        sums[y1 * (w + 1) + x1] - sums[y1 * (w + 1) + x0] - sums[y0 * (w + 1) + x1] + sums[y0 * (w + 1) + x0]
      wide[y * w + x] -= Math.round((0.72 * sum) / ((x1 - x0) * (y1 - y0)))
    }
  // The decoder clips some paths at its image border. A small zero margin
  // lets a path leave the drawing without forcing the whole map to shrink.
  const stride = w + 2 * padding
  const padded = new Int16Array(stride * (h + 2 * padding))
  for (let y = 0; y < h; y++) padded.set(wide.subarray(y * w, (y + 1) * w), (y + padding) * stride + padding)
  return { variant, w, h, dist, wide: padded }
}

interface Cloud {
  center: Point
  xy: Float64Array
  span: number
  breadth: number
}

// One vote per occupied cell. Stable spatial sampling avoids giving thick
// walls or much revisited parts of the minimap more votes.
function measured(walls: Int32Array): Cloud | null {
  const cells = new Map<number, Point>()
  let x0 = Infinity,
    y0 = Infinity,
    x1 = -Infinity,
    y1 = -Infinity
  for (let i = 0; i < walls.length; i += 2) {
    const x = walls[i],
      y = walls[i + 1],
      key = Math.floor(x / 6) * 65536 + Math.floor(y / 6)
    if (cells.has(key)) continue
    cells.set(key, [x, y])
    x0 = Math.min(x, x0)
    y0 = Math.min(y, y0)
    x1 = Math.max(x, x1)
    y1 = Math.max(y, y1)
  }
  const span = Math.max(x1 - x0, y1 - y0)
  if (cells.size < 36 || span < 110 || Math.min(x1 - x0, y1 - y0) < 45) return null
  const center: Point = [(x1 + x0) / 2, (y1 + y0) / 2]
  const points = Array.from(cells.values())
  let seed = 7919
  for (let i = points.length - 1; i > 0; i--) {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0
    const j = seed % (i + 1),
      tmp = points[i]
    points[i] = points[j]
    points[j] = tmp
  }
  const n = Math.min(points.length, 1800)
  const xy = new Float64Array(n * 2)
  let sx = 0,
    sy = 0,
    xx = 0,
    xySum = 0,
    yy = 0
  for (let i = 0; i < n; i++) {
    const [x, y] = sub(points[i], center)
    xy[i * 2] = x
    xy[i * 2 + 1] = y
    sx += x
    sy += y
    xx += x * x
    xySum += x * y
    yy += y * y
  }
  xx -= (sx * sx) / n
  yy -= (sy * sy) / n
  xySum -= (sx * sy) / n
  const breadth = Math.sqrt(Math.max(0, (xx + yy - Math.hypot(xx - yy, 2 * xySum)) / (2 * n)))
  return breadth < 12 ? null : { center, xy, span, breadth }
}

// A pose maps the centre of the measured cloud to (x,y) on a public image.
// Scale is measured pixels per reference pixel.
type Pose = { x: number; y: number; k: number; angle: number; flip: boolean; score: number }
export type Candidate = {
  variant: number
  transform: Transform
  score: number
  support: number
  entryDistance?: number
  anchored?: boolean
  route?: boolean
  conflicts?: number
}
export type Result = { best: Candidate; second?: Candidate; strong: boolean }
export function canOverlay(result?: Result) {
  if (!result) return false
  const { best } = result
  if (best.route || result.strong) return true
  if ((best.conflicts ?? 0) >= 0.3) return false
  // A small piece of a corridor often matches both ends of a long map.
  // Without independent support keep that trial behind an explicit tap.
  if (best.score > 0.72 && best.support > 0.85) return true
  const separate = !result.second || rank(best) - rank(result.second) > 0.035
  const landmark = best.anchored || (best.entryDistance ?? Infinity) < 85
  return !!landmark && separate && best.support >= 0.58 && best.score >= 0.5
}
function basis(angle: number, flip: boolean) {
  const a = (angle * Math.PI) / 180,
    c = Math.cos(a),
    s = Math.sin(a),
    sign = flip ? -1 : 1
  return [sign * c, sign * s, -s, c]
}

// With one identified pair, translation is determined for every orientation
// and scale. A point alone supplies no evidence of orientation or scale.
function pinnedSeeds() {
  const out: Pose[] = []
  for (const angle of [0, 90, 180, 270])
    for (const flip of [false, true]) {
      for (let k = 0.55; k <= 8; k *= 1.025) out.push({ angle, flip, k, x: 0, y: 0, score: 0 })
    }
  return out
}

function seeds(cloud: Cloud, ref: Template) {
  const { xy, span } = cloud,
    { w, h, wide } = ref
  const stride = w + padding * 2
  const n = Math.min(68, xy.length / 2)
  const offsets = new Int32Array(n)
  const proposals: Pose[] = [],
    anchored: Pose[] = []
  // The eight distinct combinations of quarter turns and a reflection cover
  // horizontal, vertical and diagonal flips. Translation is not tied to spawn.
  for (const angle of [0, 90, 180, 270])
    for (const flip of [false, true]) {
      const [a, b, c, d] = basis(angle, flip)
      const rotated = new Float64Array(n * 2)
      let dx = 0,
        dy = 0
      for (let i = 0; i < n; i++) {
        const u = xy[2 * i],
          v = xy[2 * i + 1]
        const x = (rotated[2 * i] = a * u + b * v),
          y = (rotated[2 * i + 1] = c * u + d * v)
        dx = Math.max(dx, Math.abs(x))
        dy = Math.max(dy, Math.abs(y))
      }
      for (let k = 0.72; k <= 8.04; k *= 1.089) {
        if (span / k < 58 || dx / k > w / 2 + padding || dy / k > h / 2 + padding) continue
        const loX = Math.ceil(dx / k),
          loY = Math.ceil(dy / k)
        for (let i = 0; i < n; i++)
          offsets[i] = Math.round(rotated[2 * i] / k) + Math.round(rotated[2 * i + 1] / k) * stride
        let best = -Infinity,
          bx = 0,
          by = 0,
          runner = -Infinity,
          rx = 0,
          ry = 0
        const ex = ref.entrance ? ref.entrance[0] + (a * cloud.center[0] + b * cloud.center[1]) / k : 0
        const ey = ref.entrance ? ref.entrance[1] + (c * cloud.center[0] + d * cloud.center[1]) / k : 0
        let entry = -Infinity,
          ax = 0,
          ay = 0
        // Each translation reuses exactly the same offsets. This inner loop is
        // deliberately allocation-free and runs in the map worker.
        const margin = Math.min(padding, Math.round((span * 0.1) / k))
        for (let y = loY - margin; y < h - loY + margin; y += 7)
          for (let x = loX - margin; x < w - loX + margin; x += 7) {
            const base = (y + padding) * stride + x + padding
            let s = 0
            for (let j = 0; j < n; j++) s += wide[base + offsets[j]]
            if (ref.entrance && Math.abs(x - ex) * k < 105 && Math.abs(y - ey) * k < 105 && s > entry) {
              entry = s
              ax = x
              ay = y
            }
            if (s > best) {
              if (Math.abs(x - bx) + Math.abs(y - by) > 24) {
                runner = best
                rx = bx
                ry = by
              }
              best = s
              bx = x
              by = y
            } else if (s > runner && Math.abs(x - bx) + Math.abs(y - by) > 24) {
              runner = s
              rx = x
              ry = y
            }
          }
        if (entry > 0) anchored.push({ x: ax, y: ay, k, angle, flip, score: entry })
        if (best > 0) proposals.push({ x: bx, y: by, k, angle, flip, score: best })
        if (runner > 0) proposals.push({ x: rx, y: ry, k, angle, flip, score: runner })
      }
    }
  anchored.sort((a, b) => b.score - a.score)
  return [...proposals, ...anchored.slice(0, 22)]
}

function refine(cloud: Cloud, ref: Template, p: Pose, stage: number, target?: Point) {
  const { xy, span } = cloud,
    { dist, w, h, wide } = ref
  const n = Math.min(stage === 0 ? 76 : stage === 1 ? 384 : 1800, xy.length / 2)
  const [a, b, c, d] = basis(p.angle, p.flip)
  const anchor = target && ref.waypoint
  const [ax, ay] = target ? sub(cloud.center, target) : [0, 0]
  const xs = new Float64Array(n),
    ys = new Float64Array(n)
  for (let i = 0; i < n; i++) {
    const u = xy[2 * i],
      v = xy[2 * i + 1]
    xs[i] = a * u + b * v
    ys[i] = c * u + d * v
  }
  let best = -Infinity,
    support = 0
  const opt = { ...p }
  const steps = stage === 0 ? [5, 3, 2] : stage === 1 ? [2, 1, 0.55] : [0.55, 0.3]
  // Score errors in measured pixels. Measuring the error only in reference
  // pixels makes simply shrinking the explored part look like a match.
  for (const step of steps) {
    const { x, y, k } = opt
    const dk = Math.min(0.068, (step * 3 * k) / span)
    for (const scale of [1, 1 + dk, 1 - dk]) {
      const ratio = k * scale
      if (ratio < 0.5 || ratio > 8) continue
      const residual = ratio / 2
      const tol = (stage === 0 ? 18 : 10) + ratio * 0.8
      const factor = residual / tol
      const us = anchor ? [anchor[0] + (a * ax + b * ay) / ratio] : [x, x + step, x - step]
      const vs = anchor ? [anchor[1] + (c * ax + d * ay) / ratio] : [y, y + step, y - step]
      for (const u of us)
        for (const v of vs) {
          let s = 0,
            hits = 0
          for (let i = 0; i < n; i++) {
            const px = Math.round(u + xs[i] / ratio),
              py = Math.round(v + ys[i] / ratio)
            if (px < 0 || px >= w || py < 0 || py >= h) continue
            const j = py * w + px,
              delta = dist[j]
            if (delta * residual < 10) hits++
            const z = delta * factor
            s +=
              0.82 / (1 + 2.5 * z * z) + (0.18 * wide[(py + padding) * (w + padding * 2) + px + padding]) / 30
          }
          if (s > best) {
            best = s
            support = hits / n
            opt.x = u
            opt.y = v
            opt.k = ratio
          }
        }
    }
  }
  opt.score = best / n
  return { pose: opt, support }
}

function candidate(ref: Template, cloud: Cloud, p: Pose, support: number): Candidate {
  const t: Transform = { ratio: p.k, flip: p.flip, angle: p.angle, offset: [0, 0] }
  // The transform uses the image centre as its origin. The UI can change
  // that pivot without moving any walls, pins or the player.
  t.offset = add(cloud.center, rotate([ref.w / 2 - p.x, ref.h / 2 - p.y], t))
  const entryDistance = ref.entrance
    ? Math.hypot(...add(t.offset, rotate(sub(ref.entrance, [ref.w / 2, ref.h / 2]), t)))
    : undefined
  return { variant: ref.variant, transform: t, score: p.score, support, entryDistance }
}
function similar(a: Candidate, b: Candidate) {
  const p = a.transform,
    q = b.transform
  return (
    a.variant === b.variant &&
    p.angle === q.angle &&
    p.flip === q.flip &&
    Math.abs(p.ratio / q.ratio - 1) < 0.1 &&
    distance(p.offset, q.offset) < Math.max(40, q.ratio * 23)
  )
}
function pathSamples(trail: Point[][]) {
  // Only sample connected steps. Long jumps supply no evidence of a clear path.
  const result: Point[] = []
  for (const line of trail) {
    for (let i = 1; i < line.length; i++) {
      const a = line[i - 1],
        b = line[i],
        length = distance(a, b)
      if (length < 4 || length > 90) continue
      const n = Math.ceil(length / 8)
      for (let j = 0; j < n; j++)
        result.push([a[0] + ((b[0] - a[0]) * j) / n, a[1] + ((b[1] - a[1]) * j) / n])
    }
  }
  if (result.length < 12) return []
  const interval = Math.ceil(result.length / 160)
  return result.filter((_, i) => i % interval === 0)
}
function conflicts(ref: Template, t: Transform, path: Point[]) {
  if (!path.length) return 0
  const [a, b, c, d] = basis(t.angle, t.flip)
  let hit = 0
  for (const [x, y] of path) {
    const dx = (x - t.offset[0]) / t.ratio,
      dy = (y - t.offset[1]) / t.ratio
    const u = Math.round(ref.w / 2 + (a * dx + b * dy)),
      v = Math.round(ref.h / 2 + (c * dx + d * dy))
    if (u < 0 || u >= ref.w || v < 0 || v >= ref.h) hit++
    else if (ref.dist[v * ref.w + u] <= 2) hit++
  }
  return hit / path.length
}
// A campaign transition can be a portal. A plausible entrance breaks close
// ties but never counts as wall evidence for accepting a registration.
const rank = (c: Candidate) =>
  0.82 * c.score +
  0.18 * c.support -
  0.12 * (c.conflicts ?? 0) +
  (c.anchored ? 0.12 : c.entryDistance === undefined ? 0 : 0.16 / (1 + (c.entryDistance / 90) ** 2))
export function register(
  walls: Int32Array,
  refs: Template[],
  previous?: Candidate,
  trail: Point[][] = [],
  observed?: Point,
): Result | null {
  const cloud = measured(walls)
  if (!cloud) return null
  const path = pathSamples(trail)
  const matches: Candidate[] = []
  for (const ref of refs) {
    const target = ref.waypoint ? observed : undefined
    const trials = target ? pinnedSeeds() : seeds(cloud, ref)
    if (previous?.variant === ref.variant) {
      const t = previous.transform,
        [a, b, c, d] = basis(t.angle, t.flip),
        [u, v] = sub(cloud.center, t.offset)
      trials.push({
        x: ref.w / 2 + (u * a + v * b) / t.ratio,
        y: ref.h / 2 + (u * c + v * d) / t.ratio,
        k: t.ratio,
        angle: t.angle,
        flip: t.flip,
        score: 0,
      })
    }
    // Retain each scale until its error is measured in V9 pixels. Selecting
    // by the coarse image-space vote alone favours overly large reference maps.
    const fine = trials
      .map((p) => {
        const r = refine(cloud, ref, p, 0, target)
        return {
          pose: r.pose,
          weight: rank({ ...candidate(ref, cloud, r.pose, r.support), anchored: !!target }),
        }
      })
      .sort((a, b) => b.weight - a.weight)
      .slice(0, 16)
    for (const { pose: p } of fine) {
      const { pose, support } = refine(cloud, ref, refine(cloud, ref, p, 1, target).pose, 2, target)
      const match = candidate(ref, cloud, pose, support)
      if (target) match.anchored = true
      match.conflicts = conflicts(ref, match.transform, path)
      matches.push(match)
    }
  }
  matches.sort((a, b) => rank(b) - rank(a))
  let best = matches[0]
  if (!best) return null
  const stable = previous && matches.find((c) => similar(c, previous))
  if (stable && rank(stable) >= rank(best) - 0.035) best = stable
  const second = matches.find((c) => !similar(c, best))
  // This is geometric agreement, never a probability of identifying the
  // seed. Prefer an explicit preview when two orientations look alike.
  const strong =
    best.score > 0.61 &&
    best.support > 0.7 &&
    (best.conflicts ?? 0) < 0.3 &&
    cloud.span > 335 &&
    cloud.breadth > 44 &&
    cloud.span / best.transform.ratio > 132 &&
    cloud.xy.length >= 350 &&
    (best.anchored || best.entryDistance === undefined || best.entryDistance < 140 || best.score > 0.72) &&
    (!second || rank(best) - rank(second) > 0.14)
  return { best, second, strong }
}
