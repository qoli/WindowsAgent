import {test} from 'bun:test';
import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';
import {release} from './upstream.mjs';
import {withEngine} from './runtime.mjs';

function page(patch, engine, lang = patch) {
  return `<script src="packages/files/package_poe2.js?v=${engine}"></script>
    <script src="/json/poe2/${patch}/data.json?v=22"></script>
    <script src="json/poe2/${lang}/localization/english.json?v=33"></script>`;
}

test('each load follows patch and same-patch asset revisions', async () => {
  const a = await release(page('1.2.3','11'));
  assert.equal(a.versions.patch,'1.2.3');
  assert.equal(a.urls[0],'https://beta.craftofexile.com/packages/files/package_poe2.js?v=11');
  assert.equal((await release(page('1.2.3','14'))).versions.engine,'14');
  assert.equal((await release(page('2.0','12'))).versions.patch,'2.0');
});

test('mixed patches, missing versions and off-site resources fail closed', async () => {
  await assert.rejects(release(page('1.0','11','0.5')), /RELEASE_MISMATCH/);
  await assert.rejects(release(page('1.0','')), /RELEASE_UNKNOWN/);
  const foreign = page('1.0','11').replace('/json/', 'https://example.org/json/');
  await assert.rejects(release(foreign), /RELEASE_UNKNOWN/);
});

test('guest has no host bindings and an incompatible bundle cannot start analysis', async () => {
  const check = 'if (["Bun","process","fetch","require","WebSocket"].some(k=>k in globalThis)) throw Error("HOST_ACCESS");';
  await assert.rejects(withEngine([check + 'throw Error("NO_BINDINGS")'],assert.fail), /NO_BINDINGS/);
  await assert.rejects(withEngine([],assert.fail), /ENGINE_INCOMPATIBLE/);
});

test('malformed and unsupported requests fail before upstream access', () => {
  const runner = fileURLToPath(new URL('./run.mjs',import.meta.url));
  for (const input of ['{', '{"paste":"稀有度: 稀有"}', '{"paste":"plain"}',
    '{"mode":"check","url":"https://example.org"}', '{"paste":"","trials":20001}']) {
    const result = spawnSync(process.execPath,[runner],{input,encoding:'utf8'});
    assert.equal(result.status,1);
    const out = JSON.parse(result.stdout);
    assert.equal(out.error,'INVALID_REQUEST');
    assert.equal(out.upstream,undefined);
    assert.equal(out.analysis,undefined);
  }
});

import {cost, rates, validateChest} from './cost.mjs';
const seed = await Bun.file(new URL('../references/chest.json',import.meta.url)).json();

test('magic chest inputs exclude extra fields, unsupported rolls and invented currencies', () => {
  assert.equal(validateChest(seed),seed);
  for (const fields of [{sockets:4},{price:{amount:1,currency:'gold'}},
    {prefix:{key:'IncreasedLife8',value:130}},{url:'https://example.org'},{goal:{cold:0}}])
    assert.throws(() => validateChest({...seed,...fields}),/INVALID_CHEST/);
});

test('only use matching league price assets and require a divine numeraire', async () => {
  const html = page('1.0','11');
  const tag = '<script src="json/poe2/1.0/prices.json?v=44"></script>';
  assert.equal((await release(html+tag,true)).versions.prices,'44');
  await assert.rejects(release(html+tag.replace('1.0','1.1'),true),/RELEASE_MISMATCH/);
  await assert.rejects(release(html,true),/RELEASE_UNKNOWN/);
  assert.throws(() => rates('coeprices={"leagueSoftcore":{}};'),/PRICE_UNAVAILABLE/);
  assert.throws(() => rates('coeprices={"leagueSoftcore":{"Metadata/Items/Currency/CurrencyModValues":2}};'),/PRICE_UNIT/);
});

test('charge failures by reach, finish once, and never price impossible wins', () => {
  const prices = {exalted:1,essence:2,omen:3,scrap:1,socket:2,iron:3,body:4};
  const route = {essence:'essence',pass:0.5,omen:true,reach:[0.5,0.25,0.125],probability:0.125};
  const report = cost(seed,{routes:[route,{...route,probability:0}]},prices);
  assert.equal(report.finishD,28);
  assert.deepEqual(route.expected,{attemptD:5.375,attempts:8,exalted:7,omens:4,totalD:71,materialsD:63});
  assert.equal(report.routes[1].expected,null);
  assert.equal(cost({...seed,sockets:3},{routes:[]},prices).finishD,30);
  assert.throws(() => cost(seed,{routes:[{...route,probability:0.6}]},prices),/INVALID_ROUTE/);
});
