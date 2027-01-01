"use strict";

// The runner appends a budget for every attempt, but only a validated
// answer creates a branch. A failed final request has no paired branch.
function inferenceSteps(turn) {
  const branches = turn.branches ?? [];
  const requests = turn.tokenBudgets?.length ? turn.tokenBudgets : branches;
  const counts = new Map(),
    seen = new Map();
  for (const { stage } of requests)
    counts.set(stage, (counts.get(stage) || 0) + 1);
  return requests.map((request, i) => {
    const { stage } = request;
    const occurrence = (seen.get(stage) || 0) + 1;
    seen.set(stage, occurrence);
    const branch = branches[i];
    const matched =
      branch?.stage === stage && !request.error && !request.truncated;
    return {
      ...(matched ? branch : {}),
      ...request,
      label: counts.get(stage) > 1 ? stage + " #" + occurrence : stage,
    };
  });
}

function appendThinking(t, d) {
  if (!t?.inProgress || t.id !== d.id) return;
  const step = t.steps[d.index];
  if (!step?.pending || step.stage !== d.stage) return;
  const prev = step.thinking;
  if (prev && (prev.state !== "streaming" || d.tokens < prev.tokens)) return;
  step.thinking = {
    text: (prev?.text || "") + (d.text || ""),
    state: d.state,
    tokens: d.tokens,
  };
  return step;
}

function thinkingLabel(x) {
  return x
    ? { streaming: "生成中", complete: "完成", incomplete: "未完成" }[x.state] +
        " · " +
        x.tokens +
        " tokens"
    : "";
}

function thinkingPanel(s) {
  const x = s.thinking;
  const label = thinkingLabel(x);
  const body =
    x?.text ||
    (x
      ? "無思考文字"
      : s.pending
        ? s.thinkingTrace
          ? "等待 Thinking…"
          : "此版 Runner 未記錄 Thinking，請從新版 Runner 啟動的新任務查看。"
        : "此紀錄未保存 Thinking 原文。");
  return `<section class="thinking"><h3>Thinking · 思考 <small>${esc(label)}</small></h3><pre>${esc(body)}</pre></section>`;
}

function responsePanel(t, s, i) {
  const raw = s.answer?.text || s.partial || s.verdict;
  const count = s.generatedTokens ?? s.answer?.generatedTokens;
  const missing = s.pending
    ? "推理中，等待回應…"
    : t.inProgress && !s.answer
      ? "等待 Runner 寫入這一輪的回應。"
      : count
        ? `已生成 ${count} tokens，紀錄未保存回應原文。`
        : "紀錄未保存回應原文。";
  const grid =
    !raw &&
    t.grid &&
    s.stage === "decide" &&
    i === t.steps.findIndex((b) => b.stage === "decide")
      ? t.grid
      : null;
  const parsed = grid
    ? `<h4>已解析的 GRID 請求</h4><pre>${esc(grid.Rows)} × ${esc(grid.Columns)}\n${esc(grid.Question)}</pre>`
    : "";
  return `<section class="reply"><h3>Response · 回應${s.truncated ? "（截斷）" : ""}</h3><pre>${esc(raw || missing)}</pre>${parsed}</section>`;
}

function stepRow(t, s, i, open) {
  const label = s.label || s.stage;
  const name =
    {
      read: "讀屏",
      decide: "決策",
      locate: "定位",
      proof: "終驗",
      zoom: "放大檢視",
      inspect: "檢查",
    }[s.stage] || "推理";
  const description = s.pending
    ? "推理中"
    : s.truncated
      ? "截斷"
      : s.error || name;
  const icon =
    { read: "▧", decide: "◇", locate: "⌖", proof: "✓", zoom: "⌕" }[s.stage] ||
    "·";
  const button = `<button class="step ${s.truncated ? "warn" : ""} ${open ? "active" : ""}" data-stage="${i}" aria-expanded="${open}" aria-controls="panels-${i}">
 <i>${icon}</i><span><b>${esc(label.toUpperCase())}</b><small>${esc(description)}</small></span>
 <span><small>Tokens</small>${esc(s.generatedTokens ?? s.answer?.generatedTokens ?? "—")}${s.limit ? " / " + esc(s.limit) : ""}</span>
 <span><small>Time</small>${fmt(s.elapsedMs)}</span><b aria-hidden="true">${open ? "▴" : "▾"}</b></button>`;
  if (!open) return button + `<div hidden id="panels-${i}"></div>`;
  return (
    button +
    `<div class="panels" id="panels-${i}">
 ${thinkingPanel(s)}
 <section class="prompt"><h3>Prompt · 提示詞</h3><pre>${esc(s.prompt ?? "此紀錄未保存該次提示詞。")}</pre></section>
 ${responsePanel(t, s, i)}
 ${details("Inference metrics", json({ ...s, thinking: undefined, prompt: undefined, label: undefined }))}
 </div>`
  );
}

// Legacy runners emitted only start records while a turn was open.
// Preserve every request; never infer response text from the next prompt.
function beginInference(turns, row) {
  const d = row.data;
  let t = turns.at(-1);
  if (!t?.inProgress || t.id !== d.id) {
    t = {
      id: d.id,
      inProgress: true,
      frame: d.frame,
      source: d.source,
      steps: [],
      events: [],
      at: row.elapsedMs,
      counts: new Map(),
    };
    turns.push(t);
  }
  const last = t.steps.at(-1);
  if (last) {
    if (d.previous?.stage === last.stage) Object.assign(last, d.previous);
    last.pending = false;
  }
  const n = (t.counts.get(d.stage) || 0) + 1;
  t.counts.set(d.stage, n);
  const step = {
    stage: d.stage,
    label: d.stage + " #" + n,
    region: d.region,
    prompt: d.prompt,
    limit: d.limit,
    thinkingTrace: d.thinkingTrace,
    pending: true,
  };
  t.steps.push(step);
  return step;
}

function finishInference(turns, row) {
  const d = row.data,
    t = d.turn,
    prev = turns.at(-1);
  const complete = {
    ...t,
    steps: inferenceSteps(t),
    source: d.source,
    at: row.elapsedMs,
    events: [],
  };
  if (prev?.inProgress && prev.id === t.id) {
    complete.steps.forEach((step, i) => {
      const prior = prev.steps[i];
      if (prior?.stage === step.stage && prior.thinking)
        step.thinking = prior.thinking;
    });
    complete.events = prev.events;
    turns[turns.length - 1] = complete;
  } else turns.push(complete);
}
