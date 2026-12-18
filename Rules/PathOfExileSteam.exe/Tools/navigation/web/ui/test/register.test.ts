import assert from 'node:assert/strict'
import test from 'node:test'
import { canOverlay, hasTerrain, makeTemplate, register } from '../src/register.ts'
import {
  add,
  around,
  distance,
  identity,
  projection,
  rotate,
  type Layout,
  type Point,
  type Transform,
} from '../src/model.ts'

const size: Point = [320, 320]
function diagram(variant: number, vertices: Point[]) {
  const data = new Uint8ClampedArray(320 * 320 * 4)
  const wall: Point[] = []
  for (let i = 1; i < vertices.length; i++) {
    const a = vertices[i - 1],
      b = vertices[i],
      len = Math.ceil(distance(a, b))
    for (let j = 0; j < len; j++) {
      const x = Math.round(a[0] + (j * (b[0] - a[0])) / len)
      const y = Math.round(a[1] + (j * (b[1] - a[1])) / len)
      data.fill(255, 4 * (320 * y + x), 4 * (320 * y + x + 1))
      // Mask a quarter of the map and skip samples. A matcher must not
      // require a complete screenshot or a visible entry icon.
      if (y > 74 && j % 5 !== 0) wall.push([x - 160, y - 160])
    }
  }
  return { template: makeTemplate(variant, data, ...size), wall }
}
const sample = diagram(3, [
  [30, 21],
  [92, 32],
  [109, 151],
  [130, 205],
  [203, 168],
  [216, 106],
  [292, 153],
  [268, 216],
  [245, 238],
  [257, 282],
  [123, 248],
  [54, 299],
  [43, 212],
  [85, 176],
  [30, 124],
  [30, 21],
])
const decoy = diagram(0, [
  [21, 21],
  [217, 21],
  [260, 100],
  [245, 280],
  [67, 300],
  [57, 168],
  [156, 167],
  [156, 87],
  [21, 21],
])

function measurement(pose: Transform) {
  const out: number[] = []
  sample.wall.forEach((pt, i) => {
    const [x, y] = add(rotate(pt, pose), pose.offset)
    out.push(Math.round(x) + (i % 3) - 1, Math.round(y) + (i % 5) - 2)
  })
  return new Int32Array(out)
}
const offset: Point = [-853, 297]
test('pick the matching partial map across all eight orientations, zoom and translation', () => {
  for (const flip of [false, true])
    for (const angle of [0, 90, 180, 270]) {
      const ratio = angle === 0 || angle === 270 ? 2.21 : 3.35
      const t = { offset, flip, angle, ratio }
      const result = register(measurement(t), [decoy.template, sample.template])
      assert.ok(result)
      const { best } = result
      assert.equal(best.variant, 3)
      assert.equal(best.transform.flip, flip)
      assert.equal(best.transform.angle, angle)
      assert.ok(Math.abs(best.transform.ratio - ratio) < 0.04)
      assert.ok(distance(best.transform.offset, offset) < 6)
      assert.ok(result.strong)
    }
})
test('indistinguishable candidates remain tentative and a previous choice never invents evidence', () => {
  const walls = measurement({ offset, flip: true, angle: 90, ratio: 2.6 })
  const duplicate = { ...sample.template, variant: 5 }
  const result = register(walls, [sample.template, duplicate])
  assert.ok(result && result.second)
  assert.equal(result.strong, false)
  assert.notEqual(result.best.variant, result.second.variant)
  assert.equal(
    register(walls, [sample.template, duplicate], result.second)?.best.variant,
    result.second.variant,
  )
  assert.equal(register(new Int32Array(), [sample.template], result.best), null)
  assert.equal(register(walls, []), null)
})
test('reject a line, a short patch and invalid source dimensions', () => {
  const line = Int32Array.from({ length: 840 }, (_, i) => Math.floor(i / 2))
  assert.equal(register(line, [sample.template]), null)
  assert.equal(register(line.subarray(0, 50), [sample.template]), null)
  assert.throws(() => makeTemplate(0, new Uint8ClampedArray(1), 320, 320), /reference-size/)
})
test('an unrelated starting area cannot force an otherwise bad fit', () => {
  const t = { offset, flip: false, angle: 180, ratio: 2.3 }
  const r = register(measurement(t), [
    { ...sample.template, entrance: [15, 16] },
    { ...decoy.template, entrance: [160, 160] },
  ])
  assert.ok(r && r.best.variant === 3 && distance(r.best.transform.offset, offset) < 6)
})
test('walked paths crossing the entire image disqualify an otherwise confident match', () => {
  const line: Point[] = Array.from({ length: 60 }, (_, i) => [3000, 3000 + i * 22])
  const result = register(measurement({ ...identity, offset, ratio: 2.2 }), [sample.template], undefined, [
    line,
  ])
  assert.equal(result?.strong, false)
  assert.equal(result?.best.conflicts, 1)
})
const layout: Layout = {
  source: 'act',
  mode: 'sample',
  image: 'g1_2-1_1.jpg',
  size,
  points: [
    [40, 48],
    [164, 39],
    [181, 102],
  ],
  pins: [],
  edges: [],
}
test('only terrain is eligible, excluding diagrams, notes and flow chart clues', () => {
  assert.ok(hasTerrain(layout))
  assert.ok(hasTerrain({ ...layout, mode: 'layout' }))
  assert.ok(!hasTerrain({ ...layout, mode: 'note' }))
  assert.ok(!hasTerrain({ ...layout, mode: 'clue' }))
  assert.ok(!hasTerrain({ ...layout, source: 'qutm' }))
  assert.ok(!hasTerrain({ ...layout, image: undefined }))
})
test('manual edits preserve the point under the player', () => {
  for (const flip of [false, true])
    for (const angle of [0, 90, 180, 270]) {
      const t = { offset, flip, angle, ratio: 2.1 }
      const points = projection(layout, t).points
      const edited = around(t, { flip: !flip, angle: (angle + 90) % 360, ratio: 3.32 }, points[2])
      const result = projection(layout, edited).points
      assert.ok(distance(points[2], result[2]) < 1e-5)
    }
})
test('a unique, observed waypoint resolves duplicate shapes and keeps the landmark fixed', () => {
  const pose = { offset, flip: true, angle: 270, ratio: 2.45 }
  const ref: Point = [66, 100]
  const observed = add(offset, rotate([-94, -60], pose))
  const walls = measurement(pose)
  const anchored = register(
    walls,
    [
      { ...sample.template, waypoint: ref },
      { ...sample.template, variant: 11, waypoint: [237, 28] },
    ],
    undefined,
    [],
    observed,
  )
  assert.ok(anchored?.best.anchored)
  assert.equal(anchored.best.variant, 3)
  assert.equal(anchored.best.transform.angle, 270)
  assert.ok(anchored.best.transform.flip)
  assert.ok(distance(projection(layout, anchored.best.transform).mapPoint(ref), observed) < 1e-5)
  assert.equal(
    register(new Int32Array(), [{ ...sample.template, waypoint: ref }], undefined, [], observed),
    null,
  )
})

test('similar short corridors do not force a wrong reference over the live map', () => {
  const best = { variant: 0, score: 0.6, support: 0.8, conflicts: 0.046, transform: identity }
  assert.equal(canOverlay({ best, strong: false }), false)
  assert.equal(canOverlay({ best: { ...best, anchored: true }, strong: false }), true)
  assert.equal(canOverlay({ best: { ...best, conflicts: 0.35, anchored: true }, strong: false }), false)
})
