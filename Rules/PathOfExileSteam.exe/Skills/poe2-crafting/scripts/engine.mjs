export function analyze(request, probe) {
  const {paste, target, minimum, trials = 0} = request;
  const source = Importer.importFromPaste(paste);
  const sig = item => item._modifiers.map(m => JSON.stringify([m.key, m.values])).sort();
  const header = paste.split('\n');
  const level = Number(paste.match(/^Item Level: (\d+)$/m)?.[1]);
  const counts = source?._modifierCountByType;
  if (source.errors || !counts || source._rarity !== 'rare' || source._ilvl !== level ||
      coelang[source._data.label] !== header[3] ||
      ['Prefix', 'Suffix'].some((side, idx) =>
        (counts[idx+1] ?? 0) !== header.filter(line => line.startsWith('{ ' + side + ' Modifier ')).length))
    throw Error('IMPORT_MISMATCH');
  const original = sig(source);
  const open = source._openModifiersPerType;
  if (probe && (open[1] !== 1 || open[2] !== 1 ||
      JSON.stringify(original) !== JSON.stringify([
        '["LocalIncreasedEvasionRatingPercent7",[95]]', '["IncreasedLife8",[130]]',
        '["EvasionGrantsDeflection5",[22]]', '["FireResist4",[24]]'
      ].sort()))) throw Error('PROBE_IMPORT');
  if (!(open[1] || open[2])) throw Error('NO_OPEN_AFFIX');
  const em = new Emulator.constructor(true);
  const pool = ModsManager.categorizeModpool(ModsManager.getModpool(source.classId));
  em.setModpool(pool);
  const methods = ['poe2_exalted', 'poe2_exalted_greater', 'poe2_exalted_perfect'];
  const results = methods.map(method => {
    em._item = source.copy();
    const params = em.getHandlerParameters(method, null, []);
    const filtered = ModsManager.getFilteredModPool(pool, null, em._item, params);
    const weight = filtered.totalWeight;
    const options = Object.entries(filtered.raw).map(([id, w]) => {
      const mod = DataManager.getEntryFromId(coedata.mods, Number(id));
      if (!mod.key || !Number.isFinite(w) || w < 0) throw Error('POOL_INVALID');
      return {key: mod.key, weight: w, ranges: mod.stats.map(s => s.range)};
    }).filter(x => x.weight > 0);
    if (!(weight > 0) || Math.abs(options.reduce((a,x) => a+x.weight, 0)-weight) > 1e-6)
      throw Error('POOL_INVALID');
    const matches = key => !target || (key.startsWith(target) && /^\d+$/.test(key.slice(target.length)));
    const selected = options.filter(x => matches(x.key));
    if (probe && (!options.some(x => /^ColdResist\d+$/.test(x.key)) ||
                  options.some(x => /^FireResist\d+$/.test(x.key)))) throw Error('PROBE_POOL');
    const probability = selected.reduce((sum, x) => {
      if (minimum === undefined) return sum + x.weight;
      const [range] = x.ranges;
      if (x.ranges.length !== 1 || range?.length !== 2 || !range.every(Number.isSafeInteger) ||
          range[0] > range[1]) throw Error('UNSUPPORTED_RANGE');
      const [lo,hi] = range;
      return sum + x.weight * Math.max(0, hi - Math.max(lo,minimum) + 1) / (hi-lo+1);
    }, 0) / weight;
    let hits = 0, sample = null;
    const keys = new Set(options.map(x => x.key));
    for (let k=0; k<trials; k++) {
      const item = em._item = source.copy();
      if (em.exalt(params,false) !== true) throw Error('EXALT_FAILED');
      const after = sig(item);
      const extra = item._modifiers.find(m => !source._modifiers.some(x => x.key === m.key));
      if (after.length !== original.length+1 || !original.every(x => after.includes(x)) ||
          !extra || !keys.has(extra.key)) throw Error('UNEXPECTED_CHANGE');
      if (!matches(extra.key) || (minimum !== undefined && extra.values[0] < minimum)) continue;
      hits++;
      if (!sample) {
        sample = JSON.parse(JSON.stringify(item.exportData()));
        const restored = Importer.importFromExport(structuredClone(sample));
        if (restored._itemKey !== source._itemKey || restored._ilvl !== level ||
            JSON.stringify(sig(restored)) !== JSON.stringify(after)) throw Error('EXPORT_MISMATCH');
      }
    }
    return {method, weight, options, probability, trials, hits, sample};
  });
  if (probe) return true;
  return {base:header[3], level, open, modifiers:source._modifiers.map(({key,values}) => ({key,values})),
          target, minimum, results};
}
