// The guest enumerates a bounded decision tree. No market identifiers are needed.
export function chest(request) {
  const {base, ilvl, prefix, deflection, goal} = request;
  const spec = coedata.items.entries.find(x => coelang[x.label] === base && x.props?.evasion);
  if (!spec || spec.drop > ilvl || spec.props.armour || spec.props.energy_shield ||
      !spec.key.includes('/Armours/BodyArmours/FourBodyDex')) throw Error('BASE_UNSUPPORTED');
  const item = items.createItem(spec.id);
  item.ilvl = ilvl;
  item.rarity = 'magic';
  item.updateItemState();
  const pool = ModsManager.categorizeModpool(ModsManager.getModpool(item.classId));
  const em = new GameEmulator(true);
  em.setModpool(pool);
  const entry = id => DataManager.getEntryFromId(coedata.mods, Number(id));
  const byKey = key => DataManager.getEntryFromDict(coedata.mods, key);
  const flat = byKey('LocalIncreasedEvasionRating1').stats[0].index;
  const pct = byKey('LocalIncreasedEvasionRatingPercent1').stats[0].index;
  const seed = (key, value) => {
    const mod = byKey(key);
    if (!mod || mod.stats.length !== 1 || mod.minlvl > ilvl || !pool.pool[mod.id] ||
        value < mod.stats[0].range[0] || value > mod.stats[0].range[1]) throw Error('INVALID_SEED');
    item.addModifier(mod.id,false,false,false,false,false,[value]);
    if (item._modifiers.at(-1)?.values[0] !== value) throw Error('SEED_MISMATCH');
  };
  seed(prefix.key,prefix.value);
  seed(deflection.key,deflection.value);
  if (item._modifierCount !== 2 || item._openModifiersPerType[1] || item._openModifiersPerType[2])
    throw Error('MAGIC_REQUIRED');
  if (![pct,flat].includes(byKey(prefix.key).stats[0].index) || flat === pct)
    throw Error('STAT_MISMATCH');
  const baseFlat = spec.props.evasion + (byKey(prefix.key).stats[0].index === flat ? prefix.value : 0);
  const basePct = byKey(prefix.key).stats[0].index === pct ? prefix.value : 0;
  if (Math.round(baseFlat * (100 + basePct) / 100) !== request.evasion)
    throw Error('BASE_EVASION_MISMATCH');

  // Integrate local defence rolls, including hybrid affixes. Two Greater
  // Iron Runes add 36 percentage points locally. Quality multiplies last.
  const chances = new Map();
  function evChance(mods) {
    const key = mods.map(m => m.id).sort().join(',');
    if (chances.has(key)) return chances.get(key);
    const stats = mods.flatMap(m => m.stats).filter(s => s.index === flat || s.index === pct);
    function visit(k, f, p) {
      if (k === stats.length) return Number(f * (136+p) * 120 >= goal.evasion * 10000);
      const stat = stats[k], [lo,hi] = stat.range;
      if (!Number.isInteger(lo) || !Number.isInteger(hi) || hi < lo || hi-lo > 500)
        throw Error('INVALID_RANGE');
      let sum = 0;
      for (let n=lo; n<=hi; n++)
        sum += stat.index === flat ? visit(k+1,f+n,p) : visit(k+1,f,p+n);
      return sum/(hi-lo+1);
    }
    const prob = visit(0,baseFlat,basePct);
    chances.set(key,prob);
    return prob;
  }

  function share(mod, threshold) {
    const [lo,hi] = mod.stats[0].range;
    return Math.max(0,hi-Math.max(lo,threshold)+1)/(hi-lo+1);
  }
  const routes = [];
  for (const element of ['Cold','Lightning']) {
    const essence = coedata.essences.entries.find(x => coelang[x.label] ===
      (element === 'Cold' ? 'Greater Essence of Thawing' : 'Greater Essence of Grounding'));
    const other = element === 'Cold' ? 'Lightning' : 'Cold';
    const rare = em._item = item.copy();
    if (!essence || em.poe2_essence([null,null,essence.id],[],false) !== true ||
        rare._rarity !== 'rare' || rare._modifierCount !== 3 ||
        rare._openModifiersPerType[1] !== 2 || rare._openModifiersPerType[2] !== 1)
      throw Error('ESSENCE_INCOMPATIBLE');
    const guaranteed = byKey(rare._modifiers.at(-1).key);
    if (!guaranteed.key.startsWith(element+'Resist')) throw Error('ESSENCE_MISMATCH');
    const pass = share(guaranteed,goal[element.toLowerCase()]);
    const target = goal[other.toLowerCase()];
    const normal = em.exaltedParams([]);
    const dextral = em.exaltedParams(['OmenOnExaltAddSuffixes']);
    // Roll until the last suffix misses or the goal is reached. Stop before
    // spending a third orb when both prefix rolls already missed the target.
    let pp = 0, open = 0;
    for (const omen of [false,true]) {
      const reach = [0,0,0];
      let success = 0;
      function walk(current, prefixes, needsSuffix, mass, depth) {
        if (!mass) return;
        const meets = evChance(prefixes);
        if (!omen && depth===2 && needsSuffix) {
          pp += mass;
          open += mass*meets;
        }
        if (!needsSuffix && (prefixes.length === 2 || meets === 1)) {
          success += mass * meets;
          return;
        }
        if (depth >= 3) throw Error('ROUTE_DEPTH');
        // Each new prefix can only improve evasion. Integrate all values at
        // the leaf but charge the next orb only to still-active branches.
        const active = needsSuffix ? (prefixes.length === 2 ? meets : 1) : 1-meets;
        if (!active) return;
        reach[depth] += mass * active;
        const params = omen && !depth ? dextral : normal;
        const filtered = ModsManager.getFilteredModPool(pool,null,current,params);
        const total = filtered.totalWeight;
        if (!(total > 0)) throw Error('EMPTY_POOL');
        let sum = 0;
        for (const [id,w] of Object.entries(filtered.raw)) {
          if (!Number.isFinite(w) || w < 0) throw Error('POOL_INVALID');
          if (!w) continue;
          const mod = entry(id), side = ModsManager.getModifierType(+id);
          if (side !== 1 && side !== 2 || (omen && !depth && side !== 2) ||
              side === 2 && !needsSuffix || side === 1 && prefixes.length === 2)
            throw Error('POOL_CONFLICT');
          sum += w;
          let chance = mass * w / total;
          if (side === 2) {
            if (!mod.key.startsWith(other+'Resist')) continue;
            chance *= share(mod,target);
            if (!chance) continue;
          }
          const next = side === 1 ? [...prefixes,mod] : prefixes;
          if (depth === 2) {
            success += chance * evChance(next);
          } else {
            const copy = current.copy();
            copy.addModifier(+id);
            if (copy._modifierCount !== current._modifierCount+1) throw Error('MOD_NOT_ADDED');
            walk(copy,next,side === 1 && needsSuffix,chance,depth+1);
          }
        }
        if (Math.abs(sum-total)>1e-6) throw Error('POOL_INVALID');
      }
      walk(rare,[],true,pass,0);
      routes.push({essence:coelang[essence.label],range:guaranteed.stats[0].range,
        pass,omen,reach,probability:success});
    }
    if (request.recovery && pass)
      routes.push(...recovery({rare,pool,em,entry,byKey,share,target,other,
        route:routes.at(-2),forced:routes.at(-1),open,pp}));
  }
  return {base,ilvl,baseEvasion:spec.props.evasion,prefix,deflection,goal,routes};
}
