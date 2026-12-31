const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const { inferenceSteps, stepRow } = vm.runInNewContext(
  fs.readFileSync(__dirname + "/trace.js", "utf8") +
    "\n;({inferenceSteps,stepRow})",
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
  const html = stepRow({ steps }, steps[1], 1, true);
  assert.match(html, /ZOOM #2/);
  assert.match(html, /cell B/);
  assert.match(html, /green/);
  assert.doesNotMatch(html, /blue|cell A/);
  assert.doesNotMatch(stepRow({ steps }, steps[1], 1, false), /green|cell B/);
  assert.equal(steps[2].answer, undefined);
  assert.match(stepRow({ steps }, steps[2], 2, true), />par</);
});

test("show parsed grid only for its originating decision, distinct from raw text", () => {
  const steps = inferenceSteps({
    branches: [
      { stage: "decide", answer: { generatedTokens: 53 } },
      { stage: "decide", answer: { text: "DONE" } },
    ],
  });
  const t = { steps, grid: { Rows: 6, Columns: 5, Question: "color" } };
  const first = stepRow(t, steps[0], 0, true);
  assert.match(first, /未保存回應原文/);
  assert.match(first, /6 × 5/);
  assert.doesNotMatch(stepRow(t, steps[1], 1, true), /color|6 × 5/);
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
