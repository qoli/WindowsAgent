import {validateChest, rates, cost} from './cost.mjs';
import {readFileSync} from 'node:fs';
import {download, release} from './upstream.mjs';
import {withEngine} from './runtime.mjs';

const report = {experimental:true};
function readRequest() {
  const r = JSON.parse(readFileSync(0,'utf8'));
  if (r?.mode === 'chest') return validateChest(r);
  if (r?.mode === 'check' && Object.keys(r).length === 1) return r;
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
  const {versions, urls} = await release(await fetchAsset('manifest'),request.mode === 'chest');
  report.upstream = versions;
  const scripts = await Promise.all(urls.map((url,index) => fetchAsset(['engine','data','english','prices'][index],url)));
  report.error = 'PRICES_INVALID';
  const prices = request.mode === 'chest' ? rates(scripts.pop()) : null;
  report.error = 'UPSTREAM_INCOMPATIBLE';
  const fixture = await Bun.file(new URL('../references/example.json',import.meta.url)).json();
  await withEngine(scripts, analyze => {
    if (analyze({paste:fixture.paste,trials:1},true) !== true) throw Error('PROBE_FAILED');
    report.checked = true;
    if (request.mode === 'chest') {
      report.error = 'CHEST_FAILED';
      report.analysis = cost(request,analyze(request,false),prices);
    } else if (request.mode !== 'check') {
      report.error = 'ANALYSIS_FAILED';
      report.analysis = analyze(request,false);
      if (report.analysis?.results?.length !== 3) throw Error('ANALYSIS_FAILED');
    }
  });
  delete report.error;
} catch (e) {
  delete report.analysis;
  if (/^[A-Z_0-9]+$/.test(e.message)) report.detail = e.message;
  process.exitCode = 1;
}
console.log(JSON.stringify(report));
