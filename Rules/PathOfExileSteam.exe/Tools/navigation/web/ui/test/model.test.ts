import assert from 'node:assert/strict'
import test from 'node:test'
import {
  align,
  bounds,
  cameraBounds,
  distance,
  entryPoint,
  identity,
  label,
  matches,
  projection,
  search,
  type Frame,
  type Layout,
  type Zone,
  type Catalog,
  type Point,
} from '../src/model.ts'
import { objectiveText, prepareCampaign, routeLabel, targets } from '../src/campaign.ts'

const frame: Frame = { at: 123, status: 'live', area: 'G1_2', from: 'G1_town', player: [2, 4] }
const layout: Layout = {
  source: 'act',
  image: 'g1_2-1_1.jpg',
  mode: 'layout',
  branch: '1_1',
  size: [600, 600],
  points: [
    [315, 503],
    [370, 227],
  ],
  edges: [],
  pins: [
    [0, 'start', '入口'],
    [1, 'boss', 'Beira'],
  ],
}
const town: Zone = {
  act: 1,
  name: 'Clearfell Encampment',
  zh: '皆伐營地',
  level: 15,
  slug: 'Clearfell_Encampment',
  events: [],
  layouts: [],
}
const zone: Zone = {
  act: 1,
  name: 'Clearfell',
  zh: '皆伐',
  level: 2,
  slug: 'Clearfell',
  events: [
    { kind: 'boss', name: 'Beira of the Rotten Pack', zh: '貝伊拉' },
    { kind: 'exit', name: town.name, zh: town.zh, to: town.slug },
  ],
  layouts: [layout],
}
const catalog: Catalog = { G1_town: town, G1_2: zone }
test('search ranks the exact area name before a containing name', () => {
  for (const text of ['皆伐', 'clearfell', '貝伊拉', 'G1_2', 'Beira']) {
    assert.equal(search(catalog, text, 1)[0]?.[0], 'G1_2')
  }
  assert.equal(search(catalog, 'Clearfell', 2).length, 0)
  assert.equal(label(layout, 0), 'Act-Decoder · 地形 1.1')
  assert.notEqual(
    label({ ...layout, image: 'g2_12_1-1.jpg' }, 0),
    label({ ...layout, image: 'g2_12_2-1.jpg' }, 1),
  )
})
test('do not guess a waypoint or return entrance', () => {
  assert.deepEqual(entryPoint(layout, frame, zone, catalog), [315, 503])
  for (const from of [undefined, 'HideoutFelled', 'G1_2']) {
    assert.equal(entryPoint(layout, { ...frame, from }, zone, catalog), undefined)
  }
  assert.equal(
    entryPoint(layout, { ...frame, from: 'G1_5' }, zone, { ...catalog, G1_5: { ...town, level: 5 } }),
    undefined,
  )
})
test('fit includes negative world coordinates, reconnect segments and populated tile bounds', () => {
  assert.deepEqual(bounds([]), { center: [0, 0], w: 360, h: 270 })
  assert.deepEqual(
    cameraBounds({
      ...frame,
      trail: [[[-500, 6]], [[-1, 330]]],
      bounds: [
        [-100, -320],
        [202, 80],
      ],
    }),
    { center: [-149, 5], w: 702, h: 650 },
  )
  assert.deepEqual(
    cameraBounds({ at: 0, status: 'hidden' }, [
      [10, 50],
      [210, 90],
    ]),
    { center: [110, 70], w: 200, h: 40 },
  )
})
test('reference anchor, mirror and rotation use the same transform as the pins', () => {
  const overlay = projection(
    layout,
    { ...identity, offset: [6, -4], ratio: 2, angle: 90, flip: true },
    layout.points[0],
  )
  assert.ok(distance(overlay.points[0], [6, -4]) < 1e-5)
  assert.ok(distance(overlay.points[1], [558, -114]) < 1e-5)
})
test('two points align a previously mirrored, rotated and translated chart', () => {
  for (const flip of [true, false])
    for (const angle of [0, 90, 245]) {
      const prev = { flip, angle, ratio: 1.35, offset: [110, -50] as Point }
      const [u, v] = projection(layout, prev).points
      const a: Point = [120, 27],
        b: Point = [-340, 614]
      const result = align([a, u, b, v], prev)
      assert.ok(result)
      assert.equal(result.flip, flip)
      const actual = projection(layout, result).points
      assert.ok(distance(actual[0], a) < 1e-5)
      assert.ok(distance(actual[1], b) < 1e-5)
    }
})
test('refuse underspecified, coincident or implausibly scaled manual picks', () => {
  assert.equal(align([], identity), null)
  assert.equal(
    align(
      [
        [0, 0],
        [0, 0],
        [0, 0],
        [100, 100],
      ],
      identity,
    ),
    null,
  )
  assert.equal(
    align(
      [
        [0, 0],
        [0, 0],
        [80, 20],
        [0, 0],
      ],
      identity,
    ),
    null,
  )
  assert.equal(
    align(
      [
        [0, 0],
        [0, 0],
        [1000, 0],
        [20, 0],
      ],
      identity,
    ),
    null,
  )
})
test('a generic skull never names one of several bosses', () => {
  const boss = zone.events[0]
  assert.ok(matches(boss, 'boss', 'Beira', zone))
  assert.ok(matches(boss, 'boss', '頭目候選', zone))
  assert.equal(matches(boss, 'boss', '頭目', { ...zone, events: [boss, { ...boss, name: 'Other' }] }), false)
  assert.equal(matches(boss, 'start', '入口', zone), false)
  assert.equal(matches(zone.events[1], 'start', '入口', zone), true)
})
test('route hints distinguish a campaign exit from a side quest and a same-name variant', () => {
  const estates: Zone = { ...zone, act: 5, slug: 'Fallen_Estates' }
  const areas: Catalog = {
    G5_10: estates,
    G5_4: { ...zone, slug: 'Den_of_Pleasure' },
    G5_11: { ...zone, slug: 'Estate_of_the_High_Templar' },
  }
  const exit = { ...zone.events[1], to: areas.G5_4.slug }
  assert.deepEqual(targets(areas, exit), ['G5_4'])
  assert.ok(routeLabel(estates, exit, areas).startsWith('支線'))
  assert.equal(routeLabel(estates, { ...exit, to: areas.G5_11.slug }, areas), '主線前往')
  assert.equal(routeLabel(estates, exit, { ...areas, G5_B: areas.G5_4 }), '出口')
  assert.ok(objectiveText(zone, zone.events[0], catalog)[0].includes('10%'))
})
test('alternate boss label is searchable without duplicating the boss', () => {
  const boss = zone.events[0]
  const parsed = prepareCampaign({
    G4_10: {
      ...zone,
      act: 4,
      events: [
        { ...boss, name: 'Benedictus, First Herald of Utopia' },
        { ...boss, name: 'Benedictus, First Herald', zh: '簡稱' },
      ],
    },
  })
  assert.equal(parsed.G4_10.events.length, 1)
  assert.equal(search(parsed, '簡稱', 4).length, 1)
})
