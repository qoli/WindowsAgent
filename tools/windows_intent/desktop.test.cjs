// Public Desktop tool responses only. No live tools, captures or deliveries.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");
const route = vm.runInNewContext(
  fs.readFileSync(__dirname + "/desktop.js", "utf8"),
  { setTimeout: (done) => done() },
);
const threadId = "00000000-0000-0000-0000-000000000001";
const turnId = "00000000-0000-0000-0000-000000000002";
const id = "1".repeat(32),
  nextId = "2".repeat(32);
const ok = (body) => ({ content: [{ text: JSON.stringify(body) }] });
const imageView = (b) => ({ type: "imageView", path: "/frame/" + b + ".jpg" });
const message = (text, phase = "commentary") => ({
  type: "agentMessage",
  phase,
  text,
});
const xml =
  '<!--F9OSD <overlay x="50" y="10"><text>可以升級</text><arrow x1="460" y1="55" x2="520" y2="128">等級</arrow></overlay> -->';
const progress = (...items) => ({ status: "inProgress", items });
const complete = (...items) => ({ status: "completed", items });
const delegation = {
  type: "functionCallOutput",
  namespace: "codex_app",
  name: "send_message_to_thread",
};
function fixture({
  active = false,
  items = [id],
  frames = [],
  uncertain = false,
  wrongThread = false,
  cancel = false,
  noOSD = false,
  slowInput = false,
  paused = false,
  resume,
  backlog = false,
} = {}) {
  const calls = [],
    replies = [],
    reports = [],
    sent = [];
  let sender = active,
    batchId,
    replyFor;
  const tools = {
    async exec_command({ cmd, tty }) {
      assert.ok(cmd.includes(" --worker --thread " + threadId));
      const rest = cmd.split("receiver.py ")[1],
        action = rest.split(" ")[0];
      calls.push(action);
      let result;
      switch (action) {
        case "listen":
          result = { token: "5".repeat(32), resume };
          break;
        case "wait":
          if (items.length)
            result = {
              state: "pending",
              id: items[0],
              latest: backlog ? items.at(-1) : items[0],
              threadId: wrongThread ? turnId : threadId,
            };
          else
            result = {
              state: paused ? "paused" : "idle",
              receiver: "connected",
            };
          break;
        case "claim": {
          batchId = items.shift();
          assert.ok(cmd.includes("--id " + batchId));
          assert.equal(cmd.includes("--steering"), sender);
          result = cancel
            ? { state: "changed" }
            : {
                id: batchId,
                threadId,
                prompt: "request " + batchId,
                lastImage: imageView(batchId).path,
              };
          break;
        }
        case "ack":
          assert.ok(cmd.includes("--turn " + turnId));
          result = { state: "sent" };
          break;
        case "answer":
          assert.ok(tty && cmd.endsWith(" --handshake"));
          assert.ok(cmd.startsWith("python3 -B tools/windows_intent/receiver.py answer "));
          assert.ok(
            !cmd.includes("文字") &&
              !cmd.includes("<overlay") &&
              !cmd.includes("SECRET"),
          );
          replyFor = rest.split("--id ")[1].split(" ")[0];
          if (noOSD)
            return { exit_code: 1, output: '{"error":"disconnected"}' };
          return { session_id: 100, output: slowInput ? "" : "F9_READY\n" };
        case "pulse":
          result = { state: paused ? "paused" : "listening" };
          break;
        case "close":
          result = { state: "closed" };
          break;
        default:
          assert.fail(action);
      }
      return { exit_code: 0, output: JSON.stringify(result) };
    },
    async write_stdin({ chars, session_id }) {
      assert.equal(session_id, 100);
      if (slowInput) {
        assert.equal(chars, "");
        slowInput = false;
        calls.push("ready");
        return { session_id: 100, output: "F9_READY\n" };
      }
      replies.push({ batch: replyFor, ...JSON.parse(chars) });
      return { exit_code: 0, output: JSON.stringify({ phase: "shown" }) };
    },
    async mcp__codex_app__read_thread(args) {
      assert.equal(args.threadId, threadId);
      const thread = {
        id: threadId,
        kind: "codex",
        hostId: "local",
        status: { type: sender ? "active" : "idle" },
      };
      if (!args.includeTurns) return ok({ thread });
      calls.push("read");
      assert.equal(args.includeOutputs, false);
      const page =
        frames.shift() ||
        complete(imageView(batchId), message("文字 " + xml, "final_answer"));
      if (page.status === "completed") sender = false;
      return ok({
        thread,
        turns: [
          { id: "unrelated", ...complete(message("SECRET", "final_answer")) },
          { id: turnId, ...page },
        ],
      });
    },
    async mcp__codex_app__send_message_to_thread(request) {
      assert.deepEqual(
        { ...request },
        { threadId, prompt: "request " + batchId },
      );
      sent.push(batchId);
      calls.push("send");
      sender = true;
      return ok({ threadId, turnId: uncertain ? undefined : turnId });
    },
  };
  return {
    calls,
    replies,
    reports,
    sent,
    run: (limit = 1, untilStopped = false) =>
      route(tools, threadId, {
        seconds: 8,
        untilStopped,
        limit,
        report: (e) => reports.push(e),
      }),
  };
}
test("a busy target is steered and accepts only isolated XML after the exact image", async () => {
  const f = fixture({
    active: true,
    frames: [
      complete(
        { type: "userMessage" },
        message("SECRET", "final_answer"),
        delegation,
        imageView(id),
        message("SECRET " + xml, "final_answer"),
      ),
    ],
  });
  assert.equal((await f.run()).sent, 1);
  assert.ok(f.reports.find((e) => e.state === "sent").steering);
  assert.equal(f.replies.at(-1).text, xml);
  assert.ok(!JSON.stringify(f.replies).includes("SECRET"));
});
test("two F9 presses can share a live turn without cross-posting the old answer", async () => {
  const f = fixture({
    items: [id, nextId],
    frames: [
      progress(delegation, imageView(id), message("F9｜第一張")),
      progress(delegation, imageView(id), message("F9｜第一張"), delegation),
      progress(
        delegation,
        imageView(id),
        message("F9｜第一張"),
        delegation,
        imageView(nextId),
        message("F9｜第二張"),
      ),
      complete(
        delegation,
        imageView(id),
        delegation,
        imageView(nextId),
        message(xml, "final_answer"),
      ),
    ],
  });
  assert.equal((await f.run(2)).sent, 2);
  assert.deepEqual(f.sent, [id, nextId]);
  assert.ok(f.replies.some((r) => r.skip === "redirected" && r.batch === id));
  const second = f.replies.filter((r) => r.batch === nextId);
  assert.equal(second.find((r) => r.stage === "partial").text, "F9｜第二張");
  assert.equal(second.at(-1).view, imageView(nextId).path);
  assert.equal(second.at(-1).text, xml);
});
test("public streaming filters unrelated commentary, reasoning and incomplete XML", async () => {
  const base = [
    imageView(id),
    { type: "reasoning", text: "SECRET" },
    message("SECRET"),
  ];
  const f = fixture({
    frames: [
      progress(...base),
      progress(...base, message("F9｜文字 <!--F9OSD <overlay")),
      progress(...base, message("F9｜文字"), imageView(nextId)),
      complete(...base, imageView(nextId), message(xml, "final_answer")),
    ],
  });
  await f.run();
  assert.deepEqual(
    f.replies.map((r) => r.stage),
    ["accepted", "viewing", "partial", "final"],
  );
  assert.equal(f.replies[2].text, "F9｜文字");
  assert.equal(f.replies[2].view, imageView(id).path);
  assert.equal(f.replies[3].view, imageView(nextId).path);
  assert.ok(!JSON.stringify(f.replies).includes("SECRET"));
});
test("an explicit F9 conclusion finishes before the original task's final answer", async () => {
  const f = fixture({
    active: true,
    frames: [
      progress(
        imageView(id),
        message("F9完畢｜結論 " + xml),
        message("SECRET"),
      ),
    ],
  });
  await f.run();
  assert.equal(f.replies.at(-1).stage, "final");
  assert.equal(f.replies.at(-1).text, "結論 " + xml);
});
test("no matching view or an intervening user cannot publish unrelated final text", async () => {
  for (const page of [
    complete(imageView(nextId), message("SECRET", "final_answer")),
    complete(
      imageView(id),
      { type: "userMessage" },
      message("SECRET", "final_answer"),
    ),
    complete(imageView(id), message("SECRET", "final_answer")),
    complete(imageView(id), delegation, message("SECRET", "final_answer")),
  ]) {
    const f = fixture({ active: true, frames: [page] });
    await f.run();
    assert.ok(f.replies.at(-1).skip);
    assert.ok(!JSON.stringify(f.replies).includes("SECRET"));
  }
});
test("cancelled batch cannot be sent", async () => {
  const f = fixture({ cancel: true, paused: true });
  assert.equal((await f.run()).sent, 0);
  assert.deepEqual(f.sent, []);
  assert.equal(f.calls.at(-1), "close");
});
test("unconfirmed tool results and target mismatch never replay", async () => {
  const f = fixture({ uncertain: true });
  await assert.rejects(f.run(), /unconfirmed send/);
  assert.deepEqual(f.calls, ["listen", "wait", "claim", "send", "close"]);
  const changed = fixture({ wrongThread: true });
  await assert.rejects(changed.run(), /invalid pending/);
  assert.deepEqual(changed.calls, ["listen", "wait", "close"]);
});
test("OSD failure cannot replay a delivered message", async () => {
  const f = fixture({ noOSD: true });
  assert.equal((await f.run()).sent, 1);
  assert.equal(f.sent.length, 1);
  assert.ok(f.reports.some((e) => e.state === "osd_unconfirmed"));
});

