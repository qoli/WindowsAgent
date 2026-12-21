// Runs inside the CoE guest. Restrict rescue to the last normal suffix.
// Prefix and suffix draws commute for this model. Check against the full walk.
export function recovery({rare, pool, em, entry, byKey, share, target, other, route, forced, open, pp}) {
  const filtered = params => ModsManager.getFilteredModPool(pool,null,rare,params);
  const suffix = (floor=0) => {
    const params = new rollAffixParameters();
    params._types = [2];
    params._minimumModifierLevel = floor;
    const result = filtered(params);
    if (!(result.totalWeight > 0)) throw Error('EMPTY_RESCUE_POOL');
    return Object.entries(result.raw).map(([id,w]) => {
      const mod = entry(id);
      if (ModsManager.getModifierType(+id)!==2 || mod.minlvl < floor || !(w>0))
        throw Error('RESCUE_POOL_CHANGED');
      const hit = mod.key.startsWith(other+'Resist') ? share(mod,target) : 0;
      return {mod,hit,p:w/result.totalWeight};
    });
  };
  const chance = rows => rows.reduce((sum,r)=>sum+r.p*r.hit,0);
  const rows = suffix();
  const q = chance(rows);
  const {pass,probability,reach,essence} = route;
  if (!q || !pass) return [];
  if (Math.abs(forced.probability-probability)>1e-10 || open>probability/q+1e-10)
    throw Error('DEPENDENT_SUFFIX');

  // Reveal draws ordinary tiers without replacement of their whole group.
  // Select only the desired single-resistance family, ignoring special picks.
  const rates = GameEmulator.DESECRATION_MOD_SPAWN_RATE;
  const params = em.getHandlerParameters('poe2_desecrate_mid',null,[]);
  params._types = [2];
  params._influences = [gameConstants.desecratedInfluence];
  if (gameConstants.veiledPicksNumber!==3 || rates.length!==3 ||
      Math.abs(rates.reduce((a,b)=>a+b,0)-1)>1e-9 || params._minimumModifierLevel!==0 ||
      new Set(Object.keys(filtered(params).raw).map(k=>entry(k).group)).size<3)
    throw Error('REVEAL_CHANGED');
  const groups = new Map();
  for (const {mod,p} of rows) groups.set(mod.group,(groups.get(mod.group)||0)+p);
  let two = q;
  for (const {mod,p,hit} of rows) {
    const remaining = rows.filter(r=>r.mod.group!==mod.group);
    two += p*(1-hit)*chance(remaining)/(1-groups.get(mod.group));
  }
  const rib = rates[0]*two+rates[1]*q;
  let fire = 0, converted = 0;
  const lightning = other==='Lightning';
  for (const {mod,p} of rows) {
    if (!mod.key.startsWith('FireResist')) continue;
    const copy = rare.copy();
    copy.addModifier(mod.id);
    const ids = copy.getModifiers().map(m=>byKey(m.key).id);
    const options = copy.getConversions(ids,lightning?[1,0]:[2,0],lightning?2:1,true)
      .filter(o=>copy.canAddModifier(o.to));
    const desired = options.find(o=>o.from===mod.id);
    if (!desired) continue;
    const to = entry(desired.to);
    if (!to.key.startsWith(other+'Resist')) throw Error('FLUX_CHANGED');
    const hit = share(to,target);
    if (hit) {
      fire += p;
      converted += p*hit/options.length;
    }
  }
  // pp includes essence pass and both prefixes first, open also requires EV.
  // Reopen only salvageable misses. A first-orb suffix miss needs two
  // more prefixes, a second-orb miss needs one. Successes keep early stops.
  const firstSuffix = pass*filtered(em.exaltedParams(['OmenOnExaltAddSuffixes'])).totalWeight/
    filtered(em.exaltedParams([])).totalWeight;
  function continueMisses(fraction,reveal) {
    return [pass,reach[1]+firstSuffix*fraction,
      Math.max(0,reach[2]-(reveal ? open : 0))+(pass-pp)*fraction];
  }
  const good = probability/q;
  const result = [];
  function add(policy,reach,probability,extras) {
    result.push({essence,pass,omen:false,policy,reach,probability,extras});
  }
  add('rib-stop',[reach[0],reach[1],Math.max(0,reach[2]-open)],
    probability+open*(rib-q),{rib:open});
  for (const reveal of [false,true]) {
    const eligible = reveal ? good-open : good;
    const start = eligible*q+(reveal ? open*rib : 0);
    const orbs = continueMisses(1-q,reveal);
    const supplies = reveal ? {rib:open} : {};
    const label = reveal ? 'rib-' : '';
    const flux = {['flux'+other]:eligible*fire};
    add(label+'flux',continueMisses(fire,reveal),start+eligible*converted,{...supplies,...flux});
    for (const [hide,floor] of [['incurable',35],['undying',50]]) {
      const hit = chance(suffix(floor));
      for (const convert of [false,true]) {
        const marks = eligible*(1-q-(convert ? fire : 0));
        add(label+(convert?'flux-':'')+hide,orbs,
          start+(convert ? eligible*converted : 0)+marks*hit,
          {...supplies,...(convert ? flux : {}),[hide]:marks});
      }
    }
  }
  return result;
}
