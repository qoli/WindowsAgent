// Stateless transformations. Callers retain only the JSON they choose to save.
export function inventory(request,inspect) {
  const tabs=structuredClone(request.tabs);
  function check() {
    if (new Set(tabs.map(t=>t.name)).size!==tabs.length || tabs.some(t=>
      typeof t.name!=='string'||!t.name.trim()||!Array.isArray(t.items)||
      t.items.some(x=>typeof x?.i!=='string'||!Array.isArray(x.m)))) throw Error('INVALID_TABS');
  }
  check();
  const selected=[];
  for (const op of request.operations) {
    const tab=tabs.find(t=>t.name===op.tab);
    if (!tab && op.action!=='create') throw Error('UNKNOWN_TAB');
    if (op.action==='create') tabs.push({name:op.tab,items:[]});
    else if (op.action==='rename') tab.name=op.to;
    else if (op.action==='drop') {
      if (tab.items.length) throw Error('TAB_NOT_EMPTY');
      tabs.splice(tabs.indexOf(tab),1);
    } else if (op.action==='put') tab.items.push(inspect(op.item).item);
    else if (op.action==='list') selected.push(structuredClone(tab));
    else {
      if (!Number.isSafeInteger(op.index)||!tab.items[op.index]) throw Error('UNKNOWN_SLOT');
      const item=tab.items[op.index];
      if (op.action==='get') selected.push(inspect(item));
      else if (op.action==='delete') tab.items.splice(op.index,1);
      else if (op.action==='move'||op.action==='copy') {
        const dest=tabs.find(t=>t.name===op.to);
        if (!dest) throw Error('UNKNOWN_TAB');
        if (op.action==='move') tab.items.splice(op.index,1);
        dest.items.push(structuredClone(item));
      } else throw Error('UNKNOWN_OPERATION');
    }
    check();
  }
  return {tabs,selected};
}

export function compare(oldRows,newRows,r) {
  const before=new Map(oldRows),after=new Map(newRows);
  if (before.size!==oldRows.length||after.size!==newRows.length) throw Error('AMBIGUOUS_KEYS');
  const rows=[],offset=r.offset??0,limit=r.limit??100;
  const counts={added:0,removed:0,changed:0};
  const term=(r.query??'').toLowerCase();
  let total=0;
  for (const key of new Set([...before.keys(),...after.keys()])) {
    const a=before.get(key),b=after.get(key);
    if (JSON.stringify(a)===JSON.stringify(b)) continue;
    const type=!before.has(key)?'added':!after.has(key)?'removed':'changed';
    const row={key,type,before:a,after:b};
    if (term&&!JSON.stringify(row).toLowerCase().includes(term)) continue;
    counts[type]++;
    if (total++>=offset && rows.length<limit) rows.push(row);
  }
  return {table:r.table??'methods',counts,total,offset,rows};
}
