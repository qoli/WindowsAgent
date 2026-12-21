const keys = (obj, fields) => obj && typeof obj === 'object' && !Array.isArray(obj) &&
  Object.keys(obj).length === fields.length && fields.every(key => Object.hasOwn(obj,key));
const integer = (v,min,max) => Number.isSafeInteger(v) && v >= min && v <= max;

export function validateChest(r) {
  const {recovery,...fields} = r;
  if ((recovery !== undefined && recovery !== true) || !keys(fields,['mode','base','ilvl','evasion','prefix','deflection','sockets','price','goal']) ||
      r.mode !== 'chest' || typeof r.base !== 'string' || !/^[A-Za-z ']{3,60}$/.test(r.base) ||
      !integer(r.ilvl,60,100) || !integer(r.evasion,1,3000) || !integer(r.sockets,0,3) ||
      !keys(r.price,['amount','currency']) || !Number.isFinite(r.price.amount) ||
      r.price.amount <= 0 || r.price.amount > 100000 || !['chaos','exalted','divine'].includes(r.price.currency) ||
      !keys(r.goal,['evasion','cold','lightning']) || !integer(r.goal.evasion,1,5000) ||
      !integer(r.goal.cold,1,100) || !integer(r.goal.lightning,1,100) ||
      !keys(r.prefix,['key','value']) || !integer(r.prefix.value,1,500) ||
      typeof r.prefix.key !== 'string' || !/^LocalIncreasedEvasionRating(Percent)?\d+_*$/.test(r.prefix.key) ||
      !keys(r.deflection,['key','value']) || !integer(r.deflection.value,1,100) ||
      typeof r.deflection.key !== 'string' || !/^EvasionGrantsDeflection\d+$/.test(r.deflection.key))
    throw Error('INVALID_CHEST');
  return r;
}

export function rates(text,marks) {
  const data = JSON.parse(text.trim().replace(/^coeprices\s*=/,'').replace(/;$/,'')).leagueSoftcore;
  function price(key, dir='Currency') {
    const value = data?.['Metadata/Items/'+dir+'/'+key];
    if (!Number.isFinite(value) || value <= 0) throw Error('PRICE_UNAVAILABLE');
    return value;
  }
  if (price('CurrencyModValues') !== 1) throw Error('PRICE_UNIT');
  return {
    ...(marks ? {...hideRates(marks), rib:price('AbyssalBenchTicketArmour'),
      fluxCold:price('CurrencyArcaneFluxCold'), fluxLightning:price('CurrencyArcaneFluxLightning')} : {}),
    divine:1, chaos:price('CurrencyRerollRare'), exalted:price('CurrencyAddModToRare'),
    'Greater Essence of Thawing':price('CurrencyGreaterEssenceColdResist'),
    'Greater Essence of Grounding':price('CurrencyGreaterEssenceLightningResist'),
    omen:price('OmenOnExaltAddSuffixes'), scrap:price('CurrencyArmourQuality'),
    socket:price('CurrencyAddEquipmentSocket'), iron:price('RuneEnhanceGreater','SoulCores'),
    body:price('RuneLifeGreater','SoulCores')
  };
}

export function cost(input, analysis, prices) {
  const baseD = input.price.amount * prices[input.price.currency];
  const finish = {scrap:20, socket:Math.max(0,2-input.sockets), iron:2, body:Number(input.sockets === 3)};
  const finishD = Object.entries(finish).reduce((sum,[k,n]) => sum + prices[k]*n,0);
  for (const route of analysis.routes) {
    const {probability:p, reach, pass, essence, omen} = route;
    if (![p,pass,...reach].every(v => Number.isFinite(v) && v >= 0 && v <= 1+1e-9) ||
        reach.length !== 3 || reach[0] !== pass || reach[1] > pass+1e-9 ||
        reach[2] > reach[1]+1e-9 || p > pass+1e-9 || !Number.isFinite(prices[essence]))
      throw Error('INVALID_ROUTE');
    // No salvage credit. Failed rolls consume only resources already used.
    const ex = reach.reduce((a,b) => a+b,0);
    const omens = omen ? pass : 0;
    let extraD = 0;
    const materials = {};
    for (const [key,n] of Object.entries(route.extras || {})) {
      if (!['rib','fluxCold','fluxLightning','incurable','undying'].includes(key) ||
          !(n>=0 && n<=pass+1e-9 && Number.isFinite(n)) || !Number.isFinite(prices[key]))
        throw Error('INVALID_SUPPLIES');
      extraD += n*prices[key];
      if (p) materials[key] = n/p;
    }
    const attemptD = extraD + baseD + prices[essence] + ex*prices.exalted + omens*prices.omen;
    route.expected = !p ? null : {
      ...(route.extras ? {materials} : {}),attemptD, attempts:1/p, exalted:ex/p, omens:omens/p,
      totalD:attemptD/p + finishD, materialsD: (attemptD-baseD)/p + finishD
    };
  }
  return {...analysis, baseD, finish, finishD, pricesD:prices, priceSource:'CoE leagueSoftcore',
    ...(input.recovery ? {markSource:'poe.ninja Conquerors of Wraeclast Forgemarks'} : {})};
}

export function hideRates(text) {
  const data = JSON.parse(text);
  if (data.core?.primary !== 'divine') throw Error('MARK_UNIT');
  function hide(id) {
    const rows = data.lines.filter(x=>x.id===id+'-hide');
    const value = rows[0]?.primaryValue;
    if (rows.length!==1 || !Number.isFinite(value) || value<=0) throw Error('MARK_PRICE');
    return value;
  }
  return {incurable:hide('incurable'),undying:hide('undying')};
}
