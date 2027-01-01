const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

test("reconnecting preserves the pinned trace and skips replayed rows", () => {
  const timers = [];
  const notice = {};
  const context = vm.createContext({
    document: { querySelector: s => s === "#notice" ? notice : {} },
    EventSource: class {
      addEventListener() {}
      close() {}
      send(event) {
        this.onmessage({ target: this, data: JSON.stringify({ event, data: {} }) });
      }
    },
    comparisonIndex: () => -1,
    appendThinking: () => null,
    requestAnimationFrame: () => 1,
    fetch: () => new Promise(() => {}),
    clearInterval,
    setTimeout: fn => timers.push(fn),
  });
  const run = code => vm.runInContext(code, context);
  run(fs.readFileSync(require.resolve("./inspector.js"), "utf8"));
  run('catalog = [{journal:{journalId:"jr_test"}}, {}]; openEpisode(0)');
  run('stream.send("bound"); stream.send("inference.thinking")');
  run("raf = null; selected = 2; stage = 1; follow = false");
  for (let attempt = 0; attempt < 2; attempt++) {
    run("stream.onerror({target: stream})");
    assert.match(notice.textContent, /重新連線/);
    timers.shift()();
    run('stream.onopen({target: stream}); stream.send("bound")');
    assert.equal(notice.textContent, "");
    assert.ok(run("events.length === 1 && selected === 2 && stage === 1 && !follow && !raf"));
  }
  run('stream.send("inference.thinking"); follow = true; stream.send("new")');
  assert.equal(run("events[1].event"), "new");
  run("stream.onerror({target: stream}); openEpisode(1)");
  const next = run("stream");
  timers.shift()();
  assert.equal(run("stream"), next);
});