test("a turn that became busy during send never exports the prior job", async () => {
  for (const prior of [
    [{ type: "userMessage" }, delegation],
    [delegation, delegation],
  ]) {
    const f = fixture({
      frames: [
        complete(
          ...prior,
          imageView(id),
          message("SECRET " + xml, "final_answer"),
        ),
      ],
    });
    await f.run();
    assert.equal(f.replies.at(-1).text, xml);
    assert.ok(!JSON.stringify(f.replies).includes("SECRET"));
  }
});
test("a lost image anchor in a long turn disables plain-text forwarding", async () => {
  const f = fixture({
    frames: [
      progress(delegation, imageView(id)),
      complete(message("SECRET", "final_answer")),
    ],
  });
  await f.run();
  assert.equal(f.replies.at(-1).skip, "no_answer");
  assert.ok(!JSON.stringify(f.replies).includes("SECRET"));
});
test("a dedicated single F9 can still use its own short plain answer", async () => {
  const f = fixture({
    frames: [
      complete(delegation, imageView(id), message("文字", "final_answer")),
    ],
  });
  await f.run();
  assert.equal(f.replies.at(-1).text, "文字");
});

test("reconnecting watches the accepted turn without a second send", async () => {
  const f = fixture({
    items: [],
    resume: {
      id,
      turnId,
      lastImage: imageView(id).path,
      until: Date.now() + 5000,
    },
    frames: [
      progress(delegation, imageView(id), message("F9完畢｜重")),
      complete(
        delegation,
        imageView(id),
        message("SECRET " + xml, "final_answer"),
      ),
    ],
  });
  assert.equal((await f.run(0)).sent, 0);
  assert.deepEqual(f.sent, []);
  assert.deepEqual(
    f.replies.map((r) => r.stage),
    ["partial", "final"],
  );
  assert.equal(f.replies.at(-1).text, xml);
  assert.ok(!JSON.stringify(f.replies).includes("SECRET"));
});
test("malformed answer receipts cannot be used in shell commands", async () => {
  const f = fixture({
    items: [],
    resume: { id: "x && echo fail", turnId, lastImage: "unknown", until: 1234 },
  });
  await assert.rejects(f.run(0), /invalid answer receipt/);
  assert.deepEqual(f.calls, ["listen", "close"]);
});

