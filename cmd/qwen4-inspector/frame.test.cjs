const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

function setup() {
  const children = new Set();
  class Element {
    dataset = {};
    style = {};
    hasAttribute(name) { return name in this; }
    remove() { children.delete(this); }
    append(...items) { items.forEach(x => children.add(x)); }
    contains(x) { return children.has(x); }
  }
  const img = new Element();
  img.dataset.src = "episode/active/new";
  img.hidden = true;
  const nodes = {".screen": new Element(), ".current-frame": img, "#missing": {}};
  const timers = [];
  const context = vm.createContext({
    document: {querySelector: s => nodes[s] ?? {}, createElement: () => new Element()},
    fetch: () => new Promise(() => {}),
    Image: Element, setTimeout: fn => timers.push(fn), pointerTargets: () => [],
  });
  const run = code => vm.runInContext(code, context);
  run(fs.readFileSync(require.resolve("./trace.js"), "utf8"));
  run(fs.readFileSync(require.resolve("./inspector.js"), "utf8"));
  run(`episode = {key: "active"}; selected = 1;
    turns = [{frame: {sequence: 42, sha256: "old"}, source: {}},
             {frame: {sequence: 60, sha256: "new"}, inProgress: true}];`);
  return {run, children, img, timers, nodes, Element};
}

test("waiting frame reuses the previous turn with a warning overlay until current PNG succeeds", () => {
  const {run, children, img, timers, Element} = setup();
  const prior = new Element();
  prior.dataset.src = "episode/active/old";
  prior.naturalWidth = 800;
  prior.naturalHeight = 600;
  run("wireFrame")(prior);
  img.onerror();
  const [old, tag] = children;
  assert.equal(old, prior);
  assert.equal(old.hidden, false);
  assert.equal(tag.hidden, false);
  assert.equal(tag.className, "frame-overlay");
  assert.equal(tag.innerHTML, '<b role="status">上一幀</b>');
  assert.equal(img.hidden, true);
  img.src = "";
  timers.shift()();
  assert.equal(img.src, "episode/active/new");
  img.naturalWidth = 1024;
  img.naturalHeight = 768;
  img.onload();
  assert.equal(img.hidden, false);
  assert.equal(children.size, 0);
});

test("never borrows another episode's image or mislabels missing frames", () => {
  const {run, children, img, nodes} = setup();
  run('wireFrame({dataset:{src:"episode/other/old"}, naturalWidth:800})');
  const [old, tag] = children;
  assert.equal(old.src, "episode/active/old");
  old.onerror();
  img.onerror();
  assert.equal(tag.hidden, true);
  assert.equal(nodes["#missing"].hidden, false);
  assert.equal(run("selected = 0; previousFrame()"), null);
  assert.equal(run("selected = 1; journalClosed = true; previousFrame()"), null);
  assert.equal(run("journalClosed = false; turns[1].inProgress = false; previousFrame()"), null);
});

test("switching locator endpoints replaces candidates and never invents a failed target", () => {
  const {run, img, nodes} = setup();
  img.hidden = false;
  img.naturalWidth = 200;
  img.naturalHeight = 100;
  const svg = nodes[".targets"] = {};
  const key = nodes[".target-key"] = {};
  run(`
    class ResizeObserver {
      constructor(cb) { this.cb = cb; }
      observe() { this.cb([{contentRect: {width: 100, height: 100}}]); }
      disconnect() {}
    }
    const request = {tool: "locate-object", container: "<panel>", object: "gem"};
    const containers = [{bounds:[0,0,50,100],score:0.4}, {bounds:[50,0,200,100],score:0.6}];
    Object.assign(turns[1], {op:"DRAG", steps:[{stage:"decide"}], locations:[
      {request, result:{containers, boxes:[{bounds:[60,20,80,40],score:0.9}]},point:{x:70,y:30}},
      {request:{...request, position:"left"}, result:{containers, selectedContainer:0, boxes:[]},failure:"OBJECT_NOT_FOUND"}
    ]});
    stage = 1; updateTargets();
  `);
  assert.match(svg.innerHTML, /container-best" x="25" y="25" width="75" height="50"/);
  assert.match(svg.innerHTML, /object-box" x="30" y="35"/);
  assert.match(svg.innerHTML, /class="aim"/);
  assert.match(key.innerHTML, /起點.*&#60;panel&#62;.*70, 30/);
  run("stage = 2; updateTargets()");
  assert.match(svg.innerHTML, /container-box/);
  assert.doesNotMatch(svg.innerHTML, /object-box|class="aim"/);
  assert.match(key.innerHTML, /終點.*left.*實線為選中容器.*OBJECT_NOT_FOUND/);
  assert.match(svg.innerHTML, /container-best" x="0" y="25" width="25" height="50"/);
  run("stage = 0; updateTargets()");
  assert.equal(svg.innerHTML, "");
  assert.equal(key.hidden, true);
});
