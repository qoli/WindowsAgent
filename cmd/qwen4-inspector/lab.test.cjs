const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

test("lab pins the selected frame, reruns edited JSON and toggles layers without detection", async () => {
  const elements = {}, hidden = new Set(), calls = [];
  const $ = key => elements[key] ??= {style: {}, checked: true};
  const screen = $("#lab-screen");
  Object.assign(screen, {
    clientWidth: 100, clientHeight: 100, querySelector: $,
    classList: {toggle(name, on) { if (on) hidden.add(name); else hidden.delete(name); }},
  });
  Object.assign($("img"), {naturalWidth: 200, naturalHeight: 200, decode: async () => {}, removeAttribute() {}});
  const context = vm.createContext({
    $, json: JSON.stringify, esc: String, fmt: String, AbortController,
    ResizeObserver: class {observe() {}},
    fetch: async (url, opts) => {
      calls.push(url);
      const box = {bounds: [10, 20, 30, 40], score: .8};
      const data = opts.method ? {frame: "hash", request: JSON.parse(opts.body), point: {x: 20, y: 30},
        result: {boxes: [box], containers: [box], selectedContainer: 0}} :
        {journal: "jr_test", sha256: "hash", sequence: 99, request: {tool:"locate-object", object:"first"}};
      return {ok: true, json: async () => data};
    },
  });
  for (const name of ["trace", "lab"])
    vm.runInContext(fs.readFileSync(require.resolve("./" + name + ".js"), "utf8"), context);
  $("#lab-step").value = "jr_test/1/locate-object/2";
  await $("#lab-load").onclick();
  assert.equal($("img").src, "episode/jr_test/hash");
  assert.match($("#lab-json").value, /first/);
  $("#lab-json").value = '{"tool":"locate-object","object":"edited"}';
  $("#lab-json").oninput();
  await $("#lab-run").onclick();
  assert.match(calls[1], /frame=hash/);
  assert.match($("#lab pre").textContent, /edited/);
  assert.match($("svg").innerHTML, /container-best.*object-box.*aim/);
  for (const layer of ["sam", "dino", "point"]) {
    const button = $("#lab-" + layer);
    button.checked = false;
    button.onchange();
    assert.deepEqual([...hidden], ["hide-" + layer]);
    button.checked = true;
    button.onchange();
  }
  assert.equal(calls.length, 2);
  $("#lab-step").oninput();
  assert.equal($("#lab-run").disabled, true);
  assert.equal($("svg").innerHTML, "");
});
