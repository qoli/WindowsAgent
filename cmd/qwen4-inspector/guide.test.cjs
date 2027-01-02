const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

function inspector() {
  const context = vm.createContext({
    document: { querySelector: () => ({}) },
    fetch: () => new Promise(() => {}),
  });
  const run = source => vm.runInContext(source, context);
  for (const file of ["trace", "inspector"])
    run(fs.readFileSync(require.resolve("./" + file + ".js"), "utf8"));
  run(`selected = stage = 0; turns = [];
    episode = {manifest: {configuration: {task: {goal: "Goal", guide: "Guide"}}}};`);
  return run;
}

test("Guide shows and compares every configured stage separately", () => {
  const run = inspector();
  run("const task = episode.manifest.configuration.task");
  for (const name of ["stability", "observe", "decide", "locate", "extra"]) {
    const before = run("guideComparison(task)");
    run(`task.${name}Prompt = "<${name}>\\nline two"`);
    assert.notEqual(run("guideComparison(task)"), before);
    assert.ok(run("guide()").includes("&#60;" + name + "&#62;\nline two"));
  }
});

test("Guide preserves per-call prompts and Raw after completion without a manifest", () => {
  const run = inspector();
  run(`episode.incomplete = true;
    const data = {id: "t", stage: "locate"};
    beginInference(turns, {data: {...data, prompt: "first"}});
    beginInference(turns, {data: {...data, prompt: "second"}});
    attachInput(turns[0], {...data, index: 1, input: {text: "recorded"}});
    guideChoice = {turn: 0, step: 1};`);
  assert.match(run("guide()"), /second/);
  run(`finishInference(turns, {data: {turn: {id: "t", branches: [data, data]}}});`);
  const html = run("guide()");
  assert.match(html, /LOCATE #2/);
  assert.match(html, /second/);
  assert.doesNotMatch(html, /first/);
  assert.match(html, /data-guide-raw="1" >Raw/);
  run("guideChoice.step = 0");
  assert.match(run("guide()"), /data-guide-raw="0" disabled/);
  assert.match(run("guide()"), /first/);
});

test("direct guide uses ACT and links detector steps to its originating request", () => {
  const run = inspector();
  run(`episode.manifest.mode = "direct";
    Object.assign(episode.manifest.configuration.task, {actPrompt: "direct prompt", decidePrompt: "inactive prompt"});
    turns = [{op: "CLICK", steps: [{stage:"stability"}, {stage:"act", prompt:"act request"}],
      locations:[{request: {tool:"locate-text"}}]}];
    stage = 2;`);
  const html = run("guide()");
  assert.match(html, /direct prompt/);
  assert.match(html, /act request/);
  assert.doesNotMatch(html, /inactive prompt|舊版指南首行/);
});

test("text cards and collapsed details have dedicated copy controls", () => {
  const run = inspector();
  for (const fn of ["card", "details"]) {
    const html = run(fn + '("title", "one & two")');
    assert.match(html, /data-copy-panel="pre">複製/);
    assert.match(html, /one &#38; two/);
  }
});

test("copy reads the clicked panel at tap time with whitespace intact", () => {
  const run = inspector();
  run(`
    const copied = [];
    function copyReference(text) { copied.push(text); }
    const body = {textContent: "  first\\n", matches: () => true};
    const button = {dataset: {copyPanel: "pre"}, closest: () => ({
      querySelector: sel => sel === "pre" ? body : null
    })};
    const click = () => document.onclick({
      target: {closest: () => button}, preventDefault() {}
    });
    click();
    body.textContent = "second\\nline two";
    click();
    button.disabled = true;
    click();
  `);
  assert.deepEqual([...run("copied")], ["  first\n", "second\nline two"]);
});
