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

import {hideRates} from './cost.mjs';
test('recovery requires opt-in and two unique divine mark prices', () => {
  assert.throws(()=>validateChest({...seed,recovery:'yes'}),/INVALID_CHEST/);
  assert.equal(validateChest({...seed,recovery:true}).recovery,true);
  const lines = [{id:'incurable-hide',primaryValue:1},{id:'undying-hide',primaryValue:5}];
  const read = (primary,lines)=>hideRates(JSON.stringify({core:{primary},lines}));
  assert.deepEqual(read('divine',lines),{incurable:1,undying:5});
  assert.throws(()=>read('chaos',lines),/MARK_UNIT/);
  assert.throws(()=>read('divine',lines.slice(1)),/MARK_PRICE/);
  assert.throws(()=>read('divine',[...lines,lines[0]]),/MARK_PRICE/);
});

test('charge mutually exclusive rescues only on eligible attempts', () => {
  const prices = {exalted:1,essence:2,omen:3,scrap:1,socket:2,iron:3,body:4,
    rib:2,fluxCold:4,incurable:10};
  const route = {essence:'essence',pass:1,omen:false,reach:[1,1,0.5],probability:0.25,
    extras:{rib:0.125,fluxCold:0.25,incurable:0.25}};
  cost(seed,{routes:[route]},prices);
  assert.deepEqual(route.expected.materials,{rib:0.5,fluxCold:1,incurable:1});
  assert.equal(route.expected.totalD,65);
  assert.throws(()=>cost(seed,{routes:[{...route,extras:{rib:-1}}]},prices),/INVALID_SUPPLIES/);
});

import {recovery} from './recovery.mjs';
test('recovery separates reveal, wrong conversion, fracture and early stop branches', () => {
  const mods = ['ColdResist1','FireResist1','Other'].map((key,i)=>({key,id:i+1,group:i,minlvl:50}));
  const entry = id=>mods[id-1];
  const rare = {
    copy(){return this;},addModifier(){},getModifiers(){return [];},
    getConversions(){return [{from:2,to:1},{from:4,to:1}];},canAddModifier(){return true;}
  };
  // Inject synthetic CoE globals in the same fashion as the isolated guest.
  const simulate = Function('ModsManager','rollAffixParameters','GameEmulator','gameConstants',
    'return '+recovery.toString())({
      getModifierType:()=>2,
      getFilteredModPool:(_pool,_tags,_item,p)=>({raw:{1:1,2:1,3:1},totalWeight:p.all?6:3})
    },class {},{DESECRATION_MOD_SPAWN_RATE:[1,0,0]},{veiledPicksNumber:3});
  const input = {rare,entry,share:()=>1,other:'Cold',open:0.1,pp:0.25,
    em:{exaltedParams:a=>({all:!a.length}),getHandlerParameters:()=>({_minimumModifierLevel:0})},
    route:{pass:1,probability:0.1,reach:[1,2/3,0.35]},forced:{probability:0.1}};
  const cases = simulate(input);
  const get = policy=>cases.find(r=>r.policy===policy);
  const close = (a,b)=>assert.ok(Math.abs(a-b)<1e-10);
  close(get('rib-stop').probability,0.1+0.1/3);
  close(get('flux').probability,0.15);
  close(get('flux').reach[1],5/6);
  close(get('flux-undying').extras.undying,0.1);
  close(get('rib-flux-incurable').extras.fluxCold,0.2/3);
  close(get('rib-flux-incurable').probability,0.1*2/3+0.2*(1/3+1/6+1/9));
  assert.throws(()=>simulate({...input,forced:{probability:0}}),/DEPENDENT_SUFFIX/);
});

import {inventory,compare} from './library.mjs';
import {validate} from './request.mjs';
import {workerAsset} from './upstream.mjs';

test('worker version is manifest-selected, pinned to the exact upstream asset',()=>{
  const path='packages/files/package_worker_calculator_processor_poe2.js?v=101';
  const manifest=JSON.stringify({calculatorProcessor:path});
  assert.equal(workerAsset(manifest.replaceAll('/','\\/'),'calculator').version,'101');
  for (const invalid of [manifest+manifest,manifest.replace('packages','https://example.org/packages'),
    manifest.replace('101','bad'),manifest.replace('poe2','poe1')])
    assert.throws(()=>workerAsset(invalid,'calculator'),/WORKER_MANIFEST/);
  assert.throws(()=>workerAsset(manifest,'simulator'),/WORKER_MANIFEST/);
});

test('public examples are valid, no guest script or worker URL input',async()=>{
  for (const name of ['calculate','simulate','emulate']) {
    const input=await Bun.file(new URL('../references/'+name+'.json',import.meta.url)).json();
    assert.equal(validate(input),input);
    assert.throws(()=>validate({...input,script:'bad'}));
    assert.throws(()=>validate({...input,url:'https://example.org'}));
    assert.throws(()=>validate({...input,item:{}}));
  }
  for (const r of [{mode:'simulate',base:'A',ilvl:80,trials:0,steps:[{handler:'x'}]},
    {mode:'compare',from:'1&game=poe1'},{mode:'catalog',limit:1e9},
    {mode:'emulate',item:{},steps:[{tracking:[-1]}]}]) assert.throws(()=>validate(r));
});

test('inventory edits are atomic, nonempty tabs are preserved and copies independent',()=>{
  const item={i:'test',m:[]},tabs=[{name:'a',items:[item]}];
  const apply=(...operations)=>inventory({tabs,operations},item=>({item}));
  const out=apply({action:'create',tab:'b'},{action:'move',tab:'a',index:0,to:'b'},
    {action:'drop',tab:'a'},{action:'get',tab:'b',index:0});
  assert.deepEqual(out.selected,[{item}]);
  assert.equal(tabs[0].items.length,1);
  assert.throws(()=>apply({action:'drop',tab:'a'}),/TAB_NOT_EMPTY/);
  assert.throws(()=>apply({action:'create',tab:'a'}),/INVALID_TABS/);
  assert.throws(()=>apply({action:'move',tab:'a',to:'c',index:0}),/UNKNOWN_TAB/);
});

test('patch diff matches keys independently of order, paginates and rejects collisions',()=>{
  const a=[['a',1],['b',2],['c',3]],b=[['c',3],['a',4],['d',5]];
  const diff=compare(a,b,{offset:1,limit:1});
  assert.deepEqual(diff.counts,{added:1,removed:1,changed:1});
  assert.equal(diff.rows[0].key,'b');
  assert.throws(()=>compare([...a,a[0]],b,{}),/AMBIGUOUS_KEYS/);
});
