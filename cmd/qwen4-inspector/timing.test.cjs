const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const { actionTimings, averageTiming } = vm.runInNewContext(
  fs.readFileSync(__dirname + "/timing.js", "utf8") +
    "\n;({actionTimings,averageTiming})",
);

function turn(id, pullMs = 200) {
  return {
    event: "turn",
    data: {
      turn: { id, op: "PRESS" },
      pullStartedAt: "2026-01-01T00:00:01.123456Z",
      pullMs,
    },
  };
}
function send(callId, elapsedMs) {
  return {
    event: "input.sending",
    at: "2026-01-01T00:00:04.5Z",
    elapsedMs,
    data: { callId },
  };
}
function submit(callId) {
  return { event: "submission", data: { call: { callId } } };
}

test("measure from decision frame receipt, ignore vetoed sends and duplicate submissions", () => {
  const rows = actionTimings([
    turn("a"),
    send("a", 4500),
    submit("a"),
    submit("a"),
    turn("wait"),
    turn("veto"),
    send("veto", 6100),
    turn("b", 300),
    send("b", 9760.054),
    submit("b"),
  ]);
  assert.equal(rows.length, 2);
  assert.equal(rows[0].screen, 3177);
  assert.equal(rows[0].interval, null);
  assert.equal(rows[1].number, 4);
  assert.equal(averageTiming(rows, "screen"), 3127);
  assert.equal(averageTiming(rows, "interval").toFixed(2), "5260.05");
});

test("missing and non-monotonic times do not become zero or bridge a gap", () => {
  const rows = actionTimings([
    turn("a", null),
    send("a", 2000),
    submit("a"),
    turn("b", 4000),
    send("b", 1000),
    submit("b"),
    turn("c"),
    submit("c"),
    turn("d"),
    send("d", 6000),
    submit("d"),
  ]);
  assert.equal(rows.length, 4);
  assert.equal(averageTiming(rows, "interval"), null);
  assert.equal(averageTiming(rows, "screen"), 3177);
  assert.equal(actionTimings([turn("e"), send("e", 8000)]).length, 0);
  assert.equal(averageTiming([], "screen"), null);
});

const { beginInference, finishInference, turnTiming } = vm.runInNewContext(
  ["trace", "timing"].map(f => fs.readFileSync(__dirname + "/" + f + ".js", "utf8")).join("\n") +
    "\n;({beginInference,finishInference,turnTiming})",
);

test("turn duration includes gaps and preserves repeated tool calls without dispatch", () => {
  const turns = [];
  const data = { id: "one", stage: "locate" };
  for (const elapsedMs of [100, 230])
    beginInference(turns, { data, elapsedMs });
  assert.equal(turnTiming(turns[0]).duration, null);
  finishInference(turns, { elapsedMs: 300, data: { turn: {
    id: "one",
    tokenBudgets: [
      { stage: "locate", elapsedMs: 110, generatedTokens: 0 },
      { stage: "locate", elapsedMs: 60, generatedTokens: 12 },
    ],
  } } });
  const { duration, tools } = turnTiming(turns[0]);
  assert.equal(duration, 200);
  assert.equal(tools[0].name, "LOCATE #1");
  assert.equal(tools[0].tokens, 0);
  assert.equal(tools[1].name, "LOCATE #2");
  assert.equal(tools[1].duration, 60);
  assert.equal(tools[1].tokens, 12);
});

test("missing start and failed tool measurements stay unknown", () => {
  const { duration, tools } = turnTiming({ at: 400, steps: [
    { stage: "read", elapsedMs: 80, answer: { generatedTokens: 4 } },
    { stage: "decide", elapsedMs: 0, error: "cancelled" },
  ] });
  assert.equal(duration, null);
  assert.equal(tools[0].tokens, 4);
  assert.equal(tools[1].duration, null);
  assert.equal(tools[1].tokens, null);
});
