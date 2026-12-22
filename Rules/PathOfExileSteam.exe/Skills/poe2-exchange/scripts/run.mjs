import {homedir} from 'node:os'
import {join} from 'node:path'

function fail(code, details = {}) {
  throw Object.assign(new Error(code), {report: {code, ...details}})
}

const text = value => typeof value === 'string' && value.trim() && value.length <= 160
const positive = value => Number.isFinite(value) && value > 0
const fields = (obj, keys) => obj && Object.keys(obj).every(key => keys.includes(key))

async function leagueOf({character, league}) {
  if (character === undefined && text(league)) return {league: league.trim()}
  if (league !== undefined || !text(character) || /[/\\\x00]/.test(character) ||
      ['.', '..'].includes(character)) fail('INVALID_LEAGUE_SELECTOR')
  const root = process.env.XDG_STATE_HOME || join(homedir(), '.local/state')
  const path = join(root, 'windowsagent/poe2/userProfile', character, 'data/poe_profile.json')
  const {profile} = await Bun.file(path).json().catch(() => fail('PROFILE_UNAVAILABLE'))
  if (profile?.character?.name !== character || !text(profile.character.league))
    fail('PROFILE_MISMATCH')
  return {league: profile.character.league, profileFetchedAt: profile.fetchedAt ?? null}
}

async function overview(league, type) {
  const url = new URL('https://poe.ninja/poe2/api/economy/exchange/current/overview')
  url.search = new URLSearchParams({league, type})
  const res = await fetch(url, {signal: AbortSignal.timeout(15000), redirect: 'error'})
    .catch(() => fail('NETWORK_ERROR', {type}))
  if (!res.ok) fail('HTTP_ERROR', {type, status: res.status})
  return res.json().catch(() => fail('INVALID_SOURCE', {type}))
}

export async function quote(request, load = overview) {
  if (!fields(request, ['league','character','items']) || !Array.isArray(request.items) ||
      !request.items.length || request.items.length > 100) fail('INVALID_REQUEST')
  const groups = new Map()
  for (const item of request.items) {
    if (!fields(item, ['type','name','quantity']) || !text(item.name) ||
        !text(item.type) || !/^[A-Za-z][A-Za-z0-9]{0,49}$/.test(item.type) ||
        (item.quantity !== undefined && (!Number.isSafeInteger(item.quantity) || item.quantity < 1)))
      fail('INVALID_ITEM')
    groups.set(item.type, null)
  }
  const selector = await leagueOf(request)
  let rates
  for (const type of groups.keys()) {
    const data = await load(selector.league, type)
    const core = data?.core
    if (!Array.isArray(data?.items) || !Array.isArray(data.lines)) fail('INVALID_SOURCE', {type})
    if (!data.lines.length) fail('EMPTY_CATEGORY', {type})
    if (core?.primary !== 'divine' || !positive(core.rates?.chaos) || !positive(core.rates.exalted) ||
        !data.items.every(i => text(i?.name) && text(i.id)) || !data.lines.every(i => text(i?.id)))
      fail('INVALID_SOURCE', {type})
    rates ??= {divine: 1, exalted: core.rates.exalted, chaos: core.rates.chaos}
    groups.set(type, data)
  }
  const amounts = value => Object.fromEntries(Object.entries(rates).map(([key, rate]) => [key, value * rate]))
  const rows = request.items.map(({type, name, quantity = 1}) => {
    const {items, lines} = groups.get(type)
    const key = name.trim().toLowerCase()
    const matches = items.filter(i => [i.name, i.id].some(s => s.toLowerCase() === key))
    const row = {type, name, quantity}
    if (matches.length !== 1) return {...row, status: matches.length ? 'AMBIGUOUS' : 'MISSING'}
    const [item] = matches
    const prices = lines.filter(i => i.id === item.id)
    if (prices.length > 1) return {...row, status: 'AMBIGUOUS'}
    const [line] = prices
    if (!positive(line?.primaryValue)) return {...row, status: 'UNPRICED'}
    const {primaryValue, volumePrimaryValue, sparkline} = line
    return {...row, id: item.id, name: item.name, status: 'PRICED',
      unit: amounts(primaryValue), subtotal: amounts(primaryValue * quantity),
      volumeDivine: Number.isFinite(volumePrimaryValue) ? volumePrimaryValue : null,
      changePercent: Number.isFinite(sparkline?.totalChange) ? sparkline.totalChange : null}
  })
  const pricedSubtotal = amounts(rows.reduce((sum, row) => sum + (row.subtotal?.divine ?? 0), 0))
  return {source: 'poe.ninja PoE2 Exchange', ...selector, fetchedAt: new Date().toISOString(),
    rates, rows, pricedSubtotal, total: rows.every(row => row.status === 'PRICED') ? pricedSubtotal : null}
}

if (import.meta.main) {
  try {
    const input = await Bun.stdin.text()
    let request
    try { request = JSON.parse(input) } catch { fail('INVALID_JSON') }
    console.log(JSON.stringify(await quote(request)))
  } catch (error) {
    console.error(JSON.stringify(error.report ?? {code: 'EXCHANGE_ERROR'}))
    process.exitCode = 1
  }
}
