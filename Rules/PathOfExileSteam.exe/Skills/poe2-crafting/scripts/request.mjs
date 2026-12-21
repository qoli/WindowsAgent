const read = ['query','offset','limit'];
const source = ['base','ilvl','paste','item'];
const market = ['league','prices'];
const fields = {
  catalog:[...read,'table','module','league'],
  compare:[...read,'table','module','league','from'],
  inventory:['tabs','operations'],
  inspect:source,
  pool:[...source,'action','show','hide'],
  emulate:[...source,'steps',...market],
  calculate:[...source,...market,'requirements','action','show','hide','attempts'],
  simulate:[...source,'steps','simulation','trials','store','baseCost','stopOnFirstSuccess',...market]
};

export function validate(r) {
  const bad = () => {throw Error('INVALID_REQUEST');};
  const int = (n,min,max)=>Number.isSafeInteger(n)&&n>=min&&n<=max;
  const obj = x=>x && typeof x==='object' && !Array.isArray(x);
  const list = x=>Array.isArray(x)&&x.length>0&&x.length<=256;
  if (!Object.hasOwn(fields,r.mode) || Object.keys(r).some(k=>k!=='mode'&&!fields[r.mode].includes(k))) bad();
  if (r.league!==undefined&&typeof r.league!=='string') bad();
  if (r.mode==='inventory') {
    if (!Array.isArray(r.tabs)||!list(r.operations)) bad();
    return r;
  }
  if (r.mode==='compare' && !/^\d+(?:\.\d+){1,6}$/.test(r.from)) bad();
  if (r.mode==='catalog'||r.mode==='compare') {
    if (!int(r.limit??100,1,1000)||!int(r.offset??0,0,1000000)||
        typeof (r.query??'')!=='string'||typeof (r.table??'')!=='string'||
        !['calculator','emulator','simulator'].includes(r.module??'emulator')) bad();
    return r;
  }
  if ([r.base,r.item,r.paste,r.simulation].filter(x=>x!==undefined).length!==1 ||
      (r.base!==undefined && (!(typeof r.base==='string'||int(r.base,1,1e7))||!int(r.ilvl,1,100))) ||
      (r.base===undefined&&r.ilvl!==undefined) || (r.item!==undefined&&!obj(r.item)) ||
      (r.paste!==undefined&&(typeof r.paste!=='string'||!r.paste.startsWith('Item Class: '))) ||
      (r.prices!==undefined&&(!obj(r.prices)||Object.values(r.prices).some(x=>!Number.isFinite(x)||x<0)))) bad();
  if (r.action!==undefined&&!obj(r.action)) bad();
  for (const ids of [r.show,r.hide]) if (ids!==undefined&&(!Array.isArray(ids)||
      ids.some(x=>!int(x,0,1e7)))) bad();
  if (r.mode==='calculate'&&(!int(r.attempts??1,1,1e9)||!r.action||!list(r.requirements))) bad();
  if (r.mode==='calculate'&&r.requirements.some(g=>!obj(g)||!list(g.elements)||
      !['and','or','not'].includes(g.type)||g.elements.some(x=>!obj(x)||!x.id))) bad();
  if (r.mode==='simulate') {
    if (!int(r.trials,1,1000000)||!int(r.store??1,0,100)||
        (r.baseCost!==undefined&&(!Number.isFinite(r.baseCost)||r.baseCost<0))||
        (r.stopOnFirstSuccess!==undefined&&typeof r.stopOnFirstSuccess!=='boolean')) bad();
    if (r.simulation!==undefined && (!obj(r.simulation)||r.steps||!list(r.simulation.steps))) bad();
  }
  if (['simulate','emulate'].includes(r.mode)&&!r.simulation&&!list(r.steps)) bad();
  for (const step of r.steps??(r.action?[r.action]:[])) {
    if (!obj(step) || Object.keys(step).some(k=>!['handler','tracking','omens','flags','advanced',
      ...(r.mode==='simulate'?['id','links','start','end','failure']:r.mode==='emulate'?['index','prefer','copy']:[])].includes(k)) ||
      (step.tracking===undefined ? typeof step.handler!=='string' :
        !list(step.tracking)||!step.tracking.every(x=>int(x,0,1e7))) ||
      (step.index!==undefined&&!int(step.index,0,128))||
      (step.copy!==undefined&&!int(step.copy,0,128))||
      (step.prefer!==undefined&&(!list(step.prefer)||step.prefer.some(x=>typeof x!=='string'||!x)))||
      !Array.isArray(step.omens??[]) || !Array.isArray(step.flags??[])) bad();
  }
  return r;
}
