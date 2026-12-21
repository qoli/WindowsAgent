import {validateChest, rates, cost} from './cost.mjs';
import {readFileSync} from 'node:fs';
import {inventory, compare} from './library.mjs';
import {validate} from './request.mjs';
import {download, release, workerAsset} from './upstream.mjs';
import {withEngine} from './runtime.mjs';

const report = {experimental:true,gameAcceptance:'unverified'};
function readRequest() {
  const input=readFileSync(0,'utf8');
  if (input.length>4*1024*1024) throw Error('REQUEST_TOO_LARGE');
  const r = JSON.parse(input);
  if (r?.mode === 'chest') return validateChest(r);
  if (r?.mode === 'check' && Object.keys(r).length === 1) return r;
  if (typeof r?.mode==='string') return validate(r);
  if (!r || Object.keys(r).some(k => !['paste','target','minimum','trials'].includes(k)) ||
      typeof r.paste !== 'string' || r.paste.length > 16000 ||
      (r.target !== undefined && !/^[A-Za-z][A-Za-z0-9_]{0,99}$/.test(typeof r.target === 'string' ? r.target : '')) ||
      (r.minimum !== undefined && (!r.target || !Number.isSafeInteger(r.minimum))) ||
      (r.trials !== undefined && (!Number.isInteger(r.trials) || r.trials < 0 || r.trials > 20000)))
    throw Error('INVALID_REQUEST');
  r.paste = r.paste.replaceAll('\r\n','\n').trim();
  if (!/^Item Class: .+\nRarity: Rare\n.+\n.+\n--------\n/.test(r.paste) ||
      !/^Item Level: \d+$/m.test(r.paste) || !/^{ (Prefix|Suffix) Modifier "/m.test(r.paste) ||
      /^(Corrupted|Mirrored|Sanctified|Split|Sockets:.*)$|\((rune|crafted|fractured|desecrated|enchant)\)|^{ (?!Prefix Modifier "|Suffix Modifier ")/im.test(r.paste))
    throw Error('ADVANCED_RARE_REQUIRED');
  return r;
}


try {
  report.error = 'INVALID_REQUEST';
  const request = readRequest();
  report.error = 'UPSTREAM_UNAVAILABLE';
  const fetchAsset = async (name, url) => {
    try {
      return await download(url);
    } catch (error) {
      report.asset = name;
      if (/^[A-Z0-9_]+$/.test(error.code)) report.networkCode = error.code;
      throw error;
    }
  };
  const manifest = await fetchAsset('manifest');
  const {versions, urls} = await release(manifest,!!request.mode && request.mode!=='check');
  const kind = {calculate:'calculator',simulate:'simulator'}[request.mode];
  const worker = kind ? workerAsset(manifest,kind) : null;
  if (worker) versions[kind] = worker.version;
  report.upstream = versions;
  if (request.mode==='catalog') {
    const patches=manifest.match(/"patches"\s*:\s*(\[[^\]]+\])/);
    if (patches) report.patches=JSON.parse(patches[1]).map(({number,league})=>({number,league}));
  }
  const scripts = await Promise.all(urls.map((url,index) => fetchAsset(['engine','data','english','prices'][index],url)));
  const processor = worker ? await fetchAsset(kind,worker.url) : null;
  let previous;
  if (request.mode==='compare') {
    const old=await release(await fetchAsset('priorManifest',
      'https://beta.craftofexile.com/?game=poe2&language=en&patch='+request.from),true);
    if (old.versions.patch!==request.from) throw Error('PATCH_UNAVAILABLE');
    report.previous=old.versions;
    const assets=await Promise.all(old.urls.map(url=>fetchAsset('priorAsset',url)));
    previous=await withEngine(assets,fn=>fn(request,false));
  }
  const marks = request.recovery ? await fetchAsset('forgemarks',
    'https://poe.ninja/poe2/api/economy/exchange/current/overview?league=Conquerors%20of%20Wraeclast&type=Forgemarks') : null;
  if (request.recovery) report.marksFetchedAt = new Date().toISOString();
  report.error = 'PRICES_INVALID';
  if (request.recovery && !marks) throw Error('MARK_PRICE');
  const prices = request.mode === 'chest' ? rates(scripts.pop(),marks) : null;
  report.error = 'UPSTREAM_INCOMPATIBLE';
  const fixture = await Bun.file(new URL('../references/example.json',import.meta.url)).json();
  await withEngine(scripts, analyze => {
    if (analyze({paste:fixture.paste,trials:1},true) !== true) throw Error('PROBE_FAILED');
    report.checked = true;
    if (request.mode === 'chest') {
      report.error = 'CHEST_FAILED';
      report.analysis = cost(request,analyze(request,false),prices);
    } else if (!processor && request.mode !== 'check') {
      report.error = 'ANALYSIS_FAILED';
      if (request.mode==='inventory')
        report.analysis=inventory(request,item=>analyze({mode:'inspect',item},false));
      else if (previous) report.analysis=compare(previous,analyze(request,false),request);
      else report.analysis = analyze(request,false);
      if (!request.mode && report.analysis?.results?.length !== 3) throw Error('ANALYSIS_FAILED');
    }
  });
  if (processor) {
    report.error = 'WORKER_FAILED';
    await withEngine([processor,...scripts.slice(1)], analyze => {
      report.analysis = analyze(request,false);
    });
  }
  delete report.error;
} catch (e) {
  delete report.analysis;
  if (/^[A-Z_0-9]+$/.test(e.message)) report.detail = e.message;
  process.exitCode = 1;
}
console.log(JSON.stringify(report));
