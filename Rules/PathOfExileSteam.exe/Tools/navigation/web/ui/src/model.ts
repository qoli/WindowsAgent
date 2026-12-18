export type Point = [number, number]
export type Kind = 'exit' | 'chest' | 'event' | 'boss' | 'beacon' | 'start'
export interface Objective {
  name: string
  zh: string
  kind: Kind
  to?: string
  alias?: string[]
}
export interface Layout {
  source: 'act' | 'db' | 'qutm' | 'guide'
  points: Point[]
  edges: [number, number][]
  pins: [number, Kind, string][]
  outline?: Point[]
  image?: string
  replacements?: Record<number, number>
  branch?: string
  mode?: 'clue' | 'sample' | 'note' | 'layout'
  size?: Point
}
export interface Zone {
  act: number
  name: string
  zh: string
  slug: string
  level: number
  events: Objective[]
  layouts: Layout[]
}
export type Catalog = Record<string, Zone>
export interface Frame {
  at: number
  status: string
  area?: string
  from?: string
  level?: number
  segment?: number
  mode?: string
  bounds?: Point[]
  player?: Point
  aim?: Point
  shape?: string
  trail?: Point[][]
  // Browser-only indices of the first trail stroke of each joined visit.
  trailStarts?: number[]
  tiles?: { origin: Point; mask: string }[]
  doors?: Point[]
  transitions?: Point[]
  beacons?: Point[]
  waypoints?: Point[]
}
export const layers = { measured: '實測地形', reference: '公開地形', trail: '移動軌跡', pins: '事件標記' }
export type Layers = Record<keyof typeof layers, boolean>
export const chapter = (a: number) => '第' + '〇一二三四五六'[a] + '章'
export const stateName: Record<string, string> = {
  live: '即時同步',
  hidden: '小地圖不可見',
  paused: '暫停取樣',
  starting: '正在定位',
  offline: '等待 V9',
  ended: '本次同步已結束',
  client_log: '無法讀取 Client.txt',
  wgc_init: '擷取初始化失敗',
  wgc_region: '小地圖擷取失敗',
  viewport: '解析度不符',
  wrong_foreground: '前景不符',
  game_time: '遊戲時間讀取失敗',
  terrain: '地形編碼失敗',
  game_process: '遊戲程序無法讀取',
  transport: '傳輸中斷',
  disconnected: '連線中斷',
  frame_time: '畫面已過期',
}
export function label(layout: Layout, index: number) {
  if (layout.source === 'act') {
    const kinds = { clue: '線索', sample: '範例', note: '提示', layout: '地形' }
    const number = layout.image?.match(/^g2_12_([12])-/)?.[1] ?? layout.branch?.replaceAll('_', '.')
    return 'Act-Decoder · ' + kinds[layout.mode!] + ' ' + number
  }
  return { guide: '攻略圖', db: 'PoE2DB · 路線', qutm: 'Qutm · 地標' }[layout.source] + ' ' + (index + 1)
}
export const categories: Record<Kind, string> = {
  exit: '出口',
  chest: '寶箱',
  event: '特殊事件',
  boss: '頭目',
  beacon: '傳送點',
  start: '入口',
}
export function zoneName(id?: string) {
  if (!id) return '等待區域'
  if (id.startsWith('Hideout')) return '藏身處 · ' + id.slice(7).replace(/([a-z])([A-Z])/g, '$1 $2')
  return id.replace(/^(Map|Hideout)(?=[A-Z])/, '$1 ').replace(/([a-z])([A-Z])/g, '$1 $2')
}
export const origin: Point = [0, 0]
export const distance = (a: Point, b: Point) => Math.hypot(a[0] - b[0], a[1] - b[1])
export const add = (p: Point, q: Point): Point => [p[0] + q[0], p[1] + q[1]]
export const sub = (p: Point, q: Point): Point => [p[0] - q[0], p[1] - q[1]]
export const scale = (p: Point, k: number): Point => [p[0] * k, p[1] * k]
export const clamp = (n: number, min: number, max: number) => Math.max(min, Math.min(max, n))
export interface Transform {
  offset: Point
  angle: number
  ratio: number
  flip: boolean
  // Only for schematic route diagrams with independently normalized axes.
  aspect?: number
}
export const identity: Transform = { offset: origin, angle: 0, ratio: 1, flip: false }
export function rotate(p: Point, t: Transform): Point {
  const a = (t.angle * Math.PI) / 180,
    x = p[0] * (t.flip ? -1 : 1),
    y = p[1] * (t.aspect ?? 1)
  return scale([x * Math.cos(a) - y * Math.sin(a), x * Math.sin(a) + y * Math.cos(a)], t.ratio)
}
export function bounds(points: Point[]) {
  let l = Infinity,
    r = -Infinity,
    t = Infinity,
    b = -Infinity
  for (const [x, y] of points) {
    l = Math.min(l, x)
    r = Math.max(r, x)
    t = Math.min(t, y)
    b = Math.max(b, y)
  }
  if (!points.length) return { center: origin, w: 360, h: 270 }
  return { center: [(l + r) / 2, (t + b) / 2] as Point, w: Math.max(1, r - l), h: Math.max(1, b - t) }
}
export function corners(p: Point, w: number, h: number): Point[] {
  return [p, [p[0] + w, p[1]], [p[0] + w, p[1] + h], [p[0], p[1] + h]]
}
export function projection(layout: Layout, t: Transform, anchor?: Point) {
  const box = layout.size ? corners(origin, ...layout.size) : (layout.outline ?? layout.points)
  const { center } = bounds(box)
  const base = anchor ?? center
  const mapPoint = (p: Point) => add(rotate(sub(p, base), t), t.offset)
  return { base, mapPoint, box: box.map(mapPoint), points: layout.points.map(mapPoint) }
}
export const pinName = (s: string) =>
  (
    ({
      Biera: 'Beira',
      Campsite: '神秘營地',
      campsite: '神秘營地',
      'Mud Barrow': 'Mud Burrow',
      checkpoint: '紀錄點',
      waypoint: '傳送點',
      entrance: '入口',
      exit: '出口',
      boss: '頭目',
      town_s: '皆伐營地',
      mud_entrance: '泥沼陋居',
      exit_woods: '葛瑞爾林',
      myplayer: '入口',
      quest: '任務',
      blacksmith: '鐵匠',
      witch_hut: '女巫小屋',
    }) as Record<string, string>
  )[s] ?? s.replaceAll('_', ' ')
