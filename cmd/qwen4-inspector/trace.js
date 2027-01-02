"use strict";

// Keep the source frame and markers native. Only the selected request's
// input size and generation settings change when switching steps.
function visionSummary(manifest, step) {
  if (step?.location && step.stage !== "locate")
    return [step.stage.toUpperCase(), step.location.result?.model].filter(Boolean).join(" · ");
  const runtime = manifest.tools ? manifest.tools[step?.stage] : manifest.runtime;
  if (!runtime) return "Vision —";
  const size = "Vision " + runtime.width + " × " + runtime.height;
  if (!manifest.tools) return size;
  return [
    step.stage.toUpperCase(),
    size,
    runtime.model,
    "effort " + (runtime.reasoningEffort || "服務預設"),
    "上限 " + runtime.maxOutputTokens + " tokens",
  ].join(" · ");
}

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

// Selectors are fixed by the renderer. Read the current block at click time
// so streaming text stays current and large payloads aren't duplicated.
function panelCopy(label = "複製", enabled = true, selector = "pre") {
  return `<button type="button" data-copy-panel="${selector}"${enabled ? "" : " disabled"}>${label}</button>`;
}

function thinkingPanel(s) {
  if (s.thinkingTrace === false) return "";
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
  return `<section class="thinking"><h3>Thinking · 思考 <small>${esc(label)}</small>${panelCopy("複製思考", !!x?.text)}</h3><pre>${esc(body)}</pre></section>`;
}

function stabilityImages(frames, episodeIndex, pending) {
  if (!Array.isArray(frames) || !frames.length) return "";
  const images = frames.map(({ sequence, sha256 }) => {
    const label = "#" + esc(sequence);
    if (pending || (!Number.isInteger(episodeIndex) && !/^(?:jr_\d{8}_[a-f0-9]{32}|legacy_[a-f0-9]{64})$/.test(episodeIndex)) || !/^[a-f0-9]{64}$/.test(sha256))
      return `<span>${label}</span>`;
    const src = `episode/${episodeIndex}/${sha256}`;
    return `<a href="${src}" target="_blank" rel="noopener"><img src="${src}" alt="">${label}</a>`;
  });
  return `<div class="stability-frames" aria-label="由舊到新的輸入畫面">${images.join("")}</div>`;
}

function attachInput(t, d) {
  const step = t?.steps[d.index];
  if (!t?.inProgress || t.id !== d.id || !step?.pending || step.stage !== d.stage)
    return;
  step.input = d.input;
  return step;
}

// The journal response belongs to a request, even if Turn validation fails.
function attachResponse(t, d) {
  const step = t?.steps[d.index];
  if (!t?.inProgress || t.id !== d.id || step?.stage !== d.stage || !step?.pending)
    return;
  applyResponse(step, d);
  return step;
}

function applyResponse(step, d) {
  step.response = d;
  step.pending = false;
  for (const key of ["generatedTokens", "elapsedMs", "truncated", "error"])
    if (d[key] != null) step[key] = d[key];
  step.responseRedacted = !!d.responseRedacted;
}

function inputViews(step) {
  const input = step.input;
  if (!input) return [["Prompt", step.prompt ?? "此紀錄未保存提示詞。"]];
  let image = 0;
  const compact = input.text.replace(/(?:<\|image_pad\|>)+/g, pads =>
    "[圖片 " + (++image) + " · " + pads.length / "<|image_pad|>".length + " tokens]");
  return [
    ["上下文", compact],
    ["Raw", input.text],
    ["Token IDs", JSON.stringify(input.ids)],
    ["參數", json({ imageKeys: input.imageKeys, pin: input.pin, limit: input.limit, sampling: input.sampling })],
  ];
}

function recordLocator(t, event, d) {
  if (!t?.inProgress || t.id !== d.id || ![0, 1].includes(d.index)) return;
  const entries = t.liveLocations ??= [];
  if (event === "locator.start") {
    if (d.index !== entries.length) return;
    t.liveOp = d.op;
    entries.push({ request: d.request, pending: true });
  } else if (entries[d.index]?.pending) {
    entries[d.index] = d.location;
  }
}

