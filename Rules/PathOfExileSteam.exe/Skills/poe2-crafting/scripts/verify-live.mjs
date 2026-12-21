// Opt-in release checks. No game connection or saved CoE data.
import assert from 'node:assert/strict';
import {download,release,workerAsset} from './upstream.mjs';
import {withEngine} from './runtime.mjs';
import {inventory} from './library.mjs';
import {validate} from './request.mjs';

const html=await download();
const {versions,urls}=await release(html,true);
const scripts=await Promise.all(urls.map(url=>download(url)));
const fixture=async name=>Bun.file(new URL('../references/'+name+'.json',import.meta.url)).json();
const {paste}=await fixture('example');
const check=await fixture('calculate');
const sim=await fixture('simulate');
const report={versions,paths:[],failed:[]};

// Fixtures describe the tracking layout exercised on 1.0.0.5.2. Selectors
// are data-dependent. Unknown paths must be investigated on release changes.
function example(path) {
  const [group,k]=path.tracking;
  const armour='Slipstrike Vest', ring='Iron Ring', weapon='Wooden Club', wand='Withered Wand';
  const jewel='Emerald',amulet='Crimson Amulet';
  const trans={handler:'poe2_transmutation'},alchemy={handler:'poe2_alchemy'};
  let base=armour,ilvl=81,pre=[],tracking=path.tracking,index;
  switch (group) {
    case 0:
      base=({10:'Breach Tablet',12:weapon,13:wand,15:'Lesser Life Flask',17:weapon,18:wand,19:ring})[k]??armour;
      if (k===1||k===2) pre=[trans];
      if (k>=4&&k<=10) pre=[alchemy];
      break;
    case 1: base=jewel; pre=[alchemy]; tracking=[1,1122]; break;
    case 2: pre=[k<3?trans:alchemy]; tracking=[2,k,[58,63,64,36,48,85][k]]; break;
    case 3:
      pre=[alchemy];
      base=[ring,ring,weapon,armour,ring,weapon,armour,ring,jewel,weapon,armour,'Waystone (Tier 11)'][k];
      if (k>=4&&k<=6) ilvl=60;
      break;
    case 4: pre=[{handler:'artificer'}]; tracking=[4,0,0]; break;
    case 5: base=jewel; break;
    case 6: base=ring; break;
    case 7: base=[armour,weapon,armour,ring,jewel][k]; pre=[alchemy,{tracking:[0,9]}]; break;
    case 8: pre=[alchemy]; break;
    case 9:
      base=k<4?weapon:k<8?armour:k<12?ring:[jewel,weapon,armour,ring,amulet,armour][k-12];
      pre=[alchemy];
      if ([0,4,8].includes(k)) ilvl=60;
      if ([3,7,11].includes(k)) ilvl=35;
      if (k===17) pre.push({tracking:[9,5],index:0});
      else index=k>=13?2:0;
      break;
    case 11: break;
    case 12: pre=[alchemy,{tracking:[3,10]}]; break;
    default: throw Error('UNMAPPED_CATEGORY');
  }
  return validate({mode:'emulate',base,ilvl,steps:[...pre,{tracking,index,handler:path.handler}]});
}

await withEngine(scripts,run=>{
  const catalog=run({mode:'catalog',limit:1000});
  assert.equal(catalog.total,catalog.rows.length);
  for (const row of catalog.rows) {
    const input=example(row);
    const entry={handler:row.handler,tracking:row.tracking,rejections:[]};
    // Fresh synthetic prefixes, corruption outcomes and conversion targets
    // can be ineligible. Only reroll rejected game states, never adapter errors.
    for (let n=0;n<64;n++) {
      try {
        const out=run(input);
        assert.equal(out.history.length,input.steps.length);
        assert.equal(out.history.at(-1).handler,row.handler);
        assert.ok(out.item.i);
        entry.success=true;
        break;
      } catch (e) {
        entry.rejections.push(e.message);
        if (!/^(ACTION_REJECTED_\d+|MARK_TARGET)$/.test(e.message)) break;
      }
    }
    (entry.success?report.paths:report.failed).push(entry);
  }
  assert.ok(run({mode:'inspect',base:'Breach Tablet',ilvl:81}).item.ip[0].length);
  const start=run({mode:'inspect',paste});
  assert.deepEqual(run({mode:'inspect',item:start.item}).item,start.item);
  const pool=run({mode:'pool',base:check.base,ilvl:check.ilvl,action:check.action});
  assert.ok(pool.options.some(m=>m.group===98&&m.key==='IncreasedLife1'));
  const rare=run({mode:'emulate',paste,steps:[{handler:'poe2_exalted',omens:['OmenOnExaltAddPrefixes']}]});
  assert.equal(rare.open[1],0);
  const saved=inventory({tabs:[{name:'Crafts',items:[]}],operations:[
    {action:'put',tab:'Crafts',item:rare.item},{action:'get',tab:'Crafts',index:0}
  ]},item=>run({mode:'inspect',item}));
  const resumed=run({mode:'emulate',item:saved.selected[0].item,steps:[{handler:'poe2_exalted'}]});
  assert.equal(resumed.open[2],0);
  assert.equal(resumed.modifiers.length,6);
  assert.throws(()=>run({mode:'emulate',paste,steps:[check.action]}),/ACTION_REJECTED/);
  assert.throws(()=>run({mode:'emulate',paste,steps:[{handler:'blacksmith_whetstone'}]}),/INCOMPATIBLE_BASE/);
});
for (const [kind,request] of [['calculator',check],['simulator',sim]]) {
  const asset=workerAsset(html,kind);
  versions[kind]=asset.version;
  const bundle=await download(asset.url);
  const output=await withEngine([bundle,...scripts.slice(1)],run=>{
    const first=run(validate(request));
    if (kind==='simulator') {
      const resumed=run(validate({mode:'simulate',simulation:first.simulation,trials:10}));
      assert.equal(resumed.result.count,10);
      const two=run(validate({mode:'simulate',base:check.base,ilvl:81,trials:11,baseCost:2,
        steps:[{...check.action,links:[{target:'2',priority:0,requirements:null}]},
          {handler:'poe2_augmentation'}]}));
      assert.equal(two.result.completed,5);
      assert.equal(two.bases,6);
      assert.equal(two.spending.counts[two.baseCurrency],12);
      assert.equal(two.spending.counts['Metadata/Items/Currency/CurrencyUpgradeToMagic'],6);
    }
    return first;
  });
  if (kind==='calculator') {
    report.probability=output.result.outcome[0];
    assert.ok(report.probability>0&&report.probability<1);
  } else {
    assert.equal(output.result.count,sim.trials);
    assert.equal(output.bases,sim.trials);
    assert.ok(output.spending.totalD>0);
    report.hits=output.result.completed;
    report.actions=output.result.count;
    const p=report.probability;
    assert.ok(Math.abs(report.hits/report.actions-p)<6*Math.sqrt(p*(1-p)/report.actions));
  }
}
report.passed=report.paths.length;
console.log(JSON.stringify(report));
if (report.failed.length) process.exitCode=1;
