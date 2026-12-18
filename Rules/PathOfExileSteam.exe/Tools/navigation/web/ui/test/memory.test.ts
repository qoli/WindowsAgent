import assert from 'node:assert/strict'
import test from 'node:test'
import { freshness, MapMemory, nextVisit, type View } from '../src/memory.ts'
import { identity, waypoint, type Point, type Frame } from '../src/model.ts'
import { wallShift } from '../src/revisit.ts'

function run(segment: number, at: number, wp?: Point, area = 'G2_3'): Frame {
  return {
    status: 'live',
    segment,
    at,
    area,
    waypoints: wp ? [wp] : undefined,
    aim: [3, -1],
    player: [24, 68],
    trail: [
      [
        [0, 0],
        [24, 68],
      ],
    ],
    tiles: [{ origin: [0, 0], mask: 'classified' }],
    bounds: [
      [-5, -3],
      [11, 70],
    ],
    doors: [[10, 23]],
  }
}
const manual: View = {
  chosen: 2,
  opacity: 0.51,
  combined: true,
  manual: { ...identity, flip: true, angle: 270, offset: [36, -10] },
}
test('recover a hand alignment and measured terrain from a confirmed waypoint', () => {
  const m = new MapMemory()
  const initial = m.visit(run(100, 1, [240, 130]), 0)
  initial.board!.view = manual
  m.visit(run(150, 2, [5, 5], 'G2_town'), 500)
  const back = m.visit(run(200, 3, [-40, 60]), freshness - 1)
  assert.equal(back.board?.view, manual)
  assert.equal(back.board?.method, 'waypoint')
  assert.deepEqual(back.frame.player, [304, 138])
  assert.deepEqual(back.frame.aim, [3, -1])
  assert.deepEqual(back.frame.doors, [[290, 93]])
  assert.deepEqual(back.frame.trail, [
    [
      [0, 0],
      [24, 68],
    ],
    [
      [280, 70],
      [304, 138],
    ],
  ])
  assert.deepEqual(back.frame.trailStarts, [0, 1])
  assert.deepEqual(back.frame.waypoints, [[240, 130]])
  assert.deepEqual(
    back.frame.tiles?.map((t) => t.origin),
    [
      [0, 0],
      [280, 70],
    ],
  )
  assert.equal(back.frame.segment, 100)
  const next = m.visit(run(200, 4, [-40, 60]), freshness + 1)
  assert.equal(next.frame.tiles?.length, 2)
  const hidden = m.visit(
    { ...run(200, 5), player: undefined, aim: undefined, status: 'hidden' },
    freshness + 2,
  )
  assert.equal(hidden.frame.player, undefined)
  assert.equal(hidden.frame.aim, undefined)
  assert.equal(hidden.frame.tiles?.length, 2)
  const third = m.visit(run(300, 6, [1, 2]), freshness + 3)
  assert.deepEqual(third.frame.trailStarts, [0, 1, 2])
})
test('exactly ten minutes expires the map, including saved views, stale arrivals and hidden frames', () => {
  assert.equal(freshness, 600000)
  const m = new MapMemory()
  const old = m.visit(run(1, 10, [100, 200]), 500).board!
  old.view = manual
  m.visit({ ...run(1, 11), status: 'hidden', player: undefined }, 300000)
  const back = m.visit(run(2, 12, [10, 2]), 600500)
  assert.equal(back.prior, undefined)
  assert.equal(back.board?.view, undefined)
  assert.equal(back.board?.method, undefined)
  assert.equal(back.frame.tiles?.length, 1)
  const late = m.join(run(2, 12), old, [11, 13], 'walls', 600550)
  assert.equal(late.frame.segment, 2)
  assert.deepEqual(late.frame.player, [24, 68])
})
test('a suspended tab forgets manual controls even if the segment ID has not changed', () => {
  const m = new MapMemory()
  const before = { ...m.visit(run(100, 1), 0), revision: 5 }
  before.board!.view = manual
  const repeated = nextVisit(before, m.visit(run(100, 1), freshness - 1))
  assert.equal(repeated.revision, before.revision)
  const after = nextVisit(repeated, m.visit(run(100, 2), freshness))
  assert.equal(after.revision, before.revision + 1)
  assert.equal(after.board?.view, undefined)
  const hidden = nextVisit(
    after,
    m.visit({ ...run(100, 3), status: 'hidden', player: undefined }, 2 * freshness),
  )
  assert.equal(hidden.board, undefined)
  assert.equal(hidden.revision, after.revision + 1)
})
test('waiting for a manual join does not reset the last measurement time', () => {
  const m = new MapMemory()
  const original = m.visit(run(11, 1), 0)
  const current = run(12, 2)
  m.visit(current, 100)
  const joined = m.join(current, original.board!, [0, 0], 'manual', 5000)
  assert.equal(joined.board?.seen, 100)
  assert.equal(m.snapshot(freshness + 100), '[]')
})
test('same name permits a new map after manual reset without clearing a different area', () => {
  const m = new MapMemory()
  m.visit(run(1, 10, [80, 10]), 100).board!.view = manual
  m.visit(run(2, 11, [75, 10], 'G2_town'), 200).board!.view = manual
  const now = run(3, 12, [53, 12])
  const joined = m.visit(now, 300)
  assert.equal(joined.board?.view, manual)
  m.clear('G2_3')
  const clean = m.visit(now, 400)
  assert.equal(clean.board?.view, undefined)
  assert.equal(clean.board?.method, undefined)
  assert.deepEqual(clean.frame, now)
  assert.equal(m.visit(run(4, 13, [0, 0], 'G2_town'), 450).board?.view, manual)
})
test('blue candidates, two possible waypoints and unmatched areas cannot resurrect an old position', () => {
  const m = new MapMemory()
  const original = m.visit(run(10, 101, [9, 3]), 1000)
  original.board!.view = manual
  const entered = { ...run(21, 103), beacons: [[9, 3]] as Point[] }
  const visit = m.visit(entered, 1090)
  assert.equal(visit.prior, original.board)
  assert.equal(visit.board?.view, undefined)
  const multiple = m.visit(
    {
      ...entered,
      at: 104,
      waypoints: [
        [9, 3],
        [23, 8],
      ],
    },
    1100,
  )
  assert.equal(multiple.board?.method, undefined)
  const unrelated = m.visit(run(22, 105, [9, 3], 'G3_5'), 1200)
  assert.equal(unrelated.prior, undefined)
  const later = m.visit({ ...entered, at: 106, waypoints: [[9, 33]] }, 1300)
  assert.equal(later.board?.method, 'waypoint')
  assert.equal(later.board?.view, manual)
  assert.deepEqual(later.frame.player, [24, 38])
})
test('tab reload keeps geometric calibration only until expiry', () => {
  const before = new MapMemory()
  before.visit(run(51, 900, [11, 14]), 500).board!.view = manual
  const data = before.snapshot(1500)
  assert.doesNotMatch(data, /player|aim|doors|seed|status/)
  const after = new MapMemory()
  after.load(data, 2000)
  assert.deepEqual(after.visit(run(51, 901), 2100).board?.view, manual)
  const expired = new MapMemory()
  expired.load(data, 600501)
  assert.equal(expired.visit(run(51, 901), 600502).board?.view, undefined)
})
test('never confuse checkpoint labels with unique waypoint positions', () => {
  const l = {
    source: 'qutm' as const,
    points: [
      [10, 10],
      [25, 26],
    ] as Point[],
    edges: [],
    pins: [[0, 'beacon', 'checkpoint']] as [number, 'beacon', string][],
  }
  assert.equal(waypoint(l), undefined)
  l.pins.push([1, 'beacon', 'waypoint'])
  assert.deepEqual(waypoint(l), [25, 26])
  l.pins.push([0, 'beacon', '傳送點'])
  assert.equal(waypoint(l), undefined)
})
test('partial visits share an origin only with distinctive distributed wall support', () => {
  const wall: number[] = []
  for (let i = 0; i < 500; i++) wall.push((i * i * 101 + 911) % 583, ((i + 13) * i * 37) % 409)
  const first = Int32Array.from(wall)
  const part = Int32Array.from(wall.slice(100, 670), (x, i) => x + (i % 2 ? 715 : 1117))
  assert.deepEqual(wallShift(first, part), [-1117, -715])
  assert.deepEqual(wallShift(part, first), [1117, 715])
  assert.equal(wallShift(first, part.slice(0, 46)), undefined)
  const straight = Int32Array.from({ length: 460 }, (_, i) => (i % 2 === 0 ? i * 3 : 30))
  assert.equal(wallShift(straight, straight), undefined)
  const repeat = Int32Array.from([...wall, ...wall.map((x, i) => x + (i % 2 ? 0 : 1100))])
  assert.equal(wallShift(repeat, part), undefined)
})
test('a later waypoint corrects wall-based translation without moving the saved calibration', () => {
  const m = new MapMemory()
  const previous = m.visit(run(102, 1, [60, 40]), 0).board!
  previous.view = manual
  m.visit(run(103, 2), 20)
  const linked = m.join(run(103, 2), previous, [13, 19], 'walls', 22)
  assert.equal(linked.board?.method, 'walls')
  assert.deepEqual(linked.frame.player, [37, 87])
  const corrected = m.visit(run(103, 3, [50, 18]), 45)
  assert.equal(corrected.board?.method, 'waypoint')
  assert.deepEqual(corrected.frame.player, [34, 90])
  assert.equal(corrected.board?.view, manual)
  assert.deepEqual(corrected.frame.waypoints, [[60, 40]])
})
