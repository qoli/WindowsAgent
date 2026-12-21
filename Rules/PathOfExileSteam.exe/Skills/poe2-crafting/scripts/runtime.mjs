import {chest} from './chest.mjs';
import {getQuickJS, shouldInterruptAfterDeadline} from 'quickjs-emscripten';
import {analyze} from './engine.mjs';

// CoE registers a jQuery plugin at load time and normalizes modifier labels
// through a temporary div. Expose only text operations inside the guest.
const prelude = String.raw`
  const $ = {fn:{}};
  const console = {log(){},warn(){},error(){}};
  const document = {
    createElement(tag) {
      if (tag !== "div") throw Error("UNSUPPORTED_DOM");
      return {get innerText() {
        return this.innerHTML.replace(/<[^>]*>/g,"").replaceAll("&nbsp;"," ")
          .replaceAll("&quot;",'"').replaceAll("&#39;","'").replaceAll("&amp;","&");
      }};
    }
  };
  function structuredClone(v) { return deepCloneWithProto(v); }
`;

const initialize = `
  constants = {game:"poe2", core:{defaultLanguage:"English"}, get:{}};
  storage.get = () => null;
  user.loadUserData();
  coedata.items.craftable = CraftingHelper.getCraftableItems(coedata);
  methods.setMethodRouter(new GameMethodRouter(methods));
  Importer = new GameItemImporter;
  Emulator = new GameEmulator(true);
`;

export async function withEngine(scripts, work) {
  const qjs = await getQuickJS();
  const runtime = qjs.newRuntime();
  runtime.setMemoryLimit(128 * 1024 * 1024);
  runtime.setMaxStackSize(1024 * 1024);
  runtime.setInterruptHandler(shouldInterruptAfterDeadline(Date.now() + 120000));
  const vm = runtime.newContext();
  // No host callbacks, module loader, Bun globals, network or filesystem.
  function evaluate(code, output = false) {
    const result = vm.evalCode(code);
    if (result.error) {
      const message = vm.getProp(result.error,'message');
      const detail = vm.getString(message);
      message.dispose();
      result.error.dispose();
      throw Error(/^[A-Z_]{1,48}$/.test(detail) ? detail :
        detail === 'interrupted' ? 'ENGINE_TIMEOUT' : 'ENGINE_INCOMPATIBLE');
    }
    try {
      if (output) return JSON.parse(vm.getString(result.value));
    } finally {
      result.value.dispose();
    }
  }
  try {
    evaluate(prelude);
    for (const script of scripts) evaluate(script);
    evaluate(initialize);
    return work((request, probe) => evaluate(
      'JSON.stringify((' + (request.mode === 'chest' ? chest : analyze).toString() + ')(' + JSON.stringify(request) + ',' + probe + '))', true));
  } finally {
    vm.dispose();
    runtime.dispose();
  }
}
