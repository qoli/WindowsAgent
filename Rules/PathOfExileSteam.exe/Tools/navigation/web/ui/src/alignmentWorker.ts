import { pixels, tileDecoder } from './tiles'
import { gatesRoute } from './halani'
import { makeTemplate, register, type Template, type Candidate, type Result } from './register'
import type { Frame, Point, Layout } from './model'

export interface Input {
  references: { variant: number; image: string; size: Point; entrance?: Point; waypoint?: Point }[]
  observed?: Point
  gates?: { layout: Layout; variant: number }
  tiles: NonNullable<Frame['tiles']>
  trail?: Frame['trail']
  trailStarts?: Frame['trailStarts']
}
export type Output = { kind: 'matched'; result: Result } | { kind: 'insufficient' | 'failed' }

// A worker is scoped to one area, V9 coordinate segment and set of variants.
// Only the map's categorical tiles and same-origin public diagrams enter it.
let templates: Template[] | undefined
let previous: Candidate | undefined
const decodeTiles = tileDecoder()
async function load(input: Input['references'][number]) {
  const { image, variant, size, entrance, waypoint } = input
  if (!/^g[1-6]_[a-z0-9_]+-[0-9_x]+\.jpg$/.test(image)) throw Error('image-name')
  const response = await fetch('/decoder/' + image, { signal: AbortSignal.timeout(12000) })
  if (!response.ok) throw Error('reference')
  return { ...makeTemplate(variant, await pixels(await response.blob(), size), ...size), entrance, waypoint }
}
async function match(data: Input): Promise<Output> {
  if (!templates) templates = await Promise.all(data.references.map(load))
  const all = await decodeTiles(data.tiles)
  const result = register(all, templates, previous, data.trail, data.observed)
  if (data.gates && !result?.strong) {
    const route = gatesRoute(
      data.gates.layout,
      data.gates.variant,
      data.observed,
      data.trail,
      data.trailStarts,
    )
    if (route) {
      previous = undefined
      return { kind: 'matched', result: route }
    }
  }
  if (!result || result.best.score < 0.36 || result.best.support < 0.35) {
    previous = undefined
    return { kind: 'insufficient' }
  }
  previous = result.best
  return { kind: 'matched', result }
}
self.onmessage = async ({ data }: MessageEvent<Input>) => {
  try {
    self.postMessage(await match(data))
  } catch {
    self.postMessage({ kind: 'failed' })
  }
}
