const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const { traceTurn, recordLocator, observationGuidance, guideComparison, visionSummary, beginInference, finishInference, attachResponse, attachInput, inputViews, inferenceSteps, stepRow, inferencePanels } = vm.runInNewContext(
  fs.readFileSync(__dirname + "/trace.js", "utf8") +
    "\n;({traceTurn,recordLocator,observationGuidance,guideComparison,visionSummary,beginInference,finishInference,attachResponse,attachInput,inputViews,inferenceSteps,stepRow,inferencePanels})",
  { esc: String, details: () => "", json: JSON.stringify, fmt: String },
);

test("each repeated request opens its own prompt and response", () => {
  const steps = inferenceSteps({
    tokenBudgets: [
      { stage: "zoom", prompt: "cell A" },
      { stage: "zoom", prompt: "cell B" },
      { stage: "zoom", prompt: "cell C", truncated: true, partial: "par" },
    ],
    branches: [
      { stage: "zoom", answer: { text: "blue" } },
      { stage: "zoom", answer: { text: "green" } },
    ],
  });
  const html = inferencePanels({ steps }, 1);
  assert.match(html, /ZOOM #2/);
  assert.match(html, /cell B/);
  assert.match(html, /green/);
  assert.doesNotMatch(html, /blue|cell A/);
  assert.doesNotMatch(stepRow({ steps }, steps[1], 1, false), /green|cell B/);
  assert.equal(steps[2].answer, undefined);
  assert.match(inferencePanels({ steps }, 2), />par</);
});

test("show parsed grid only for its originating decision, distinct from raw text", () => {
  const steps = inferenceSteps({
    branches: [
      { stage: "decide", answer: { generatedTokens: 53 } },
      { stage: "decide", answer: { text: "DONE" } },
    ],
  });
  const t = { steps, grid: { Rows: 6, Columns: 5, Question: "color" } };
  const first = inferencePanels(t, 0);
  assert.match(first, /未保存回應原文/);
  assert.match(first, /6 × 5/);
  assert.doesNotMatch(inferencePanels(t, 1), /color|6 × 5/);
});

test("live requests appear before the turn and reconcile in place", () => {
  const { beginInference, finishInference } = vm.runInNewContext(
    fs.readFileSync(__dirname + "/trace.js", "utf8") +
      "\n;({beginInference,finishInference})",
  );
  const turns = [];
  const data = {
    id: "t",
    frame: { sequence: 17 },
    stage: "zoom",
    prompt: "first",
    source: { width: 100 },
  };
  beginInference(turns, { data, elapsedMs: 10 });
  assert.equal(turns[0].source.width, 100);
  for (let i = 1; i < 152; i++)
    beginInference(turns, {
      data: {
        ...data,
        prompt: "step" + i,
        previous: { stage: "zoom", answer: { text: "answer" + i } },
      },
    });
  assert.equal(turns.length, 1);
  assert.equal(turns[0].steps[150].answer.text, "answer151");
  assert.equal(turns[0].steps[151].label, "zoom #152");
  assert.equal(turns[0].steps[151].pending, true);
  finishInference(turns, {
    data: {
      turn: {
        id: "t",
        branches: [{ stage: "zoom", answer: { text: "done" } }],
      },
    },
  });
  assert.equal(turns.length, 1);
  assert.equal(turns[0].steps[0].answer.text, "done");
  assert.ok(!turns[0].inProgress);
});

test("disabled reasoning has no thinking panel in Live or Replay", () => {
  const { beginInference, finishInference } = vm.runInNewContext(
    fs.readFileSync(__dirname + "/trace.js", "utf8") +
      "\n;({beginInference,finishInference})",
  );
  const turns = [];
  const data = { id: "off", stage: "decide", thinkingTrace: false };
  beginInference(turns, { data });
  const html = () => inferencePanels(turns[0], 0);
  assert.doesNotMatch(html(), /Thinking|思考/);
  finishInference(turns, {
    data: { turn: { id: data.id, branches: [{ stage: data.stage, answer: { text: "WAIT" } }] } },
  });
  assert.doesNotMatch(html(), /Thinking|思考/);
  assert.match(inferencePanels(turns[0], 0), /WAIT/);
});

test("Thinking follows the exact request from Live through Replay", () => {
  const { beginInference, appendThinking, finishInference } =
    vm.runInNewContext(
      fs.readFileSync(__dirname + "/trace.js", "utf8") +
        "\n;({beginInference,appendThinking,finishInference})",
    );
  const turns = [];
  const data = { id: "t", stage: "decide" };
  beginInference(turns, { data });
  assert.match(
    inferencePanels(turns[0], 0),
    /此版 Runner 未記錄/,
  );
  assert.match(
    inferencePanels({ steps: [{ ...data, pending: true, thinkingTrace: true }] }, 0),
    /等待 Thinking/,
  );
  const first = {
    ...data,
    index: 0,
    tokens: 1,
    state: "streaming",
    text: "甲",
  };
  const step = appendThinking(turns[0], first);
  assert.match(inferencePanels(turns[0], 0), /生成中.*甲/s);
  for (const mismatch of [{ id: "other" }, { stage: "zoom" }, { index: 1 }])
    assert.equal(
      appendThinking(turns[0], { ...first, ...mismatch }),
      undefined,
    );
  appendThinking(turns[0], {
    ...first,
    state: "complete",
    tokens: 2,
    text: "乙",
  });
  beginInference(turns, { data });
  appendThinking(turns[0], {
    ...first,
    index: 1,
    state: "incomplete",
    text: "丙",
  });
  finishInference(turns, {
    data: {
      turn: {
        id: "t",
        tokenBudgets: [data, { ...data, truncated: true }],
        branches: [{ ...data, answer: { text: "DONE" } }],
      },
    },
  });
  const [a, b] = turns[0].steps;
  assert.equal(a.thinking.text, "甲乙");
  assert.equal(a.answer.text, "DONE");
  assert.match(inferencePanels(turns[0], 1), /未完成.*丙/s);
  assert.match(inferencePanels({ steps: [data] }, 0), /未保存 Thinking 原文/);
});

test("step selection never inserts panels inside the step list", () => {
  const step = {
    stage: "decide",
    prompt: "guide ".repeat(500),
    thinking: { text: "", tokens: 0, state: "complete" },
    answer: { text: "MOVE AT 100,200" },
  };
  const html = stepRow({ steps: [step] }, step, 0, true);
  assert.doesNotMatch(html, /Thinking|panels-0|<details/);
  assert.doesNotMatch(html, /class="reply"|class="prompt"/);
  const panels = inferencePanels({ steps: [step] }, 0);
  assert.match(panels, /class="reply".*MOVE AT 100,200.*<\/section>\s*<section class="prompt".*guide/s);
  assert.equal(inferencePanels({ steps: [] }, 0), "");
});

test("AT maps both drag endpoints to native pixels and honors letterboxing", () => {
  const { pointerTargets, drawTargets } = vm.runInNewContext(
    fs.readFileSync(__dirname + "/trace.js", "utf8") +
      "\n;({pointerTargets,drawTargets})",
  );
  const drag = { op: "DRAG", target: "AT 62,181", destination: "AT 234,463" };
  const points = pointerTargets(drag, 2560, 1440);
  assert.deepEqual(
    Array.from(points, (p) => [p.x, p.y]),
    [
      [159, 261],
      [599, 667],
    ],
  );
  const svg = drawTargets(points, 2560, 1440, 1280, 1000);
  assert.match(svg, /translate\(79.75 270.75\)/);
  assert.match(svg, /translate\(299.75 473.75\)/);
  assert.match(svg, /rotate/);
  assert.match(svg, /<circle r="9".*起點.*M0 -12L12 0L0 12L-12 0Z.*終點/s);
  assert.doesNotMatch(
    drawTargets(points.slice(0, 1), 2560, 1440, 390, 220),
    /aim-label/,
  );
  for (const op of ["RIGHT", "MOVE", "CLICK"]) {
    const [p] = pointerTargets({ op, target: "AT (0，999)" }, 640, 480);
    assert.deepEqual([p.x, p.y], [0, 479]);
  }
  for (const invalid of [
    { op: "DONE" },
    { destination: "AT 1000,0" },
    { target: "AT -1,9" },
    { point: { x: 5000, y: 0 } },
  ])
    assert.equal(pointerTargets({ ...drag, ...invalid }, 2560, 1440).length, 0);
});

test("staged drag shows both native points only after both locations", () => {
  const { pointerTargets } = vm.runInNewContext(
    fs.readFileSync(__dirname + "/trace.js", "utf8") +
      "\n;({pointerTargets})",
  );
  const turn = {
    op: "DRAG",
    target: "tile",
    destination: "at the top left",
    point: { x: 500, y: 250 },
    to: { x: 0, y: 0 },
    steps: inferenceSteps({
      branches: [
        { stage: "stability", answer: { text: "READY" } },
        { stage: "observe", answer: { text: "ready" } },
        { stage: "decide", answer: { text: "DRAG tile | at the top left" } },
        { stage: "locate", answer: { text: "500,500" } },
        { stage: "locate", answer: { text: "0,0" } },
      ],
    }),
  };
  assert.match(stepRow(turn, turn.steps[0], 0, true), /STABILITY.*穩定判斷/s);
  assert.match(stepRow(turn, turn.steps[1], 1, false), /OBSERVE.*讀屏/s);
  assert.deepEqual(Array.from(pointerTargets(turn, 1000, 500)), [
    turn.point,
    turn.to,
  ]);
  const routed = { ...turn, steps: [...turn.steps, turn.steps.at(-1)],
    locations: [{ point: turn.point }, { point: turn.to }] };
  assert.equal(pointerTargets(routed, 1000, 500).length, 2);
  routed.locations[1] = { failure: "miss" };
  assert.equal(pointerTargets(routed, 1000, 500).length, 0);
  turn.events = [{ event: "discard" }];
  assert.equal(pointerTargets(turn, 1000, 500).length, 0);
  turn.events = [];
  turn.steps.pop();
  assert.equal(pointerTargets(turn, 1000, 500).length, 0);
});

test("Stability displays every input in order, including identical captures", () => {
  const frames = [3, 4, 6, 7].map((sequence) => ({
    sequence,
    sha256: "a".repeat(64),
  }));
  const turn = {
    stabilityFrames: frames,
    steps: [{ stage: "stability" }, { stage: "observe" }],
  };
  const html = inferencePanels(turn, 0, 2);
  assert.match(html, /#3.*#4.*#6.*#7/s);
  assert.equal(html.match(/<img src="episode\/2\//g)?.length, 4);
  assert.doesNotMatch(inferencePanels(turn, 1, 2), /stability-frames/);
  turn.steps[0].pending = true;
  assert.doesNotMatch(inferencePanels(turn, 0, 2), /<img/);
});

test("discard reason and rejected response belong to the final decision only", () => {
  const t = {
    id: "example",
    steps: inferenceSteps({ tokenBudgets: [
      { stage: "decide" },
      { stage: "decide", generatedTokens: 30 },
    ] }),
    events: [{ event: "discard", data: { proposal: "example", reason: "REALTIME_INVALID_DECISION" } }],
  };
  assert.doesNotMatch(inferencePanels(t, 0), /指令格式無效/);
  assert.match(inferencePanels(t, 1), /指令格式無效，未派發.*[\s\S]*30 tokens/);
  t.events[0].data.proposal = "other";
  assert.doesNotMatch(inferencePanels(t, 1), /指令格式無效/);
  t.steps[1].rejectedResponse = "DRAG source only";
  assert.match(inferencePanels(t, 1), /DRAG source only/);
  t.steps[1].responseRedacted = true;
  assert.doesNotMatch(inferencePanels(t, 1), /DRAG source only/);
  assert.match(inferencePanels(t, 1), /已遮蔽/);
});

test("worker input stays with the matching Live and Replay step", () => {
  const turns = [];
  const data = { id: "t", stage: "decide", prompt: "history\ncurrent" };
  beginInference(turns, { data });
  beginInference(turns, { data });
  const input = {
    ids: [12, 248056, 248056, 15],
    text: "history\ncurrent<|image_pad|><|image_pad|>tail",
    imageKeys: ["a"],
  };
  const d = { ...data, input, index: 1 };
  for (const mismatch of [{ id: "other" }, { stage: "zoom" }, { index: 0 }])
    assert.equal(attachInput(turns[0], { ...d, ...mismatch }), undefined);
  assert.equal(attachInput(turns[0], d).input, input);
  finishInference(turns, { data: { turn: { id: "t", tokenBudgets: [data, data] } } });
  const [old, latest] = turns[0].steps;
  assert.equal(inputViews(old).length, 1);
  assert.equal(inputViews(old)[0][1], data.prompt);
  const views = inputViews(latest);
  assert.match(views[0][1], /current\[圖片 1 · 2 tokens\]tail/);
  assert.equal(views[1][1], input.text);
  assert.equal(views[2][1], JSON.stringify(input.ids));
  assert.equal(attachInput(turns[0], d), undefined);
});

test("vision metadata follows the selected tool, including repeated Locate", () => {
  const runtime = { width: 960, height: 544 };
  const tools = {
    observe: { width: 1280, height: 720, model: "reader", maxOutputTokens: 900 },
    locate: { width: 1536, height: 864, model: "pointer", reasoningEffort: "low", maxOutputTokens: 256 },
  };
  const steps = inferenceSteps({ tokenBudgets: [{ stage: "observe" }, { stage: "locate" }, { stage: "locate" }] });
  assert.equal(visionSummary({ runtime }, steps[0]), "Vision 960 × 544");
  assert.equal(visionSummary({ runtime, tools }, steps[0]), "OBSERVE · Vision 1280 × 720 · reader · effort 服務預設 · 上限 900 tokens");
  assert.equal(visionSummary({ runtime, tools }, steps[2]), "LOCATE · Vision 1536 × 864 · pointer · effort low · 上限 256 tokens");
  assert.equal(visionSummary({ runtime, tools }, undefined), "Vision —");
});

test("copy response is enabled only for visible model text", () => {
  const render = step => inferencePanels({ steps: [{ stage: "observe", ...step }] }, 0);
  for (const step of [{ pending: true }, { generatedTokens: 30 },
    { responseRedacted: true, answer: { text: "hidden" } }]) {
    const html = render(step);
    assert.match(html, /data-copy-panel="pre" disabled>複製回應/);
    assert.doesNotMatch(html, /hidden/);
  }
  for (const step of [{ answer: { text: "line one\nline two" } },
    { truncated: true, partial: "partial" }])
    assert.match(render(step), /data-copy-panel="pre">複製回應/);
});

test("independent Observe guidance keeps the full guide and appears in comparisons", () => {
  const task = { goal: "Open", guide: "First stage\nSecond stage", condition: "Visible" };
  assert.equal(observationGuidance(task), "First stage");
  const current = { ...task, observePrompt: "Find a route\nKeep labels" };
  assert.equal(observationGuidance(current), current.observePrompt);
  assert.ok(guideComparison(current).includes("[OBSERVE]\n" + current.observePrompt));
  assert.ok(guideComparison(current).includes(task.guide));
  assert.notEqual(guideComparison(task), guideComparison(current));
});

test("Observe identifies intent and legacy readings from the recorded prompt", () => {
  for (const [prompt, label] of [
    ["Goal: Open the menu\n\nFind a way to open it.", "行動意圖"],
    ["Suggest what can advance the goal now, using only the current screenshot", "行動意圖"],
    ["Use ONLY this latest screenshot. Read labels.", "讀屏"],
  ]) {
    const steps = inferenceSteps({ tokenBudgets: [{ stage: "observe", prompt }] });
    assert.ok(stepRow({ steps }, steps[0], 0, false).includes(label));
  }
});

test("journal response survives a rejected turn and wins over branch summaries", () => {
  const turns = [];
  const data = { id: "t", stage: "decide" };
  beginInference(turns, { data });
  const row = { ...data, index: 0, generatedTokens: 95, text: "unvalidated reply" };
  for (const mismatch of [{ id: "other" }, { index: 1 }, { stage: "observe" }])
    assert.equal(attachResponse(turns[0], { ...row, ...mismatch }), undefined);
  attachResponse(turns[0], row);
  assert.match(inferencePanels(turns[0], 0), /unvalidated reply/);
  finishInference(turns, { data: { turn: { id: "t",
    branches: [{ stage: "decide", answer: { text: "summary" } }],
    tokenBudgets: [{ stage: "decide", generatedTokens: 95 }],
  } } });
  turns[0].events.push({ event: "discard", data: { proposal: "t", reason: "LOCATE_INVALID_REQUEST" } });
  const html = inferencePanels(turns[0], 0);
  assert.match(html, /定位請求無效，未派發/);
  assert.match(html, /unvalidated reply/);
  assert.doesNotMatch(html, /紀錄未保存回應原文/);
});

test("response-only steps survive missing budgets and redactions stay masked", () => {
  const turns = [];
  const data = { id: "t", stage: "locate" };
  beginInference(turns, { data });
  attachResponse(turns[0], { ...data, index: 0, text: "first" });
  beginInference(turns, { data });
  attachResponse(turns[0], { ...data, index: 1, responseRedacted: true });
  finishInference(turns, { data: { turn: { id: "t" } } });
  assert.match(inferencePanels(turns[0], 0), /first/);
  assert.match(inferencePanels(turns[0], 1), /已遮蔽/);
  assert.match(inferencePanels(turns[0], 1), /data-copy-panel="pre" disabled/);
});

test("both drag endpoints remain distinct, including failed detector calls", () => {
  const request = { tool: "locate-object", object: "card" };
  const original = { op: "DRAG", steps: [{ stage: "decide" }], locations: [
    { request, point: { x: 0, y: 5 }, elapsedMs: 400 },
    { request, failure: "OBJECT_NOT_FOUND", elapsedMs: 1500 },
  ] };
  const t = traceTurn(original);
  assert.equal(original.steps.length, 1);
  assert.equal(t.steps.length, 3);
  assert.equal(t.steps[2].label, "locate-object #2");
  assert.match(stepRow(t, t.steps[1], 1, false), /起點 · \(0, 5\)/);
  assert.match(stepRow(t, t.steps[2], 2, true), /終點 · OBJECT_NOT_FOUND/);
  assert.match(inferencePanels(t, 2), /OBJECT_NOT_FOUND.*[\s\S]*card/);
});

test("live OCR before VLM keeps the original model indexes and one row per endpoint", () => {
  const turns = [];
  const start = { id: "t", op: "DRAG", index: 0, request: { tool: "locate-text" } };
  beginInference(turns, { data: { id: "t", stage: "decide" } });
  const t = turns[0];
  recordLocator(t, "locator.start", start);
  assert.equal(traceTurn(t).steps[1].pending, true);
  const first = { request: start.request, point: { x: 10, y: 20 }, elapsedMs: 31 };
  recordLocator(t, "locator.result", { ...start, location: first });
  const request = { tool: "locate-vlm", target: "card" };
  recordLocator(t, "locator.start", { ...start, index: 1, request });
  beginInference(turns, { data: { id: "t", stage: "locate", prompt: "where" } });
  const input = { text: "raw" };
  attachInput(t, { id: "t", stage: "locate", index: 1, input });
  const last = { request, elapsedMs: 80, point: { x: 5, y: 6 } };
  recordLocator(t, "locator.result", { id: "t", index: 1, location: last });
  const check = () => {
    const rows = traceTurn(turns[0]).steps;
    assert.equal(rows.length, 3);
    assert.equal(rows[1].stage, "locate-text");
    assert.equal(rows[2].label, "locate-vlm #1");
    assert.equal(rows[2].input, input);
    assert.equal(rows[2].elapsedMs, 80);
    assert.equal(rows[2].pending, false);
  };
  check();
  finishInference(turns, { data: { turn: { id: "t", op: "DRAG", locations: [first, last],
    tokenBudgets: [{ stage: "decide" }, { stage: "locate", elapsedMs: 70 }] } } });
  check();
});

test("ACT keeps both direct points with the model response and no extra requests", () => {
  const act = { stage: "act", prompt: "Choose now", response: {text: "raw drag"} };
  const original = { op: "DRAG", steps: [{ stage: "stability" }, act], locations: [
    { request: {tool: "point", x: 0, y: 999}, point: {x: 0, y: 1439} },
    { request: {tool: "point", x: 500, y: 500}, point: {x: 1281, y: 720} },
  ] };
  const shown = traceTurn(original);
  assert.equal(shown.steps.length, 2);
  assert.equal(shown.steps[1], act);
  const html = inferencePanels(shown, 1);
  assert.match(html, /raw drag/);
  assert.match(html, /Choose now/);
  assert.match(html, /起點 · point \(0, 999\) → \(0, 1439\) px/);
  assert.match(html, /終點 · point \(500, 500\) → \(1281, 720\) px/);
  assert.match(stepRow(shown, act, 1, true), /直接行動/);
  original.locations[1] = { request: {tool: "locate-vlm"}, point: {x: 5,y: 7} };
  original.steps.push({stage:"locate", prompt:"find it"});
  const mixed = traceTurn(original);
  assert.equal(mixed.steps.length, 3);
  assert.equal(mixed.steps[2].endpoint, "終點");
  assert.equal(mixed.steps[2].prompt, "find it");
  assert.doesNotMatch(inferencePanels(mixed, 1), /終點 · point/);
});

test("Go discard arrives after the response and only marks the matching final step", () => {
  const t = { id: "t", events: [], steps: [
    { stage: "observe" }, { stage: "decide", response: { text: "raw reply" } },
  ] };
  const render = () => inferencePanels(t, 1);
  assert.doesNotMatch(render(), /Go Runtime/);
  t.events.push({ event: "discard", data: { proposal: "t", reason: "REALTIME_INVALID_DECISION" } });
  assert.match(render(), /Go Runtime.*REALTIME_INVALID_DECISION[\s\S]*raw reply/);
  assert.match(stepRow(t, t.steps[1], 1, true), /warn.*active[\s\S]*未派發/);
  assert.doesNotMatch(inferencePanels(t, 0), /Go Runtime/);
  t.steps.push({ stage: "locate-object", location: { request: {} }, label: "locator" });
  t.events[0].data.reason = "OTHER_RUNTIME_ERROR";
  assert.doesNotMatch(render(), /Go Runtime/);
  assert.match(inferencePanels(t, 2), /Go Runtime.*OTHER_RUNTIME_ERROR/);
  t.events[0].data.proposal = "other";
  assert.doesNotMatch(inferencePanels(t, 2), /Go Runtime/);
});

test("tool parameters remain copyable independently of pending or failed results", () => {
  const request = {tool: "locate-object", container: "grid", object: "blue jewel"};
  for (const pending of [true, false]) {
    const t = traceTurn({steps: [], locations: [{request, pending, failure: pending ? "" : "OBJECT_NOT_FOUND"}]});
    const html = inferencePanels(t, 0);
    assert.match(html, /Request · 工具參數.*data-copy-panel="pre">複製參數/);
    assert.ok(html.includes(JSON.stringify(request)));
    assert.equal(html.includes('data-copy-panel="pre" disabled>複製結果'), pending);
  }
});

test("independent copy controls cover prompt, thinking, grid and discard reason", () => {
  const html = inferencePanels({
    id: "t", steps: [{stage: "decide", prompt: "go", thinking: {text: "text"}}],
    grid: {Rows: 2, Columns: 3, Question: "where"},
    events: [{event: "discard", data: {proposal: "t", reason: "invalid"}}],
  }, 0);
  for (const label of ["複製提示詞", "複製思考", "複製 GRID", "複製原因"])
    assert.ok(html.includes('">' + label + '</button>'));
});
