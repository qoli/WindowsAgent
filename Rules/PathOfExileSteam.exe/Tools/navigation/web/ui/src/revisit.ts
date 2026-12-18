import { distance, type Point } from './model.ts'

// The same minimap always has the same orientation and scale. Re-entering a
// zone changes only V9's origin. Do not search for a rotation or reflection.
function grid(points: Int32Array) {
  const sampled = new Map<number, Point>()
  for (let i = 0; i < points.length; i += 2) {
    const x = points[i],
      y = points[i + 1]
    const key = Math.floor(x / 4) * 1048576 + Math.floor(y / 4)
    if (!sampled.has(key)) sampled.set(key, [x, y])
  }
  return Array.from(sampled.values())
}

function limit<T>(a: T[], n: number) {
  return a.length <= n ? a : Array.from({ length: n }, (_, i) => a[Math.floor((i * a.length) / n)])
}

export function wallShift(old: Int32Array, fresh: Int32Array): Point | undefined {
  const swap = old.length < fresh.length
  const large = swap ? fresh : old,
    small = swap ? old : fresh
  const pattern = grid(small),
    target = grid(large)
  if (pattern.length < 50 || target.length < 50) return
  // A histogram of differences proposes translations. Verify against a denser
  // wall mask afterwards, so votes on a single straight wall cannot win.
  const stride = 1048576,
    votes = new Map<number, number>()
  const sample = limit(pattern, 360)
  for (const [x, y] of limit(target, 4500)) {
    for (const [u, v] of sample) {
      const key = Math.round((x - u) / 6) * stride + Math.round((y - v) / 6)
      votes.set(key, (votes.get(key) ?? 0) + 1)
    }
  }
  const peaks = Array.from(votes)
    .filter(([, n]) => n >= 8)
    .sort((a, b) => b[1] - a[1])
    .slice(0, 32)
  const mask = new Map<number, number>()
  const skip = Math.max(1, Math.ceil(large.length / 80000))
  for (let i = 0; i < large.length; i += 2 * skip) {
    const k = large[i] * stride + large[i + 1]
    for (let j = -2; j <= 2; j++)
      for (let s = -2; s <= 2; s++) {
        const z = k + j * stride + s
        const weight = 5 - Math.max(Math.abs(j), Math.abs(s))
        if ((mask.get(z) ?? 0) < weight) mask.set(z, weight)
      }
  }
  const verify = limit(pattern, 900)
  const trials: { at: Point; n: number; score: number }[] = []
  for (const [key] of peaks) {
    const u = Math.round(key / stride),
      v = key - u * stride
    let best = 0,
      hits = 0,
      at: Point = [0, 0]
    for (let x = u * 6 - 3; x <= u * 6 + 3; x++)
      for (let y = v * 6 - 3; y <= v * 6 + 3; y++) {
        let count = 0,
          score = 0
        const delta = x * stride + y
        for (const [px, py] of verify) {
          const hit = mask.get(px * stride + py + delta)
          if (hit) {
            count++
            score += hit
          }
        }
        if (score > best) {
          best = score
          hits = count
          at = [x, y]
        }
      }
    trials.push({ at, n: hits, score: best })
  }
  trials.sort((a, b) => b.score - a.score)
  const best = trials[0]
  if (!best || best.n < Math.max(45, 0.5 * verify.length)) return
  const second = trials.find(({ at }) => distance(at, best.at) > 12)
  if (second && second.n >= 0.8 * best.n) return
  const [dx, dy] = best.at
  let sx = 0,
    sy = 0,
    xx = 0,
    xy = 0,
    yy = 0
  for (const [x, y] of verify) {
    if (!mask.has((x + dx) * stride + y + dy)) continue
    sx += x
    sy += y
    xx += x * x
    xy += x * y
    yy += y * y
  }
  const n = best.n
  xx -= (sx * sx) / n
  yy -= (sy * sy) / n
  xy -= (sx * sy) / n
  if (xx + yy < 2400 * n || xx + yy - Math.hypot(xx - yy, 2 * xy) < 2 * n * 16 * 16) return
  return swap ? [-dx, -dy] : best.at
}
