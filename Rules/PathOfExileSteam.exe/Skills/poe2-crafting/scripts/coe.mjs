// Compiled into a fresh QuickJS guest alongside the matching CoE bundle.
// All IDs, paths and constraints come from the loaded release.
export function coe(r) {
  const data = coedata;
  const get = (table,id)=>DataManager.getEntryFromId(data[table],id);
  const name = row=>coelang[row?.label]??row?.label;
  const league = r.league??'leagueSoftcore';
  const mode = r.mode;
  const module = r.module??({calculate:'calculator',simulate:'simulator'}[mode]??'emulator');
  const paths = [];
  function visit(nodes,branch,prefix=[],parents=[]) {
    for (const {index,elements} of nodes) {
      const row = branch[index];
      const tracking = [...prefix,index], chain = [...parents,row];
      if (row.handler) {
        const item = typeof row.item==='number'?get('items',row.item):null;
        paths.push({tracking,handler:row.handler,name:name(item)??row.label,
          category:chain[0].label, currency:item?.key??row.icon,selector:typeof row.elements==='string'?row.elements:null,
          constraints:chain.flatMap(x=>x.constraints??[]),omens:chain.flatMap(x=>x.omens??[]),
          disabled:chain.some(x=>x.disabled)});
      }
      if (Array.isArray(elements)&&Array.isArray(row.elements)) visit(elements,row.elements,tracking,chain);
    }
  }
  visit(data.methods.modules[module],data.methods.crafting);
  function pricesForLeague() {
    if (league==='items'||!Object.hasOwn(coeprices,league)) throw Error('UNKNOWN_LEAGUE');
    return {...coeprices[league],...r.prices};
  }
  if (mode==='catalog'||mode==='compare') {
    const table = r.table??'methods';
    const tables = [...new Set(['methods','omens','prices','leagues','bases','disabled',...Object.keys(data)])];
    if (!tables.includes(table)) throw Error('UNKNOWN_TABLE');
    let rows;
    if (table==='methods') rows = paths;
    else if (table==='disabled') rows = data.methods.crafting.filter(x=>x.disabled);
    else if (table==='leagues') rows = Object.keys(coeprices).filter(x=>x!=='items');
    else if (table==='prices') rows = Object.entries(pricesForLeague()).map(([key,value])=>({key,value}));
    else {
      const source = table==='omens'?data.methods.omens:table==='bases'?data.items:data[table];
      const list = Array.isArray(source)?source:Array.isArray(source.entries)?source.entries:
        Object.entries(source).map(([key,value])=>({key,value}));
      rows = list.map((row,index)=>({index,...row,name:name(row),itemName:typeof row.item==='number'?name(get('items',row.item)):undefined}));
      if (table==='bases') rows = rows.filter(x=>data.items.craftable.index[x.id]);
    }
    if (mode==='compare') {
      return rows.map(row=>{
        if (typeof row!=='object') return [row,row];
        const {index,...fields}=row;
        const key=table==='methods'?row.tracking.join('.'):row.key??row.action??row.id??index;
        return [String(key),fields];
      });
    }
    const term = (r.query??'').toLowerCase(), offset=r.offset??0;
    const hits = term?rows.filter(x=>JSON.stringify(x).toLowerCase().includes(term)):rows;
    return {tables,table,module,total:hits.length,offset,rows:hits.slice(offset,offset+(r.limit??100))};
  }

  function resolve(step,base) {
    const matches = paths.filter(row=>(!step.handler||row.handler===step.handler)&&
      (!step.tracking||row.tracking.every((x,k)=>step.tracking[k]===x)));
    if (matches.length!==1) throw Error(matches.length?'TRACKING_REQUIRED':'UNKNOWN_METHOD');
    const row = matches[0], tracking=step.tracking??row.tracking;
    // CoE's UI checks base eligibility separately from mutable craft state.
    if (constraints.parse(row.constraints,true,base)!==true) throw Error('INCOMPATIBLE_BASE');
    if (row.disabled) throw Error('DISABLED_METHOD');
    if (row.selector ? tracking.length===row.tracking.length : tracking.length!==row.tracking.length)
      throw Error('INVALID_SELECTOR');
    const method = methods.getCraftingMethod(tracking);
    const omens = (step.omens??[]).map(key=>{
      const entries=data.methods.omens.entries;
      const n=Number.isInteger(key)?key:entries.findIndex(x=>x.action===key);
      if (!entries[n] || !row.omens.includes(entries[n].action)) throw Error('INVALID_OMEN');
      return n;
    });
    if (new Set(omens).size!==omens.length || !Emulator.checkOmenCompatibility(EmulatorManager.convertOmens(omens)))
      throw Error('INCOMPATIBLE_OMENS');
    if (row.selector) {
      if (row.handler==='poe2_essence' && (tracking.length!==3 ||
          get('essences',tracking[2])?.type!==tracking[1])) throw Error('INVALID_ESSENCE');
      if (row.handler==='poe2_essence' && !data.essences.byessences[tracking[2]]?.[base.class.class])
        throw Error('INCOMPATIBLE_ESSENCE');
      if (row.handler==='poe2_distilled_emotions' && !data.emotions.items[tracking[1]]?.[base._classId])
        throw Error('INCOMPATIBLE_EMOTION');
      if (row.handler==='poe2_socketable' && (tracking.length!==3 ||
          !data.socketables.entries[tracking[2]])) throw Error('INVALID_SOCKETABLE');
      if (row.handler==='poe2_distilled_emotions' && (tracking.length!==2 ||
          !data.emotions.items[tracking[1]])) throw Error('INVALID_EMOTION');
    }
    return {method,tracking,omens,flags:step.flags??[],advanced:step.advanced??null};
  }
  function source() {
    if (r.paste) {
      const item=Importer.importFromPaste(r.paste.replaceAll('\r\n','\n').trim());
      const lines = r.paste.match(/^{ (?:Prefix|Suffix) Modifier /gm);
      if (lines && lines.length!==item?._modifierCount) throw Error('IMPORT_MISMATCH');
      if (!item?._itemKey||item.errors||!r.paste.includes(name(item._data))||
          item._ilvl!==Number(r.paste.match(/^Item Level: (\d+)/m)?.[1])) throw Error('IMPORT_MISMATCH');
      return item;
    }
    if (r.item) {
      const item=Importer.importFromExport(structuredClone(r.item));
      const out=item.exportData();
      if (out.i!==r.item.i||out.l!==r.item.l||out.r!==r.item.r||
          JSON.stringify(out.m)!==JSON.stringify(r.item.m)) throw Error('EXPORT_MISMATCH');
      return item;
    }
    const found=data.items.entries.filter(x=>data.items.craftable.index[x.id]&&
      [x.id,x.key,name(x)].includes(r.base));
    if (found.length!==1) throw Error(found.length?'AMBIGUOUS_BASE':'UNKNOWN_BASE');
    // CoE's constructor defaults both property and implicit rolls off.
    // A real fresh base needs both, including remaining tablet uses.
    return items.createItem(found[0].id,r.ilvl,null,[],true,true);
  }
  const describe = item=>({name:name(item._data),item:item.exportData(),open:item._openModifiersPerType,
    modifiers:item.getModifiers().map(({key,values,type,group,fractured,veiled,marked},index)=>
      ({index,key,values,type,group,fractured,veiled,marked}))});
  if (mode==='simulate') {
    const initial=r.simulation?Importer.importFromExport(structuredClone(r.simulation.startItem)):source();
    const simulation = r.simulation??{
      game:'poe2',startItem:initial.exportData(),topIndex:r.steps.length,
      steps:r.steps.map((step,k)=>{
        const {tracking,omens,flags,advanced}=resolve(step,initial);
        return {id:step.id??String(k+1),index:k+1,action:tracking,omens,flags,advanced,
          links:step.links??[],start:step.start??null,end:step.end??null,
          failure:step.failure??(k===r.steps.length-1?'end':'restart')};
      })
    };
    if (simulation.game!=='poe2') throw Error('WRONG_GAME');
    const ids=new Set(simulation.steps.map(x=>x.id));
    if (ids.size!==simulation.steps.length) throw Error('DUPLICATE_STEP');
    for (const step of simulation.steps) {
      if (r.simulation&&step.action) resolve({tracking:step.action,omens:step.omens??[]},initial);
      if (!['loop','end','restart'].includes(step.failure) ||
          step.links.some(link=>!ids.has(link.target))) throw Error('INVALID_LINK');
    }
    Object.assign(simulation,{generationType:'fixed',fixedType:'actions',targetQuantity:r.trials,
      baseItemCost:r.baseCost??simulation.baseItemCost??0,storeItems:r.store!==0,
      numberStored:r.store??1,distributionTables:true});
    const priceTable=pricesForLeague();
    const pr=new GameSimulatorProcessor({data,lang:coelang,prices:{...coeprices,[league]:priceTable},
      simulation,league,defaultPricing:'Metadata/Items/Currency/CurrencyModValues',
      userPrices:{},stopOnFirstSuccess:r.stopOnFirstSuccess??false});
    // The worker flushes its ledger on restart/end and prepares an unused
    // next base. Count only runs which actually execute a step, including a
    // partial final run when the action budget expires.
    let bases=0;
    const runStep=pr.runStep;
    pr.runStep=function() {
      bases=this._runCount;
      return runStep.call(this);
    };
    const result=processWorker(pr);
    const counts={...result.costs};
    for (const [key,n] of Object.entries(pr._runSpending)) counts[key]=(counts[key]??0)+n;
    const baseCurrency=gameConstants.simulatorBaseItemCurrency;
    if (simulation.baseItemCost) counts[baseCurrency]=(counts[baseCurrency]??0)+simulation.baseItemCost*bases;
    const spending=bill(counts,priceTable);
    return {simulation,result,bases,baseCurrency,spending,
      observedDPerSuccess:result.completed&&spending.totalD!==null?spending.totalD/result.completed:null};
  }

  let item=source();
  if (mode==='inspect') return describe(item);
  const pool=ModsManager.categorizeModpool(ModsManager.getModpool(item.classId,true,true));
  Emulator.setModpool(pool);
  Emulator.setSimulationMode();
  Emulator.setItem(item);
  if (mode==='pool'||mode==='calculate') {
    const action=r.action?resolve(r.action,item):{omens:[],flags:[]};
    const {method,tracking,omens}=action;
    if (method && constraints.parse(methods.appendConstraintsFromParents(tracking,method.constraints??[]),
        false,item)!==true) throw Error('INCOMPATIBLE_STATE');
    const fullitem=item.exportData();
    const old=method?.reroll?structuredClone(item.getModifiers()):null;
    if (old) item.storeModifiers(method.reroll);
    const parameters=method?Emulator.getHandlerParameters(method.handler,tracking,EmulatorManager.convertOmens(omens)):
      new rollAffixParameters();
    const tags=new tagEffects();
    for (const tag of r.show??[]) tags.addMatch(tag);
    for (const tag of r.hide??[]) tags.addBlock(tag);
    const modpool=ModsManager.getFilteredModPool(pool,tags,item,parameters,old);
    if (mode==='calculate') {
      const use=Emulator.runMethodSpending(method,tracking);
      const unit=bill(use,pricesForLeague());
      const pr=new GameCalculatorProcessor({data,...action,item:item.exportData(),fullitem,
        fullmodpool:pool,modpool,parameters,requirements:r.requirements});
      const result=processWorker(pr);
      if (!Array.isArray(result?.outcome)||result.outcome.some(p=>!Number.isFinite(p)||p<0||p>1+1e-9))
        throw Error('INVALID_PROBABILITY');
      return {action,requirements:r.requirements,result,methodOnly:unit,independent:result.outcome.map(p=>({
        attempts:p?1/p:null,methodOnlyD:p&&unit.totalD!==null?unit.totalD/p:null,
        confidence:1-Math.pow(1-p,r.attempts??1),
        attemptsFor90:p===1?1:p?Math.ceil(Math.log(0.1)/Math.log1p(-p)):null
      }))};
    }
    const options=Object.entries(modpool.raw).map(([id,weight])=>{
      const m=get('mods',+id);
      return {...m,name:name(m),type:ModsManager.getModifierType(+id),weight,
        tier:ModsManager.getModifierTierForBase(m.id,m.group,item._data.class,false),
        share:weight/modpool.totalWeight};
    });
    return {totalWeight:modpool.totalWeight,byType:modpool.totalWeightPerType,options};
  }

  function processWorker(pr) {
    let status;
    do {
      status=pr.process();
      if (status.status===false) throw Error('PROCESSOR_REJECTED');
    } while (status.proceed!==false);
    if (mode==='simulate') pr.setReturnData();
    if (pr._error||pr.getLastStatus()!==true) throw Error('PROCESSOR_FAILED');
    return pr.getReturnData();
  }
  function bill(counts,prices) {
    let total=0;
    const missing=[];
    for (const [key,n] of Object.entries(counts)) {
      if (!Number.isFinite(prices[key])) missing.push(key);
      else total+=prices[key]*n;
    }
    return {league,counts,missing,totalD:missing.length?null:total};
  }
  const history=[],counts={},start=describe(item);
  for (const step of r.steps) {
    const {method,tracking,omens,flags,advanced}=resolve(step,item);
    const handler=method.handler;
    let event=null,picks=null;
    if (handler.includes('mark')) {
      const mod=item.getModifiers()[step.index];
      if (!Number.isInteger(step.index)||!mod||mod.marked||mod.fractured||
          (handler.startsWith('bloodmark')&&mod.type!==2)) throw Error('MARK_TARGET');
      item.setSourceCalculator();
      event={target:{closest:()=>({getAttribute:()=>String(step.index)})}};
    } else item.setSourceSimulator();
    if (handler==='reveal') globalThis.processor={setRevealPicks:ids=>{picks=ids;}};
    const outcome=Emulator.emulate(method,tracking,omens,item,advanced??{},false,flags,event);
    if (outcome.result!==true) throw Error('ACTION_REJECTED_'+(history.length+1));
    item=outcome.item;
    if (outcome.copies) {
      Emulator.routeSpending(method,tracking);
      const sulphur=DataManager.getSulphurCost(item,method);
      if (sulphur) Emulator.consume(gameConstants.allflameCurrencyItem,sulphur);
      outcome.spending=Emulator.actionSpending;
      if (!outcome.copies[step.copy]) throw Error('SELECT_COPY');
      item=outcome.copies[step.copy];
    }
    if (handler==='reveal') {
      const index=item.getModifiers().findIndex(x=>x.veiled&&!x.revealed);
      if (!picks?.length||index<0) throw Error('REVEAL_FAILED');
      const selected=(step.prefer??[]).map(key=>picks.find(id=>get('mods',id).key.startsWith(key)))
        .find(id=>id!==undefined)??picks[0];
      item.removeModifier(index);
      item.addModifier(selected,false,true,false,false,false,null,null,true);
    }
    for (const [key,n] of Object.entries(outcome.spending))
      counts[key]=(counts[key]??0)+n;
    history.push({handler,tracking,picks:picks?.map(id=>get('mods',id).key),
      copies:outcome.copies?.map(x=>x.exportData()),spent:outcome.spending,...describe(item)});
  }
  return {start,history,...describe(item),spending:bill(counts,pricesForLeague())};
}