export function matches(event: Objective, kind: Kind, s: string, zone: Zone | undefined) {
  const name = pinName(s).toLowerCase(),
    full = event.name.toLowerCase()
  if (!name) return false
  if (kind === 'boss')
    return (
      event.kind === 'boss' &&
      (full.includes(name) ||
        ((name === '頭目' || name === '頭目候選') &&
          zone?.events.filter((e) => e.kind === 'boss').length === 1))
    )
  if (event.name === 'Mysterious Campsite' && name === '神秘營地') return true
  if (kind === 'start' && full === 'clearfell encampment' && zone?.slug === 'Clearfell') return true
  return name === full || name === event.zh
}

export function search(catalog: Catalog, query: string, act: number) {
  const q = query.trim().toLowerCase()
  const terms = (key: string, z: Zone) =>
    [
      z.zh,
      z.name,
      key,
      ...z.events.filter((e) => !e.to).flatMap((e) => [e.name, e.zh, ...(e.alias ?? [])]),
    ].map((s) => s.toLowerCase())
  return Object.entries(catalog)
    .filter(([key, z]) => z.act === act && terms(key, z).some((t) => t.includes(q)))
    .sort(([ka, a], [kb, b]) =>
      !q ? 0 : Number(terms(kb, b).includes(q)) - Number(terms(ka, a).includes(q)),
    )
}

// A previous zone suggests the public entry only for a plausible campaign
// transition. Portals and waypoints can still put the player elsewhere.
export function entryPoint(
  layout: Layout | undefined,
  frame: Frame,
  zone: Zone | undefined,
  catalog: Catalog,
) {
  const last = frame.from ? catalog[frame.from] : undefined
  if (!last || !zone || !layout || !zone.events.some((e) => e.to === last.slug)) return
  if (!frame.from?.endsWith('_town') && last.level > zone.level) return
  const start = layout.pins.find((p) => p[1] === 'start')
  if (start) return layout.points[start[0]]
}
export function cameraBounds(frame: Frame, reference: Point[] = []) {
  const region: Point[] = [...reference, ...(frame.bounds ?? [])]
  if (frame.player) region.push(frame.player)
  for (const line of frame.trail ?? []) for (const point of line) region.push(point)
  const extent = bounds(region)
  if (!reference.length && region.length) {
    extent.w = Math.max(230, extent.w)
    extent.h = Math.max(170, extent.h)
  }
  return extent
}

// Compose the similarity defined by two measured/reference pairs with the
// current reference transform. Picks are chart-world coordinates, so camera
// motion and viewport dimensions never affect the fitted transform.
export function align(picks: Point[], previous: Transform): Transform | null {
  if (picks.length !== 4) return null
  const [a, u, b, v] = picks
  const real = sub(b, a),
    given = sub(v, u)
  const d = distance(a, b),
    r = distance(u, v)
  if (d < 24 || r < 12) return null
  const ratio = d / r
  if (previous.ratio * ratio < 0.1 || previous.ratio * ratio > 8) return null
  const change = {
    ...identity,
    ratio,
    angle: ((Math.atan2(real[1], real[0]) - Math.atan2(given[1], given[0])) * 180) / Math.PI,
  }
  return {
    angle: (previous.angle + change.angle + 360) % 360,
    ratio: previous.ratio * ratio,
    flip: previous.flip,
    ...(previous.aspect ? { aspect: previous.aspect } : {}),
    offset: add(a, rotate(sub(previous.offset, u), change)),
  }
}

// Scale, rotate or reflect around a world point such as the player or cursor.
export function around(t: Transform, change: Partial<Omit<Transform, 'offset'>>, point: Point): Transform {
  const inv = rotate(sub(point, t.offset), { ...identity, angle: -t.angle, ratio: 1 / t.ratio })
  if (t.flip) inv[0] = -inv[0]
  inv[1] /= t.aspect ?? 1
  const next = { ...t, ...change }
  return { ...next, offset: sub(point, rotate(inv, next)) }
}

// A checkpoint has a similar colour but is a different map feature.
export function waypoint(l?: Layout): Point | undefined {
  const pins = l?.pins.filter(
    ([, kind, s]) => kind === 'beacon' && (s === '傳送點' || s.toLowerCase() === 'waypoint'),
  )
  if (l && pins?.length === 1) return l.points[pins[0][0]]
}
export function alignPoint(t: Transform, projected: Point, target: Point): Transform {
  return { ...t, offset: add(t.offset, sub(target, projected)) }
}