// Keep request indexes in t.steps unchanged for inference.input/response.
// A VLM endpoint wraps a model request, so display it only once.
function traceTurn(t) {
  const locations = t?.locations ?? t?.liveLocations;
  if (!locations?.length) return t;
  const models = t.steps.filter(s => s.stage === "locate");
  const steps = t.steps.filter(s => s.stage !== "locate");
  const counts = new Map();
  for (const [index, location] of locations.entries()) {
    const tool = location.request?.tool || "locator";
    // ACT supplied this point. Its coordinate conversion is not a worker call.
    if (tool === "point") continue;
    const model = tool === "locate-vlm" ? models.shift() : null;
    const n = (counts.get(tool) || 0) + 1;
    counts.set(tool, n);
    const endpoint = (t.op || t.liveOp) === "DRAG" ? (index ? "終點" : "起點") : "目標";
    steps.push({
      ...model,
      stage: model?.stage ?? tool,
      label: tool + " #" + n,
      endpoint, location, model,
      elapsedMs: location.elapsedMs ?? model?.elapsedMs,
      error: location.failure || model?.error,
      pending: !!location.pending,
    });
  }
  return { ...t, steps: steps.concat(models) };
}

function actPoints(t) {
  const drag = (t.op || t.liveOp) === "DRAG";
  return (t.locations ?? t.liveLocations ?? []).map(({request, point}, index) => {
    if (request?.tool !== "point" || !point) return "";
    const endpoint = drag ? (index ? "終點" : "起點") : "目標";
    return `<p class="act-point"><span>${endpoint} · point (${esc(request.x)}, ${esc(request.y)}) → (${esc(point.x)}, ${esc(point.y)}) px</span>${panelCopy("複製座標", true, "span")}</p>`;
  }).join("");
}

// A discard is recorded after the turn, independently of the model response.
// Show the turn outcome once, on the last visible step (including locators).
function discardReason(t, i) {
  if (!t.id || t.proof || i !== t.steps.length - 1) return "";
  return t.events?.find(e => e.event === "discard" && e.data?.proposal === t.id)
    ?.data.reason || "";
}

function locatorPanels(s, notice) {
  const { request, point, failure, result } = s.location;
  const title = esc(s.label.toUpperCase() + " · " + s.endpoint);
  const output = s.pending ? "定位中…" : json({ failure, point, result });
  return `<section class="reply"><h3>Result · 定位結果<small>${title}</small>
    ${panelCopy("複製結果", !s.pending)}</h3>
    ${notice}<div class="response-body"><pre>${esc(output)}</pre></div></section>
    <section class="prompt"><h3>Request · 工具參數<small>${title}</small>${panelCopy("複製參數")}</h3>
    <pre>${esc(json(request))}</pre></section>`;
}

function inferencePanels(t, i, episodeIndex) {
  const s = t.steps[i];
  if (!s) return "";
  const discard = discardReason(t, i);
  const notice = discard
    ? `<div class="runtime-error warn" role="status">Go Runtime · 本輪未派發${panelCopy("複製原因", true, "code")}<br><code>${esc(discard)}</code></div>`
    : "";
  if (s.location && !s.model) return locatorPanels(s, notice);
  const label = esc((s.label || s.stage).toUpperCase());
  const prompt = s.prompt ?? "此紀錄未保存該次提示詞。";
  const finalDecision = (s.stage === "decide" || s.stage === "act") && i === t.steps.length - 1;
  const rejection = finalDecision && discard === "LOCATE_INVALID_REQUEST"
    ? "（定位請求無效，未派發）"
    : finalDecision && (s.rejectedResponse || discard === "REALTIME_INVALID_DECISION")
      ? "（指令格式無效，未派發）" : "";
  const raw = s.response ? s.response.text :
    s.answer?.text || s.rejectedResponse || s.partial || s.verdict;
  const count = s.generatedTokens ?? s.answer?.generatedTokens;
  const missing = s.response
    ? (s.response.error || "模型未傳回可顯示的文字。")
    : s.pending
      ? "推理中，等待回應…"
      : t.inProgress && !s.answer
        ? "等待 Runner 寫入這一輪的回應。"
        : count
          ? `已生成 ${count} tokens，紀錄未保存回應原文。`
          : "紀錄未保存回應原文。";
  const response = s.responseRedacted
    ? "可能含 TEXT 輸入，已遮蔽回應原文。"
    : raw || missing;
  const grid =
    !raw &&
    t.grid &&
    s.stage === "decide" &&
    i === t.steps.findIndex((b) => b.stage === "decide")
      ? t.grid
      : null;
  const parsed = grid
    ? `<h4>已解析的 GRID 請求${panelCopy("複製 GRID", true, "h4 + pre")}</h4><pre>${esc(grid.Rows)} × ${esc(grid.Columns)}\n${esc(grid.Question)}</pre>`
    : "";
  return `<section class="reply" aria-labelledby="response-title">
 <h3 id="response-title">Response · 回應${rejection}${s.truncated ? "（截斷）" : ""}<small>${label}</small>
 ${panelCopy("複製回應", !!raw && !s.responseRedacted)}</h3>
 ${notice}<div class="response-body"><pre><span>${esc(response)}</span></pre>${parsed}</div>
 ${s.stage === "act" ? actPoints(t) : ""}</section>
 <section class="prompt" aria-labelledby="prompt-title">
 <h3 id="prompt-title">Prompt · 提示詞<small>${label}</small>
 ${panelCopy("複製提示詞", !!s.prompt)}<button data-input>${s.input ? "Raw · 上下文" : "查看上下文"}</button></h3>
 ${s.stage === "stability" ? stabilityImages(t.stabilityFrames, episodeIndex, s.pending) : ""}
 <pre>${esc(prompt)}</pre></section>
 <div class="panels">${s.location ? details("定位參數與結果 · " + s.endpoint, json(s.location), true) : ""}${thinkingPanel(s)}
 ${details("Inference metrics", json({ ...s, model: undefined, location: undefined, response: undefined, input: undefined, rejectedResponse: undefined, thinking: undefined, prompt: undefined, label: undefined }))}
 </div>`;
}

