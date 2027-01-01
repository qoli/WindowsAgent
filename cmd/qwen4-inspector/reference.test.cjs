const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const code = fs.readFileSync(__dirname + "/reference.js", "utf8");

test("only the selected turn's invocation is included", () => {
  const { reference } = vm.runInNewContext(code + "\n;({reference})");
  const manifest = {
    runId: "evr_test",
    start: "2026-01-02T01:02:03Z",
    private: "private",
  };
  const id = reference(manifest);
  assert.equal(id, "evr_test 2026-01-02T01:02:03Z");
  const turn = {
    id: "abc-12",
    events: ["abc-11", "abc-12"].map((callId) => ({
      event: "receipt",
      data: { call: { callId }, invocationId: "act_" + callId },
    })),
  };
  assert.equal(
    reference(manifest, turn, "locate"),
    id + " abc-12 locate act_abc-12",
  );
  assert.equal(
    reference(manifest, { id: "abc-5", prompt: "private" }, "read"),
    id + " abc-5 read",
  );
  assert.equal(
    reference(manifest, { id: "abc-7" }, "proof"),
    id + " abc-7 proof",
  );
});

test("LAN tap selects the exact code and leaves manual copy on denial", async () => {
  const field = {
    focus() {},
    select() {},
    setSelectionRange(a, b) {
      this.range = [a, b];
    },
  };
  const message = {};
  const panel = {
    hidden: true,
    querySelector: (s) => (s === "span" ? message : field),
  };
  let allow = true;
  const context = {
    navigator: {},
    clearTimeout() {},
    setTimeout() {},
    document: {
      querySelector: () => panel,
      execCommand: (op) => {
        assert.equal(op, "copy");
        assert.equal(field.hidden, false);
        return allow;
      },
    },
  };
  const copy = vm.runInNewContext(code + "\n;copyReference", context);
  await copy("abc-1", "複製任務 ID");
  assert.equal(field.hidden, true);
  assert.match(message.textContent, /已複製/);
  allow = false;
  await copy("abc-2 read", "複製此步 ID");
  assert.equal(field.value, "abc-2 read");
  assert.deepEqual(field.range, [0, 10]);
  assert.equal(field.hidden, false);
  assert.match(message.textContent, /長按/);
});

test("stored journals address the original turn and repeated stage", () => {
  const { reference } = vm.runInNewContext(code + "\n;({reference})");
  const m = { journalId: "jr_20260101_" + "a".repeat(32) };
  assert.equal(reference(m), m.journalId);
  assert.equal(reference(m, { id: "trace-3" }, "observe"), m.journalId + "/3/observe");
  assert.equal(reference(m, { id: "trace-3" }, "locate #2"), m.journalId + "/3/locate/2");
});
