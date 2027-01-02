const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

test("Live loads one detail, history is opt-in and an old selection stays pinned", async () => {
  const requests = [], streams = [], nodes = new Map();
  const recent = Array.from({length: 10}, (_, i) => ({key: "key" + i, name: "run"}));
  const node = s => {
    if (!nodes.has(s)) nodes.set(s, {
      showModal() { this.open = true; },
      close() { this.open = false; },
      replaceChildren() { this.children = []; },
      append(b) { this.children.push(b); },
    });
    return nodes.get(s);
  };
  const context = vm.createContext({
    document: { querySelector: node, createElement: () => ({}) },
    URLSearchParams, clearInterval, setTimeout: () => {}, requestAnimationFrame: () => 1,
    EventSource: class {
      constructor(path) { streams.push(path); }
      close() {}
      addEventListener() {}
    },
    fetch: async path => {
      requests.push(path);
      const data = path.startsWith("live") ? {latestKey:"key0", count:8054, revision:1, active:0}
        : path === "catalog" ? recent
        : path.startsWith("history?") ? {items:[{key:"old", name:"<old>"}], total:1, offset:0, limit:25}
        : {name:"run", manifest:{start:"2026-01-01"}};
      return {ok:true, json:async () => data};
    },
  });
  const run = code => vm.runInContext(code, context);
  for (const file of ["reference", "inspector"])
    run(fs.readFileSync(require.resolve("./" + file + ".js"), "utf8"));
  const flush = () => new Promise(resolve => setImmediate(resolve));
  await flush();
  assert.deepEqual(requests, ["live","catalog","episode/key0/detail"]);
  await run("refresh()");
  assert.equal(requests.length, 4);
  node("#history-open").onclick();
  await flush();
  assert.match(requests.at(-1), /^history\?/);
  const button = node("#history-list").children[0];
  assert.doesNotMatch(button.innerHTML, /<old>/);
  button.onclick();
  await flush();
  await run("refresh()");
  assert.equal(run("page"), "Replay");
  assert.equal(run("episode.key"), "old");
  assert.equal(node("#catalog").innerHTML.match(/<option/g).length, 10);
  assert.deepEqual(streams, ["episode/key0/events", "episode/old/events"]);
});