function observationGuidance(task) {
  return task.observePrompt ?? task.guide.split("\n", 1)[0].trim();
}

function guidePrompts(task, mode) {
  const keys = mode === "direct"
    ? ["stabilityPrompt", "actPrompt", "locatePrompt"]
    : ["stabilityPrompt", "observePrompt", "decidePrompt", "locatePrompt"];
  for (const key of Object.keys(task).sort())
    if (key.endsWith("Prompt") && !keys.includes(key) &&
        !(mode === "direct" && ["observePrompt", "decidePrompt"].includes(key)) &&
        !(mode === "staged" && key === "actPrompt")) keys.push(key);
  return keys.map(key => [key.slice(0, -6).toUpperCase(), task[key]]);
}

function guideComparison(task, mode) {
  return [
    ["Goal", task.goal], ["Guide", task.guide],
    ...guidePrompts(task, mode), ["Proof", task.condition],
  ].map(([label, text]) => "[" + label + "]\n" + (text ?? "")).join("\n");
}

function stepRow(t, s, i, selected) {
  const label = s.label || s.stage;
  const name =
    {
      stability: "穩定判斷",
      observe: s.prompt?.startsWith("Goal: ") || s.prompt?.startsWith("Suggest what can advance the goal now")
        ? "行動意圖"
        : "讀屏",
      read: "讀屏",
      decide: "決策",
      act: "直接行動",
      locate: "定位",
      proof: "終驗",
      zoom: "放大檢視",
      inspect: "檢查",
    }[s.stage] || "推理";
  const point = s.location?.point;
  const discarded = discardReason(t, i);
  const description = s.location
    ? s.endpoint + " · " + (s.pending ? "定位中" : s.error ||
      (point ? "(" + point.x + ", " + point.y + ")" : "未記錄座標"))
    : s.pending
    ? "推理中"
    : s.truncated
      ? "截斷"
      : s.error || name;
  const icon = s.location ? "⌖" :
    { stability: "◷", observe: "▧", read: "▧", decide: "◇", act: "◇", locate: "⌖", proof: "✓", zoom: "⌕" }[s.stage] ||
    "·";
  return `<button class="step ${discarded || s.truncated || s.error ? "warn" : ""} ${selected ? "active" : ""}" aria-current="${selected}" data-stage="${i}" aria-controls="step-panels">
 <i>${icon}</i><span><b>${esc(label.toUpperCase())}</b><small>${esc(description)}${discarded ? " · 未派發" : ""}</small></span>
 <span><small>Tokens</small>${esc(s.generatedTokens ?? s.answer?.generatedTokens ?? "—")}${s.limit ? " / " + esc(s.limit) : ""}</span>
 <span><small>Time</small>${fmt(s.elapsedMs)}</span></button>`;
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
      stabilityFrames: d.stabilityFrames,
      source: d.source,
      steps: [],
      events: [],
      at: row.elapsedMs,
      startedAtMs: row.elapsedMs,
      counts: new Map(),
    };
    turns.push(t);
  }
  const last = t.steps.at(-1);
  if (last) {
    if (d.previous?.stage === last.stage) Object.assign(last, d.previous);
    if (last.response) applyResponse(last, last.response);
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
    complete.startedAtMs = prev.startedAtMs;
    // A journal write or frame error can end a request before its budget.
    for (const prior of prev.steps.slice(complete.steps.length)) {
      if (!prior.response && !prior.prompt && !prior.input) break;
      complete.steps.push(prior);
    }
    complete.steps.forEach((step, i) => {
      const prior = prev.steps[i];
      if (prior?.stage !== step.stage) return;
      if (prior.prompt != null) step.prompt = prior.prompt;
      if (prior.thinkingTrace === false) step.thinkingTrace = false;
      if (prior.response) applyResponse(step, prior.response);
      if (prior.input) step.input = prior.input;
      if (prior.thinking) step.thinking = prior.thinking;
    });
    complete.events = prev.events;
    turns[turns.length - 1] = complete;
  } else turns.push(complete);
}

