import {test, expect} from 'bun:test'
import {quote} from './run.mjs'

const orb = {type: 'Currency', name: 'Test Orb'}
const request = (...items) => ({league: 'Test', items})
const source = () => ({
  core: {primary: 'divine', rates: {chaos: 20, exalted: 300}},
  items: [{id: 'test', name: 'Test Orb'}],
  lines: [{id: 'test', primaryValue: 0.5, volumePrimaryValue: 0, sparkline: {totalChange: -4}}]
})

test('groups queries by category and preserves input order and quantities', async () => {
  const calls = []
  const result = await quote(request(orb, {...orb, type: 'Runes', quantity: 2},
    {...orb, name: 'test'}), (league, type) => {
    calls.push([league, type])
    return source()
  })
  expect(calls).toEqual([['Test','Currency'], ['Test','Runes']])
  expect(result.rows[1].subtotal.divine).toBe(1)
  expect(result.rows[0]).toMatchObject({volumeDivine: 0, changePercent: -4})
  expect(result.total).toEqual({divine: 2, chaos: 40, exalted: 600})
})

test('no partial total presented as complete', async () => {
  const result = await quote(request(orb, {...orb, name: 'Test O'}), source)
  expect(result.rows[1].status).toBe('MISSING')
  expect(result.pricedSubtotal.divine).toBe(0.5)
  expect(result.total).toBeNull()
})

test('duplicate quotes and invalid prices stay unknown', async () => {
  const data = source()
  data.lines[0].primaryValue = null
  expect((await quote(request(orb), () => data)).rows[0].status).toBe('UNPRICED')
  data.lines.push(data.lines[0])
  expect((await quote(request(orb), () => data)).rows[0].status).toBe('AMBIGUOUS')
})

test('rejects bad selectors, quantities and unsupported responses', async () => {
  await expect(quote({character: '../x', items: [orb]}, source)).rejects.toThrow('INVALID_LEAGUE_SELECTOR')
  await expect(quote(request({...orb, quantity: 0}), source)).rejects.toThrow('INVALID_ITEM')
  await expect(quote(request(orb), () => ({items: [], lines: []}))).rejects.toThrow('EMPTY_CATEGORY')
  await expect(quote(request(orb), () => ({...source(), core: {}}))).rejects.toThrow('INVALID_SOURCE')
})
