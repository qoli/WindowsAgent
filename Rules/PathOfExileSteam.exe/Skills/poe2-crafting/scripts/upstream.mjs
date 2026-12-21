const origin = 'https://beta.craftofexile.com';

export async function release(html, includePrices = false) {
  const scripts = [];
  await new HTMLRewriter().on('script[src]', {
    element(el) { scripts.push(new URL(el.getAttribute('src'), origin)); }
  }).transform(new Response(html)).text();
  function asset(pattern) {
    const hits = scripts.filter(s => s.origin === origin && pattern.test(s.pathname));
    if (hits.length !== 1 || !/^\d+$/.test(hits[0].searchParams.get('v') ?? ''))
      throw Error('RELEASE_UNKNOWN');
    const {pathname,searchParams} = hits[0];
    const version = searchParams.get('v');
    return {version, path:pathname, url:origin + pathname + '?v=' + version};
  }
  const data = asset(/^\/json\/poe2\/\d+(?:\.\d+)+\/data\.json$/);
  const english = asset(/^\/json\/poe2\/\d+(?:\.\d+)+\/localization\/english\.json$/);
  const engine = asset(/^\/packages\/files\/package_poe2\.js$/);
  const patch = data.path.split('/')[3];
  if (english.path.split('/')[3] !== patch) throw Error('RELEASE_MISMATCH');
  const versions = {patch,engine:engine.version,data:data.version,english:english.version};
  const urls = [engine.url,data.url,english.url];
  if (includePrices) {
    const prices = asset(/^\/json\/poe2\/\d+(?:\.\d+)+\/prices\.json$/);
    if (prices.path.split('/')[3] !== patch) throw Error('RELEASE_MISMATCH');
    versions.prices = prices.version;
    urls.push(prices.url);
  }
  return {versions,urls};
}

export async function download(url = origin + '/?game=poe2&language=en') {
  const response = await fetch(url, {
    redirect:'error', headers:{'Cache-Control':'no-cache'}, signal:AbortSignal.timeout(20000)
  });
  if (!response.ok) throw Error('UPSTREAM_HTTP_' + response.status);
  const chunks = [];
  let bytes = 0;
  for await (const chunk of response.body) {
    bytes += chunk.byteLength;
    if (bytes > 16 * 1024 * 1024) throw Error('ASSET_TOO_LARGE');
    chunks.push(chunk);
  }
  return new TextDecoder('utf-8',{fatal:true}).decode(Buffer.concat(chunks));
}

// Workers are declared in inline configuration, not script tags. Never run
// page bootstrap code or follow an arbitrary URL from the manifest.
export function workerAsset(html,kind) {
  if (!['calculator','simulator'].includes(kind)) throw Error('UNKNOWN_WORKER');
  const paths = [...html.replaceAll('\\/','/').matchAll(
    new RegExp('"'+kind+'Processor"\\s*:\\s*"packages/files/package_worker_'+kind+'_processor_poe2\\.js\\?v=(\\d+)"','g'))];
  if (paths.length!==1) throw Error('WORKER_MANIFEST');
  const version = paths[0][1];
  return {version,url:origin+'/packages/files/package_worker_'+kind+'_processor_poe2.js?v='+version};
}