test("queued batches steer without waiting for an earlier answer history read", async () => {
  const f = fixture({ backlog: true, items: [id, nextId] });
  await f.run(2);
  assert.deepEqual(
    f.calls.filter((x) => x === "read" || x === "send"),
    ["send", "send", "read"],
  );
  assert.deepEqual(f.sent, [id, nextId]);
  assert.equal(f.replies.at(-1).batch, nextId);
});
test("a truncated prefix cannot prove that the turn is dedicated", async () => {
  const f = fixture({
    frames: [
      {
        ...complete(imageView(id), message("SECRET", "final_answer")),
        nextItemCursor: "earlier",
      },
    ],
  });
  await f.run();
  assert.equal(f.replies.at(-1).skip, "no_answer");
  assert.ok(!JSON.stringify(f.replies).includes("SECRET"));
});

test("a dedicated Desktop session stays live until explicitly paused", async () => {
  const f = fixture({ items: [], paused: true });
  const result = await f.run(Infinity, true);
  assert.equal(result.state, "paused");
  assert.deepEqual(f.calls, ["listen", "wait", "close"]);
  assert.deepEqual(f.sent, []);
});

test("a cold receiver gets no reply bytes until it disables echo", async () => {
  const f = fixture({ slowInput: true });
  await f.run();
  assert.equal(f.calls.filter((c) => c === "ready").length, 1);
  assert.equal(f.replies[0].stage, "accepted");
  assert.equal(f.replies.at(-1).stage, "final");
});