// Staged turns record native points after Locate. Historical AT turns
// may carry only the normalized pair (realtime.nativeAxis).
function pointerTargets(turn, width, height) {
  if (!["DRAG", "CLICK", "RIGHT", "MOVE"].includes(turn.op)) return [];
  const endpoints = [[turn.target, turn.point]];
  if (turn.op === "DRAG") endpoints.push([turn.destination, turn.to]);
  // A locator selection and its optional VLM call can share one endpoint.
  const locations = turn.locations?.map((entry) => ({
    answer: entry.point, error: entry.failure,
  })) ?? turn.steps?.filter((s) => s.stage === "locate") ?? [];
  if (
    (turn.locations || locations.length) &&
    (locations.length !== endpoints.length ||
      locations.some((s) => !s.answer || s.error || s.truncated) ||
      turn.events?.some((e) => e.event === "discard"))
  )
    return [];
  const points = [];
  for (const [target, recorded] of endpoints) {
    let point = recorded;
    if (!locations.length && /^AT /i.test(target)) {
      const pair = target
        .slice(3)
        .trim()
        .replace(/^\[(.*)\]$|^\((.*)\)$/, "$1$2")
        .trim();
      const match = /^(\d{1,3})[ \t]*[,，][ \t]*(\d{1,3})$/.exec(pair);
      if (!match) return [];
      const axis = (v, size) => Math.floor(((size - 1) * v + 499) / 999);
      const x = axis(+match[1], width),
        y = axis(+match[2], height);
      if (!point) point = { x, y };
    } else if (!locations.length) return [];
    if (
      !point ||
      !Number.isInteger(point.x) ||
      !Number.isInteger(point.y) ||
      point.x < 0 ||
      point.y < 0 ||
      point.x >= width ||
      point.y >= height
    )
      return [];
    points.push(point);
  }
  return points;
}

