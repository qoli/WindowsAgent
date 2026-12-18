import assert from 'node:assert/strict'
import test from 'node:test'
import { gatesRoute } from '../src/halani.ts'
import { distance, around, projection, type Layout, type Point } from '../src/model.ts'

// A schematic with three bends and independent horizontal and vertical scales.
const diagram: Layout = {
  source: 'qutm',
  points: [
    [40, 840],
    [120, 900],
    [250, 810],
    [540, 510],
    [350, 360],
    [650, 85],
    [760, 180],
    [915, 40],
  ],
  pins: [
    [0, 'exit', 'entrance'],
    [2, 'beacon', 'waypoint'],
    [7, 'boss', 'boss'],
  ],
  edges: [
    [0, 1],
    [1, 3],
    [3, 4],
    [4, 5],
    [5, 6],
    [6, 7],
  ],
}
const pose = { ratio: 2.1, aspect: 0.62, angle: 0, flip: true, offset: [150, 76] as Point }
const projected = projection(diagram, pose).points
const waypoint = projected[2]
const path = diagram.edges.flatMap(([a, b]) =>
  Array.from(
    { length: 12 },
    (_, i): Point => [
      projected[a][0] + (i * (projected[b][0] - projected[a][0])) / 12 + ((i % 3) - 1) * 8,
      projected[a][1] + (i * (projected[b][1] - projected[a][1])) / 12 + ((i % 5) - 2) * 4,
    ],
  ),
)
test('a waypoint and route bends can project an estimate, without claiming a wall match', () => {
  const result = gatesRoute(diagram, 1, waypoint, [path])
  assert.ok(result && result.best.route && result.best.anchored && !result.strong)
  const t = result.best.transform
  assert.ok(t.flip)
  assert.equal(t.angle, 0)
  assert.ok(distance(projection(diagram, t).points[7], projected[7]) < 24)
  assert.ok(distance(projection(diagram, t).points[2], waypoint) < 1e-5)
  const edited = around(t, { angle: 90, flip: false, ratio: 1.75 }, waypoint)
  assert.ok(distance(projection(diagram, edited).points[2], waypoint) < 1e-5)
})
test('the route needs a unique waypoint, several observed bends and the correct source', () => {
  assert.equal(gatesRoute(diagram, 1, undefined, [path]), null)
  assert.equal(gatesRoute(diagram, 1, waypoint, [path.slice(0, 20)]), null)
  assert.equal(gatesRoute({ ...diagram, source: 'db' }, 1, waypoint, [path]), null)
  assert.equal(gatesRoute(diagram, 1, waypoint, [path.map(([x]) => [x, 30])]), null)
})
test('a return may add a detour, but conflicting visit directions suppress the estimate', () => {
  const detour = path.map(([x]): Point => [x, 1600])
  assert.equal(gatesRoute(diagram, 1, waypoint, [detour, path]), null)
  const estimate = gatesRoute(diagram, 1, waypoint, [detour, path], [0, 1])
  assert.ok(estimate?.best.route)
  assert.ok(distance(projection(diagram, estimate.best.transform).points[7], projected[7]) < 24)
  const mirror = path.map(([x, y]): Point => [2 * waypoint[0] - x, y])
  assert.ok(gatesRoute(diagram, 1, waypoint, [mirror]))
  assert.equal(gatesRoute(diagram, 1, waypoint, [path, mirror], [0, 1]), null)
})
