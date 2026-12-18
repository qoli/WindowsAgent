import type { Catalog, Objective, Zone } from './model.ts'
import { categories } from './model.ts'

// Route and rewards cross-checked against the sources linked in Inspector.
// Only annotate exits already present in the public area data. Graph position
// is never used as an instance coordinate or an input to V9.
const route5 = [
  'G5_1',
  'G5_town',
  'G5_2',
  'G5_3_1',
  'G5_5',
  'G5_7',
  'G5_8_1',
  'G5_9',
  'G5_10',
  'G5_11',
  'G5_12',
  'G5_13',
  'G5_14',
  'G5_15',
  'G5_16',
]
const optional5: Record<string, string> = {
  G5_4: '支線 · 武器組天賦書',
  G5_6: '支線 · 武器組天賦書',
  G5_8_2: '支線 · +40 精魂',
}
const objectives: Record<string, [string, string]> = {
  'Beira of the Rotten Pack': ['+10% 冰冷抗性', '拾取並使用頭目掉落的任務物品。'],
  Waterwheel: ['最大生命增加 5%', '清理水車的阻塞後回報任務，使用神秘藥瓶。'],
  'Thrax, Cyclops of Trarthus': ['支線 · 武器組天賦書', '帶回 Veronica，交付任務並使用天賦書。'],
  'Heart of the Blight': ['支線 · +40 精魂', '摧毀凋落之心，擊敗隨後出現的敵人，拾取並使用頭骨。'],
  'Armando, the Showman': ['支線 · 武器組天賦書', '擊敗頭目後拾取並使用天賦書。'],
  'Siro, the Tortured Beast': ['主線頭目', '找齊四座半身像，依名字放到對應底座上。'],
  'Caelus, Blighted Knight': ['可選頭目', '主線前往塞西莉亞的花園。凋落陵墓是取得精魂獎勵的支線。'],
  'Lumerius, the Saviour': ['章節頭目', '擊敗魯默里厄斯，完成第五章。'],
}

export function targets(catalog: Catalog, event: Objective) {
  return event.to ? Object.keys(catalog).filter((k) => catalog[k].slug === event.to) : []
}
export function routeLabel(zone: Zone, event: Objective, catalog: Catalog) {
  const ids = targets(catalog, event)
  if (ids.length !== 1) return categories.exit
  const dest = ids[0]
  if (zone.act === 5) {
    if (optional5[dest]) return optional5[dest]
    const i = route5.findIndex((id) => catalog[id]?.slug === zone.slug)
    if (i >= 0 && route5.indexOf(dest) === i + 1) return '主線前往'
    if (i >= 1 && route5.indexOf(dest) === i - 1) return '主線上區'
  }
  return categories.exit
}
export function objectiveText(zone: Zone, event: Objective, catalog: Catalog) {
  if (event.to) return [routeLabel(zone, event, catalog)]
  if (Object.hasOwn(objectives, event.name)) return objectives[event.name]
  if (event.kind === 'boss' && zone.act === 5) {
    if (
      ['Ursea, Matron of the Slumborn', 'The Profane Colossus', 'Phanos, Last Disciple of Auria'].includes(
        event.name,
      )
    )
      return ['可選頭目']
    return ['主線頭目']
  }
  return [categories[event.kind]]
}

// Some area records list the boss name and its world-map label separately.
// Keep the localized label available in details and in search.
const alternateNames: Record<string, string> = {
  'Ervig, the Rotten Druid': 'The Rotten Druid',
  'Rudja, Dread Engineer': 'Rudja, the Dread Engineer',
  'Diamora, Song of Death': 'Diamora, the Song of Death',
  'Benedictus, First Herald': 'Benedictus, First Herald of Utopia',
  'Tavakai, Tukohama Chieftain': 'Tavakai, the Chieftain',
  'Lumerius, Bringer of Utopia': 'Lumerius, the Saviour',
  'The Divine Sekhema': 'Asala, the Divine Sekhema',
  'The Prodigium': 'Doryani, the Prodigium',
  'The Ngakuramakoi': 'Tavakai, the Ngakuramakoi',
}
const sites = new Set([
  'Rite of Blood',
  "The Hooded One's Request",
  "Doryani's Triumph",
  'Theater of Flesh',
  'Reverent Fountain',
  "Auria's Last Disciple",
  'Source of the Blight',
  'The Dining Hall',
  'The Ceremony',
  "The Order's Gavel",
  'Church of the Fractured',
])
export function prepareCampaign(catalog: Catalog): Catalog {
  for (const zone of Object.values(catalog)) {
    zone.events = zone.events.filter((e) => {
      if (e.kind !== 'boss') return true
      const canonical = zone.events.find(
        (other) => other.name === alternateNames[e.name] && other.kind === 'boss',
      )
      if (canonical) {
        canonical.alias = [e.name, e.zh]
        return false
      }
      if (sites.has(e.name)) e.kind = 'event'
      return true
    })
  }
  return catalog
}
