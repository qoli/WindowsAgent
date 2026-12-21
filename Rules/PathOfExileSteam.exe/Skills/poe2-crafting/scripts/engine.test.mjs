import {test} from 'bun:test';
import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';
import {release} from './upstream.mjs';
import {withEngine} from './runtime.mjs';

function page(patch, engine, lang = patch) {
  return `<script src="packages/files/package_poe2.js?v=${engine}"></script>
    <script src="/json/poe2/${patch}/data.json?v=22"></script>
    <script src="json/poe2/${lang}/localization/english.json?v=33"></script>`;
}

test('each load follows patch and same-patch asset revisions', async () => {
  const a = await release(page('1.2.3','11'));
  assert.equal(a.versions.patch,'1.2.3');
  assert.equal(a.urls[0],'https://beta.craftofexile.com/packages/files/package_poe2.js?v=11');
  assert.equal((await release(page('1.2.3','14'))).versions.engine,'14');
  assert.equal((await release(page('2.0','12'))).versions.patch,'2.0');
});

test('mixed patches, missing versions and off-site resources fail closed', async () => {
  await assert.rejects(release(page('1.0','11','0.5')), /RELEASE_MISMATCH/);
  await assert.rejects(release(page('1.0','')), /RELEASE_UNKNOWN/);
  const foreign = page('1.0','11').replace('/json/', 'https://example.org/json/');
  await assert.rejects(release(foreign), /RELEASE_UNKNOWN/);
});

test('guest has no host bindings and an incompatible bundle cannot start analysis', async () => {
  const check = 'if (["Bun","process","fetch","require","WebSocket"].some(k=>k in globalThis)) throw Error("HOST_ACCESS");';
  await assert.rejects(withEngine([check + 'throw Error("NO_BINDINGS")'],assert.fail), /NO_BINDINGS/);
  await assert.rejects(withEngine([],assert.fail), /ENGINE_INCOMPATIBLE/);
});

test('malformed and unsupported requests fail before upstream access', () => {
  const runner = fileURLToPath(new URL('./run.mjs',import.meta.url));
  for (const input of ['{', '{"paste":"稀有度: 稀有"}', '{"paste":"plain"}',
    '{"mode":"check","url":"https://example.org"}', '{"paste":"","trials":20001}']) {
    const result = spawnSync(process.execPath,[runner],{input,encoding:'utf8'});
    assert.equal(result.status,1);
    const out = JSON.parse(result.stdout);
    assert.equal(out.error,'INVALID_REQUEST');
    assert.equal(out.upstream,undefined);
    assert.equal(out.analysis,undefined);
  }
});