// Match object-fit: contain, including letterboxing in fullscreen.
function drawTargets(points, width, height, w, h) {
  const scale = Math.min(w / width, h / height);
  const xy = points.map((p) => [
    (w - width * scale) / 2 + (p.x + 0.5) * scale,
    (h - height * scale) / 2 + (p.y + 0.5) * scale,
  ]);
  let arrow = "";
  if (xy.length === 2) {
    const [[x, y], [a, b]] = xy;
    const length = Math.hypot(a - x, b - y);
    const angle = (Math.atan2(b - y, a - x) * 180) / Math.PI;
    if (length > 26)
      arrow = `<g transform="translate(${x} ${y}) rotate(${angle})" stroke="white">
      <path d="M10 0 H${length - 10}" stroke-dasharray="5 4"/>
      <path d="M-6 -5 L1 0 L-6 5" transform="translate(${length / 2} 0)"/></g>`;
  }
  const labels = [];
  return (
    arrow +
    xy
      .map(([x, y], i) => {
        const shape =
          i === 0 ? '<circle r="9"/>' : '<path d="M0 -12L12 0L0 12L-12 0Z"/>';
        let label = "";
        if (xy.length === 2) {
          const [a, b] = xy[1 - i];
          const dx = x < a ? -1 : 1,
            dy = y < b ? -1 : 1;
          // Put labels away from the drag path and keep them inside the viewport.
          const offsets = [
            [0, 32 * dy],
            [44 * dx, 0],
            [0, -32 * dy],
            [-44 * dx, 0],
            [44 * dx, 32 * dy],
            [-44 * dx, 32 * dy],
            [44 * dx, -32 * dy],
            [-44 * dx, -32 * dy],
          ];
          const choices = offsets.map(([u, v]) => [
            Math.max(25, Math.min(w - 25, x + u)),
            Math.max(15, Math.min(h - 15, y + v)),
          ]);
          const [cx, cy] =
            choices.find(
              ([u, v]) =>
                xy.every(
                  ([px, py]) =>
                    Math.abs(px - u) >= 40 || Math.abs(py - v) >= 29,
                ) &&
                labels.every(
                  ([px, py]) =>
                    Math.abs(px - u) >= 48 || Math.abs(py - v) >= 28,
                ),
            ) || choices[0];
          labels.push([cx, cy]);
          label = `<g class="aim-label" transform="translate(${cx - x} ${cy - y})">
        <rect x="-22" y="-12" width="44" height="24" rx="5"/>
        <text text-anchor="middle" y="5">${i ? "終點" : "起點"}</text></g>`;
        }
        return `<g class="aim" transform="translate(${x} ${y})" stroke="currentColor">
    ${shape}<path d="M-15 0H-4 M4 0H15 M0 -15V-4 M0 4V15"/>
    <circle r="1.5" fill="currentColor" stroke="none"/>${label}
  </g>`;
      })
      .join("")
  );
}

// Detector bounds are full-frame pixel edges. Only the recorded point is
// authoritative for the endpoint, even when several boxes overlap.
function objectOverlay(step, width, height) {
  if (step?.stage !== "locate-object" || !step.location) return null;
  const { request, result, point, failure, pending } = step.location;
  function boxes(list) {
    if (!Array.isArray(list)) return [];
    return list.filter(box => {
      const b = box?.bounds;
      return Array.isArray(b) && b.length === 4 && b.every(Number.isFinite) &&
        b[0] >= 0 && b[0] < b[2] && b[2] <= width &&
        b[1] >= 0 && b[1] < b[3] && b[3] <= height &&
        Number.isFinite(box.score) && box.score >= 0 && box.score <= 1;
    });
  }
  const containers = boxes(result?.containers), objects = boxes(result?.boxes);
  // New journals record the Go selection. Only legacy requests used score alone.
  const selected = result?.selectedContainer;
  const best = Number.isInteger(selected) ? result.containers?.[selected] :
    request.position ? null : containers.reduce((top, box) =>
      box.score > (top?.score ?? 0.30) ? box : top, null);
  const points = !failure && !pending && Number.isInteger(point?.x) &&
    Number.isInteger(point?.y) && point.x >= 0 && point.x < width &&
    point.y >= 0 && point.y < height ? [point] : [];
  const legend = [step.endpoint];
  if (request.container) legend.push(
    '<span class="container-key">容器 ' + esc([request.container, request.position].filter(Boolean).join(" · ")) + '</span>' +
    (result ? ' × ' + containers.length + (best ? '（實線為選中容器）' : '') : ''));
  legend.push('<span class="object-key">物件 ' + esc(request.object) + '</span>' +
    (result ? ' × ' + objects.length : ''));
  if (points.length) legend.push('準心 (' + point.x + ', ' + point.y + ')');
  if (pending) legend.push('定位中…');
  if (failure) legend.push(esc(failure));
  return {
    key: legend.join(' · '),
    draw(w, h) {
      const scale = Math.min(w / width, h / height);
      function rect(box, object) {
        const [l, t, r, b] = box.bounds;
        const x = (w - width * scale) / 2 + l * scale;
        const y = (h - height * scale) / 2 + t * scale;
        const kind = object ? "object-box" : box === best ? "container-best" : "container-box";
        const label = object ? "" :
          `<text class="box-score" x="${Math.max(0, Math.min(x + 3, w - 50))}" y="${Math.min(h - 3, y + 14)}">${(box.score * 100).toFixed(1)}%</text>`;
        return `<rect class="${kind}" x="${x}" y="${y}" width="${(r-l)*scale}" height="${(b-t)*scale}"/>` + label;
      }
      return containers.map(box => rect(box, false)).join("") +
        objects.map(box => rect(box, true)).join("") +
        drawTargets(points, width, height, w, h);
    },
  };
}
