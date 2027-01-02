"use strict";
const $ = (s) => document.querySelector(s);
const esc = (s) =>
  String(s ?? "").replace(/[&<>"']/g, (c) => "&#" + c.charCodeAt(0) + ";");
const fmt = (x) => (typeof x === "number" ? (x / 1000).toFixed(2) + " s" : "—");
const json = (x) => JSON.stringify(x, null, 2);
const num = (i) => String(i + 1).padStart(2, "0");
const details = (title, text, open = false) =>
  `<details ${open ? "open" : ""}><summary>${title}${panelCopy("複製", !!text)}</summary><pre>${esc(text)}</pre></details>`;
const card = (title, text) =>
  `<article><h3 class="heading">${title}${panelCopy("複製", !!text)}</h3><pre>${esc(text)}</pre></article>`;
let latest = "",
  active = 0,
  discoveryError = false;
let revision,
  journalClosed,
  catalog = [],
  episode,
  catalogCount,
  stream,
  events,
  turns = [],
  result,
  pending,
  proofPrompt,
  proofTrace,
  selected,
  stage,
  follow,
  play,
  raf,
  page = "Live",
  compare,
  guideChoice;
function stop() {
  clearInterval(play);
  play = null;
}
let streamNotice = "";
function notice(text = streamNotice) {
  streamNotice = text;
  const message = text || (discoveryError ? "無法確認 Runner 狀態" : "");
  const node = $("#notice");
  if (node.textContent !== message) node.textContent = message;
}
function schedule() {
  if (raf) return;
  raf = requestAnimationFrame(() => {
    raf = null;
    render();
  });
}
function openEpisode(item) {
  stop();
  stream?.close();
  guideChoice = null;
  episode = item;
  journalClosed = false;
  events = [];
  turns = [];
  result = pending = proofPrompt = proofTrace = null;
  selected = stage = 0;
  follow = true;
  compare = null;
  notice("");
  updateSelector();
  if (page === "Guide") compareParent();
  connectStream(0);
  schedule();
}
function connectStream(received) {
  // The journal is append-only. Each connection replays from the first row,
  // including input and thinking events that are absent from the events array.
  let position = 0;
  stream = new EventSource("episode/" + episode.key + "/events");
  stream.onopen = (e) => {
    if (e.target === stream) notice("");
  };
  stream.onmessage = (e) => {
    if (e.target !== stream) return;
    if (++position <= received) return;
    received = position;
    const row = JSON.parse(e.data),
      d = row.data;
    if (page === "Guide" && ["inference.start", "inference.input", "turn", "verification", "verification.prompt"].includes(row.event))
      scheduleGuideRequests();
    if (row.event === "inference.response") {
      const step = attachResponse(turns.at(-1), d);
      if (step && step === pending) pending = null;
      if (step && page !== "Guide" && (page === "Performance" || turns[selected]?.steps.includes(step)))
        schedule();
      return;
    }
    if (row.event === "inference.input") {
      if (d.stage === "proof") {
        proofTrace = { ...proofTrace, id: d.id, input: d.input, steps: proofTrace?.steps ?? [] };
      } else {
        const step = attachInput(turns.at(-1), d);
        if (step && selected === turns.length - 1 && page !== "Guide") {
          const button = $("[data-input]");
          const shown = traceTurn(turns[selected]).steps[stage];
          if (button && (shown?.model ?? shown) === step) button.textContent = "Raw · 上下文";
        }
      }
      return;
    }
    if (row.event === "inference.thinking") {
      const proof = d.stage === "proof";
      if (proof && proofTrace?.id !== d.id) {
        proofTrace = {
          id: d.id,
          inProgress: true,
          steps: [{ stage: "proof", pending: true }],
        };
      }
      const step = appendThinking(proof ? proofTrace : turns.at(-1), d);
      if (!step || (page !== "Live" && page !== "Replay")) return;
      const t = turns[selected];
      const shown = traceTurn(t)?.steps[stage];
      if (proof ? t?.id !== d.id : (shown?.model ?? shown) !== step)
        return;
      const panel = $(proof ? ".proof-thinking" : "#step-panels");
      if (raf || !panel?.querySelector(".thinking")) return schedule();
      const box = panel.querySelector(".thinking pre");
      const tail = box.scrollHeight - box.scrollTop - box.clientHeight < 8;
      panel.querySelector(".thinking [data-copy-panel]").disabled = !step.thinking.text;
      box.textContent = step.thinking.text || "無思考文字";
      panel.querySelector(".thinking small").textContent = thinkingLabel(
        step.thinking,
      );
      if (tail) box.scrollTop = box.scrollHeight;
      return;
    }
    events.push(row);
    const locatorEvent = row.event === "locator.start" || row.event === "locator.result";
    if (locatorEvent) {
      recordLocator(turns.at(-1), row.event, d);
    } else if (row.event === "inference.start") {
      pending = beginInference(turns, row);
    } else if (row.event === "turn") {
      pending = null;
      finishInference(turns, row);
    } else if (row.event === "verification.prompt") {
      proofPrompt = d;
    } else if (row.event === "verification") {
      turns.push({
        proof: true,
        id: proofPrompt?.id ?? turns.at(-1)?.id,
        frame: d.frame.evidence,
        source: d.frame.evidence,
        op: "Proof",
        at: row.elapsedMs,
        steps: [
          {
            ...d,
            ...proofPrompt,
            stage: "proof",
            input: proofTrace?.id === proofPrompt?.id ? proofTrace?.input : undefined,
            thinking:
              proofTrace?.id === proofPrompt?.id
                ? proofTrace?.steps[0].thinking
                : undefined,
          },
        ],
        events: [row],
      });
      proofTrace = null;
    } else if (row.event !== "inference.start" && turns.length)
      turns.at(-1).events.push(row);
    if (follow) {
      selected = Math.max(0, turns.length - 1);
      stage = Math.max(0, (turns.length ? traceTurn(turns.at(-1)).steps.length : 1) - 1);
    }
    if (
      ((page === "Live" || page === "Replay") &&
        row.event === "discard" && d.proposal === turns[selected]?.id) ||
      (locatorEvent && turns[selected]?.id === d.id && (page === "Live" || page === "Replay")) ||
      (page === "Live" && follow) ||
      (page === "Replay" &&
        (follow ||
          (row.event === "turn" && d.turn.id === turns[selected]?.id) ||
          (row.event === "submission" &&
            d.call?.callId === turns[selected]?.id))) ||
      page === "Performance"
    )
      schedule();
    else {
      status();
      if (page === "Live" && !follow) {
        const note = $("#live span");
        if (note) note.textContent = "已暫停跟隨 · 點 Live 回到最新";
        if (row.event === "turn" && d.turn.id === turns[selected]?.id)
          schedule();
      }
    }
  };
  stream.addEventListener("assessment", (e) => {
    if (e.target !== stream) return;
    result = JSON.parse(e.data);
    stream.close();
    schedule();
  });
  stream.addEventListener("closed", (e) => {
    if (e.target !== stream) return;
    stream.close();
    journalClosed = true;
    schedule();
  });
  stream.addEventListener("broken", (e) => {
    if (e.target !== stream) return;
    stream.close();
    notice("紀錄格式異常，已停止讀取。");
  });
  stream.onerror = (e) => {
    if (e.target !== stream) return;
    stream.close();
    if (episode.missing) return notice("紀錄來源已移除，保留已載入內容。");
    notice("事件串流中斷，正在重新連線…");
    setTimeout(() => {
      if (e.target === stream && episode && !episode.missing)
        connectStream(received);
    }, 1500);
  };
}
function status() {
  const m = episode.manifest,
    last = events.at(-1);
  const metrics = [
    ["Turns", turns.filter((t) => !t.proof).length],
    [
      "Inputs",
      result?.inputs ?? events.filter((e) => e.event === "submission").length,
    ],
    ["Elapsed", fmt(result?.elapsedMs ?? last?.elapsedMs)],
    ["Runner", result?.end ?? (journalClosed ? "已關閉，無終局" : "未見終局")],
    ["截斷", result?.tokenBudget?.truncations ?? "—"],
    ["Proof", result?.proof?.verdict ?? "—"],
  ];
  $("#stats").innerHTML =
    `<div class="identity"><h1>${esc(episode.name)}</h1>${episode.journal ? "<small>" + esc(episode.journal.producer) + "</small>" : ""}${copyButton(reference(m), episode.journal?.taskId ? "複製本輪 ID" : "複製任務 ID")}</div>` +
    metrics
      .map(([k, v]) => `<div><small>${k}</small>${esc(v)}</div>`)
      .join("") +
    `<div><small>Guide SHA-256</small><button id="digest" class="${episode.verified ? "mint" : "warn"}">${episode.incomplete ? "未保存" : esc(m.guideSha256?.slice(0, 10)) + (episode.verified ? " ✓" : " ⚠")}</button></div>`;
  $("#digest").onclick = () => changePage("Guide");
}
function changePage(p) {
  stop();
  selection++;
  page = p;
  if (p === "Guide") {
    guideChoice = null;
    if (!compare) compareParent();
  }
  if (page === "Live") {
    if (latest && latest !== episode?.key) {
      selectEpisode(latest, "Live");
      return;
    }
    follow = true;
    selected = Math.max(0, turns.length - 1);
    stage = Math.max(0, (turns.length ? traceTurn(turns.at(-1)).steps.length : 1) - 1);
  }
  render();
}
function choose(i) {
  page = "Replay";
  stop();
  follow = false;
  selected = Math.max(0, Math.min(i, turns.length - 1));
  const count = traceTurn(turns[selected])?.steps.length ?? 0;
  stage = Math.max(0, count - 1);
  render();
}
function trace(t) {
  const b = t.steps[stage];
  const rows = t.steps.map((s, i) => stepRow(t, s, i, stage === i));
  if (page === "Live") rows.reverse();
  return `<section class="trace"><div class="bar"><h2>Inference Trace</h2>${copyButton(reference(episode.manifest, t, b?.label ?? b?.stage), "複製此步 ID")}<div class="row"><small>${t.proof ? "Proof" : "Turn " + num(selected)}</small><button id="prev" ${selected ? "" : "disabled"}>‹</button><button id="next" ${selected + 1 < turns.length ? "" : "disabled"}>›</button></div></div>
 ${t.inProgress ? `<div class="meta mint">第 ${t.steps.length} 步 · ${esc(t.steps.at(-1)?.label.toUpperCase())}</div>` : ""}
 ${proofTrace?.id === t.id && proofTrace ? `<div class="panels proof-thinking">${thinkingPanel(proofTrace.steps[0])}</div>` : ""}
 <div class="steps">${rows.join("")}</div>
 ${proofPrompt && !turns.at(-1)?.proof && t === turns.at(-1) ? details("Proof prompt", proofPrompt.prompt) : ""}
 </section>
 <div id="step-panels">${inferencePanels(t, stage, episode.key)}</div>
 <section class="trace-details">${details("Action & events · " + t.events.length, json({ proposal: t.op, target: t.target, point: t.point, to: t.to, events: t.events }))}
 ${details("Frame · 來源", json(t.source))}
 ${result ? details("Assessment", json(result)) : ""}</section>`;
}
function pendingButton() {
  return copyButton(
    reference(episode.manifest, pending, pending.stage),
    "複製目前請求 ID",
  );
}
function timingPanel(title, screen, interval) {
  return `<div class="timings"><small>${title}</small><div>Screen-to-Action<b>${fmt(screen)}</b></div><div>Action-to-Action<b>${fmt(interval)}</b></div></div>`;
}
function replay() {
  const t = traceTurn(turns[selected]),
    m = episode.manifest;
  const activeTool = t?.steps.at(-1);
  const msg = activeTool?.location && activeTool.pending && !journalClosed && !result
    ? esc(activeTool.label.toUpperCase()) + " · 定位中"
    : pending && !result
      ? esc(pending.stage.toUpperCase()) + " · 等待結果"
      : result
        ? esc(result.error || result.end)
        : journalClosed ? "Journal 已關閉，未寫入終局報告" : "等待新紀錄";
  if (!t)
    return (
      `<article>${msg}</article>` +
      (pending
        ? pendingButton() + details("Prompt", pending.prompt, true)
        : "") +
      details("Events", json(events))
    );
  const frame = t.source && (t.proof || t.frame.sha256)
    ? `<img class="current-frame" hidden alt="" data-src="episode/${episode.key}/${t.proof ? "proof" : esc(t.frame.sha256)}">`
    : "";
  const actions = actionTimings(events);
  const action =
    page === "Live"
      ? actions.at(-1)
      : !t.proof && actions.find((a) => a.id === t.id);
  const timing = action
    ? timingPanel(
        (page === "Live" ? "最近派發" : "此輪派發") +
          " · Turn " +
          num(action.number - 1) +
          " · " +
          esc(action.op),
        action.screen,
        action.interval,
      )
    : "";
  const outcome = t.events.find((e) =>
    ["discard", "receipt", "veto"].includes(e.event),
  );
  const summary = outcome
    ? [outcome.event, outcome.data.state || outcome.data.reason]
        .filter(Boolean)
        .join(" · ")
    : "";
  return `<section class="timeline"><div class="bar"><h2>Timeline　<small>${turns.length} frames</small></h2><div class="row"><small>${msg}</small><button id="follow" class="${follow ? "active" : ""}">${follow ? "● 跟隨最新" : "回到最新"}</button></div></div>
 <div class="rail">${turns.map((v, i) => `<button data-turn="${i}" class="${v.steps.some((s) => s.truncated) || v.events.some((e) => ["veto", "discard"].includes(e.event)) ? "warn" : ""} ${i === selected ? "active" : ""}"><b>${v.proof ? "Proof" : num(i)}</b><span>${esc(v.steps.some((s) => s.truncated) ? "截斷" : v.proof ? v.steps[0].verdict : v.inProgress ? "推理中" : v.op || "未派發")}</span><small>${fmt(v.at)}</small></button>`).join("")}</div></section>
 <div class="grid"><section><div class="screen"><span class="muted" id="missing">${frame ? "" : "等待 Runner 寫入第 " + esc(t.frame.sequence) + " 幀"}</span>${frame}<svg class="targets" aria-hidden="true"></svg></div>
 <div class="controls"><button id="play">${play ? "Ⅱ" : "▶"}</button><small>${fmt(t.at)}</small><input aria-label="Turn" id="seek" type="range" min="0" max="${turns.length - 1}" value="${selected}"><button id="full">⛶</button></div>
 <div class="target-key" hidden></div>
 ${timing}<div class="meta">Frame ${esc(t.frame.sequence)}　·　${esc(t.source?.width ?? "—")} × ${esc(t.source?.height ?? "—")}　→　<span id="vision-summary">${esc(visionSummary(m, t.steps[stage]))}</span>　·　${esc(t.source?.foregroundExecutable)}</div><div class="meta mint">${esc(summary)}</div></section>
 <div class="inference">${trace(t)}</div></div>

 ${details("Episode events · " + events.length, json(events.map((e) => [e.sequence, e.at, e.event])))}`;
}
let targetObserver, frameRetry;
function wire(prior) {
  if (!$("#prev")) return;
  $("#prev").onclick = () => choose(selected - 1);
  $("#next").onclick = () => choose(selected + 1);
  $("#follow").onclick = () => {
    if (page === "Live" && !follow) return changePage("Live");
    if (follow) choose(selected);
    else {
      choose(turns.length - 1);
      follow = true;
      render();
    }
  };
  $("#full").onclick = () => $(".screen").requestFullscreen();
  $("#seek").onchange = (e) => choose(+e.target.value);
  $("#play").onclick = () => {
    page = "Replay";
    if (play) {
      stop();
      render();
      return;
    }
    follow = false;
    if (selected === turns.length - 1) choose(0);
    play = setInterval(() => {
      if (selected + 1 >= turns.length) {
        stop();
      } else {
        selected++;
        stage = Math.max(0, traceTurn(turns[selected]).steps.length - 1);
      }
      render();
    }, 1700);
    render();
  };
  const rail = $(".rail"),
    active = $(".rail .active");
  rail.scrollLeft = active.offsetLeft - rail.clientWidth / 2;
  wireFrame(prior);
}

function previousFrame() {
  const t = turns[selected], prev = turns[selected - 1];
  if (!t?.inProgress || result || journalClosed || t.proof || !prev?.frame?.sha256 ||
      prev.proof || prev.inProgress || !prev.source) return null;
  return "episode/" + episode.key + "/" + prev.frame.sha256;
}

function wireFrame(prior) {
  const screen = $(".screen"), img = $(".current-frame"), missing = $("#missing");
  const t = turns[selected];
  const preview = previousFrame();
  let old, veil;
  function fit(image) {
    screen.style.aspectRatio = image.naturalWidth + "/" + image.naturalHeight;
  }
  if (preview && !img?.naturalWidth && preview !== img?.dataset.src) {
    old = prior?.dataset.src === preview && prior.naturalWidth ? prior : new Image();
    old.className = "previous-frame";
    old.dataset.src = preview;
    old.alt = "";
    old.hidden = true;
    veil = document.createElement("div");
    veil.className = "frame-overlay";
    veil.innerHTML = '<b role="status">上一幀</b>';
    veil.hidden = true;
    screen.append(old, veil);
    old.onload = () => {
      if (!screen.contains(old) || img?.naturalWidth) return;
      fit(old);
      missing.hidden = true;
      old.hidden = veil.hidden = false;
    };
    old.onerror = () => {
      old.hidden = veil.hidden = true;
      missing.hidden = false;
    };
    if (old === prior) old.onload();
    else old.src = preview;
  }
  if (!img) return;
  img.onerror = () => {
    if (img !== $(".current-frame")) return;
    img.hidden = true;
    const waiting = t.inProgress && !journalClosed && !result;
    missing.textContent = waiting ? "等待 Runner 寫入此幀影像…" : "找不到此幀影像";
    if (waiting) frameRetry = setTimeout(() => {
      if (img === $(".current-frame") && turns[selected] === t && !journalClosed && !result)
        img.src = img.dataset.src;
    }, 2000);
  };
  img.onload = () => {
    if (img !== $(".current-frame")) return;
    old?.remove();
    veil?.remove();
    missing.hidden = true;
    img.hidden = false;
    fit(img);
    updateTargets();
  };
  if (!img.hasAttribute("src")) img.src = img.dataset.src;
  else if (img.complete) {
    if (img.naturalWidth) img.onload();
    else img.onerror();
  }
}
function updateTargets() {
  const img = $(".current-frame");
  if (!img || img.hidden || !img.naturalWidth) return;
  targetObserver?.disconnect();
  const t = turns[selected];
  const overlay = $(".targets"), key = $(".target-key");
  overlay.innerHTML = "";
  key.hidden = true;
  const object = objectOverlay(traceTurn(t).steps?.[stage], img.naturalWidth, img.naturalHeight);
  const points = object ? [] : pointerTargets(t, img.naturalWidth, img.naturalHeight);
  if (!object && !points.length) return;
  key.hidden = false;
  key.innerHTML = object ? object.key :
      esc(t.op) +
      " · 提案 " +
      points
        .map(
          ({ x, y }, i) =>
            `<b>${points.length === 1 ? "目標" : i ? "終點" : "起點"} (${x}, ${y})</b>`,
        )
        .join(" → ") +
      " px";
  targetObserver = new ResizeObserver(([entry]) => {
    const { width, height } = entry.contentRect;
    overlay.innerHTML = object ? object.draw(width, height) :
      drawTargets(points, img.naturalWidth, img.naturalHeight, width, height);
  });
  targetObserver.observe($(".screen"));
}

// Compare complete lines without treating guide text as markup.
function diff(left, right) {
  const a = left.split("\n"),
    b = right.split("\n");
  if (a.length * b.length > 250000) return esc(left) + "\n────\n" + esc(right);
  const l = a.map(() => new Uint32Array(b.length + 1));
  l.push(new Uint32Array(b.length + 1));
  for (let i = a.length - 1; i >= 0; i--)
    for (let j = b.length - 1; j >= 0; j--)
      l[i][j] =
        a[i] === b[j]
          ? 1 + l[i + 1][j + 1]
          : Math.max(l[i + 1][j], l[i][j + 1]);
  let i = 0,
    j = 0,
    out = "";
  while (i < a.length || j < b.length) {
    if (i < a.length && a[i] === b[j]) {
      out += esc(a[i++]) + "\n";
      j++;
    } else if (j === b.length || (i < a.length && l[i + 1][j] >= l[i][j + 1]))
      out += "<del>− " + esc(a[i++]) + "</del>";
    else out += "<ins>+ " + esc(b[j++]) + "</ins>";
  }
  return out;
}
// A verification prompt may arrive before its completed Proof entry.
function guideTurns() {
  if (!proofPrompt || turns.at(-1)?.proof) return turns;
  return [...turns, { proof: true, steps: [{
    ...proofPrompt, stage: "proof", input: proofTrace?.input,
  }] }];
}

function guideRequests() {
  const list = guideTurns();
  if (!list.length) return '<small>尚無推理請求</small>';
  const n = guideChoice?.turn ?? Math.min(selected, list.length - 1);
  const t = list[n];
  const shown = traceTurn(t).steps[stage];
  const i = guideChoice?.step ?? Math.max(0, shown?.location && !shown.model
    ? t.steps.findLastIndex(s => s.stage === "decide" || s.stage === "act")
    : t.steps.indexOf(shown?.model ?? shown));
  const step = t.steps[i];
  const options = list.map((turn, j) =>
    `<option value="${j}" ${j === n ? "selected" : ""}>${turn.proof ? "Proof" : "Turn " + num(j)} · ${esc(turn.op || (turn.inProgress ? "推理中" : "未派發"))}</option>`
  ).join("");
  const tabs = t.steps.map((item, j) =>
    `<button data-guide-step="${j}" aria-pressed="${j === i}" class="${j === i ? "active" : ""}">${esc((item.label || item.stage).toUpperCase())}</button>`
  ).join("");
  return `<div class="guide-controls"><select id="guide-turn" aria-label="提示詞輪次">${options}</select>${tabs}</div>
    ${step ? `<div class="guide-controls"><small>${step.input ? "已保存原始輸入序列" : "未取得原始輸入序列"}</small>
    ${panelCopy("複製提示詞", !!step.prompt)}
    <button data-guide-raw="${i}" ${step.input ? "" : "disabled"}>Raw · 上下文</button></div>
    <pre><span>${esc(step.prompt ?? "此步未保存提示詞。")}</span></pre>` : "<small>此輪未保存推理步驟。</small>"}`;
}

let guideFrame;
function scheduleGuideRequests() {
  if (guideFrame) return;
  guideFrame = requestAnimationFrame(() => {
    guideFrame = null;
    if (page === "Guide") updateGuideRequests();
  });
}

function updateGuideRequests() {
  const panel = $("#guide-requests");
  if (!panel) return;
  const before = panel.querySelector("pre");
  panel.innerHTML = guideRequests();
  const after = panel.querySelector("pre");
  if (before && after && before.textContent === after.textContent)
    after.replaceWith(before);
}

function guide() {
  const requests = `<article class="timeline"><h3>Prompts · 逐輪提示詞</h3><div id="guide-requests">${guideRequests()}</div></article>`;
  if (episode.incomplete) return requests + card("Journal", "未寫入 manifest，沒有指南快照。");
  const m = episode.manifest,
    c = m.configuration,
    t = c.task;
  const prompts = guidePrompts(t, m.mode).map(([name, value]) => {
    if (name === "OBSERVE" && !value)
      return card("Read · 舊版指南首行", observationGuidance(t));
    return card(esc(name) + " · 專用提示詞", value || "快照未設定專用提示詞");
  }).join("");
  return `${requests}<div class="grid"><div class="stack">${card("Goal · 任務目標", t.goal)}${card("Guide · 決策指南", t.guide)}${prompts}${card("Proof · 終驗條件", t.condition)}</div>
 <div class="stack">${card("Snapshot · " + (episode.verified ? "指南雜湊相符" : "⚠ 指南雜湊未通過驗證"), [m.start, m.episodePath || "未記錄來源路徑", m.guideSha256].join("\n"))}
 ${episode.journal?.taskId ? details("Journal · 第 " + episode.journal.episodeIndex + " 輪 · HANDOFF " + episode.journal.handoffRound, json(episode.journal)) : ""}
 ${card("Limits · 預算", json(c.limits))}${details("Scope · 權限", json(c.scope), true)}${details("Runtime", json(m.runtime))}${m.tools ? details("Tools · 各步驟設定", json(m.tools)) : ""}</div></div>
 <article class="timeline"><div class="compare">
 <label>比較指南<select id="compare"><option value="">選擇紀錄</option>${options(catalog.filter(x => x.key !== episode.key), compare)}</select></label>
 <button data-compare-history>從歷史比較</button>${compare && !compare.incomplete ? panelCopy("複製差異", true, ".guide-diff") : ""}</div>
 ${compare ? (compare.incomplete ? "比較對象尚無指南" : `<pre class="guide-diff">${diff(guideComparison(compare.manifest.configuration.task, compare.manifest.mode), guideComparison(t, m.mode))}</pre>`) : ""}</article>`;
}
function timingReport() {
  const actions = actionTimings(events);
  const average = timingPanel(
    "平均耗時 · " + actions.length + " 次派發",
    averageTiming(actions, "screen"),
    averageTiming(actions, "interval"),
  );
  const byId = new Map(actions.map(a => [a.id, a]));
  const rows = turns.map((t, i) => {
    if (t.proof) return "";
    const action = byId.get(t.id);
    const { duration, tools } = turnTiming(traceTurn(t));
    const metrics = tools.map(tool =>
      `<div class="tool-cost"><small>${esc(tool.name)}</small><b>${tool.pending ? "進行中" : fmt(tool.duration)}</b><span>${tool.tokens ?? "—"} tokens</span></div>`
    ).join("");
    return `<div class="turn-cost">
      <button data-turn="${i}">${num(i)} · ${esc(t.op || (t.inProgress ? "推理中" : "未派發"))}</button>
      <strong>${t.inProgress ? "進行中" : fmt(duration)}</strong>
      <div class="tool-costs">${metrics || "—"}</div>
      <span><small>畫面到派發</small>${fmt(action?.screen)}</span>
      <span><small>派發間隔</small>${fmt(action?.interval)}</span>
    </div>`;
  }).join("");
  return `<article class="timing-report"><h3>Turn performance · 逐輪耗時${panelCopy("複製耗時", !!rows, ".turn-report")}</h3><div class="turn-report">${average}
 ${rows ? `<div class="turn-cost cost-heading"><span>Turn</span><span>總耗時</span><span>工具 · 耗時與生成 tokens</span><span>畫面到派發</span><span>派發間隔</span></div>${rows}` : "<p>等待推理紀錄</p>"}</div>
 <p class="meta">總耗時從首次推理開始到寫入 Turn，包含工具之間的等待，不含後續派發。上方平均只計已確認的派發。缺少資料顯示 —。點選輪次可回放。</p></article>`;
}
function performancePage() {
  const steps = turns
    .flatMap((t) => traceTurn(t).steps)
    .filter((s) => Number.isFinite(s.elapsedMs))
    .map(s => s.location ? { ...s, stage: s.location.request?.tool || s.stage } : s);
  return `<div class="stack">${timingReport()}<article><h3>Inference · 推理與工具呼叫${panelCopy("複製統計", true, "table")}</h3><table><thead><tr>${["Stage", "請求", "生成 tokens", "平均耗時", "截斷", "調高預算", "使用擴容", "影像重用"].map((x) => "<th>" + x + "</th>").join("")}</tr></thead><tbody>${[
    "stability",
    "observe",
    "read",
    "decide",
    "act",
    "locate",
    "zoom",
    "inspect",
    "proof",
    ...new Set(steps.filter(s => s.location).map(s => s.stage)),
  ]
    .map((k) => {
      const set = steps.filter((s) => s.stage === k),
        known = set.length && set.every((s) => s.limit);
      return (
        "<tr>" +
        [
          k,
          set.length,
          set.some(s => s.location && !s.model) ? "—" : set.reduce(
            (n, s) => n + (s.generatedTokens ?? s.answer?.generatedTokens ?? 0),
            0,
          ),
          set.length
            ? fmt(set.reduce((n, s) => n + s.elapsedMs, 0) / set.length)
            : "—",
          set.length && set.every((s) => typeof s.truncated === "boolean")
            ? set.filter((s) => s.truncated).length
            : "—",
          ...[(s) => s.nextLimit > s.limit, (s) => s.limit > s.base].map((f) =>
            known ? set.filter(f).length : "—",
          ),
          set.filter((s) => s.reusedImageSequence).length,
        ]
          .map((x) => "<td>" + esc(x) + "</td>")
          .join("") +
        "</tr>"
      );
    })
    .join(
      "",
    )}</tbody></table><p class="meta">— 代表缺少資料。舊版紀錄可能只保留成功的推理。</p></article>${card("Assessment · Runner 回報", result ? json(result) : "未見終局紀錄")}</div>`;
}
function render() {
  const live = page === "Live";
  $("#catalog").parentElement.hidden = live;
  $("#live").hidden = !live;
  const current = active > 0 && episode?.key === latest && !result;
  const state =
    episode && !follow
      ? "檢視中"
      : current
        ? "正在執行" +
          (active > 1 ? " · " + active + " 個任務，顯示最新一個" : "")
        : "等待新任務";
  const goal = episode?.manifest.configuration.task.goal;
  const latestTool = traceTurn(turns.at(-1))?.steps.at(-1);
  const label =
    episode && !follow
      ? "已暫停跟隨 · 點 Live 回到最新"
      : current
        ? (latestTool?.pending ? latestTool.label : pending?.label)?.toUpperCase() || events.at(-1)?.event || "準備中"
        : episode
          ? "最近一次"
          : "";
  $("#live").innerHTML =
    "<strong>" +
    esc(state) +
    "</strong><span>" +
    esc(label) +
    "</span><div>" +
    esc(goal || "新任務啟動後會自動顯示") +
    "</div>";
  if (!episode) {
    $("#stats").replaceChildren();
    document.querySelectorAll("nav button").forEach((b) => {
      b.disabled = b.dataset.page !== "Live";
      b.classList.toggle("active", !b.disabled);
    });
    return;
  }
  document.querySelectorAll("nav button").forEach((b) => (b.disabled = false));
  status();
  document
    .querySelectorAll("nav button")
    .forEach((b) => b.classList.toggle("active", b.dataset.page === page));
  targetObserver?.disconnect();
  clearTimeout(frameRetry);
  const priorImage = $(".current-frame");
  const prior = $(".previous-frame") ?? priorImage;
  $("#page").innerHTML =
    page === "Guide"
      ? guide()
      : page === "Performance"
        ? performancePage()
        : replay();
  const nextImage = $(".current-frame");
  // During inference the PNG may not exist yet. Retry on the completed turn.
  if (
    nextImage &&
    priorImage?.dataset.src === nextImage.dataset.src &&
    (priorImage.naturalWidth || turns[selected].inProgress)
  )
    nextImage.replaceWith(priorImage);
  if (page === "Replay" || live) wire(prior);
  if ($("#compare"))
    $("#compare").onchange = e => loadComparison(e.target.value);
}
$("#dismiss-copy").onclick = () => {
  $("#copy-status").hidden = true;
};
document.onclick = (e) => {
  const b = e.target.closest("button");
  if (!b) return;
  const d = b.dataset;
  if (d.compareHistory !== undefined) return showHistory(true);
  if (d.guideStep !== undefined) {
    guideChoice = { turn: +$("#guide-turn").value, step: +d.guideStep };
    return updateGuideRequests();
  }
  if (d.copyPanel !== undefined) {
    e.preventDefault();
    if (b.disabled) return;
    const panel = b.closest("details, .runtime-error, .act-point, #guide-requests, section, article");
    const body = panel.querySelector(d.copyPanel);
    // Keep literal whitespace in raw text. Tables and diffs need rendered line breaks.
    const text = body.matches("pre:not(.guide-diff), code, span") ? body.textContent : body.innerText;
    if (text) return copyReference(text, b.textContent);
    return;
  }
  if (d.guideRaw !== undefined) {
    const n = +$("#guide-turn").value;
    return showInput(guideTurns()[n], +d.guideRaw, n);
  }
  if (d.input !== undefined) return showInput(traceTurn(turns[selected]), stage);
  if (d.reference) return copyReference(d.reference, b.textContent);
  if (d.page) changePage(d.page);
  if (d.turn !== undefined) {
    const report = page === "Performance";
    choose(+d.turn);
    if (report) window.scrollTo(0, 0);
  }
  if (d.stage !== undefined) {
    follow = false;
    stop();
    const t = traceTurn(turns[selected]);
    const next = +d.stage;
    if (next !== stage) {
      const prior = $(".step.active");
      prior?.classList.remove("active");
      prior?.setAttribute("aria-current", "false");
      b.classList.add("active");
      b.setAttribute("aria-current", "true");
      stage = next;
      updateTargets();
      const step = t.steps[stage];
      $("#vision-summary").textContent = visionSummary(episode.manifest, step);
      const code = reference(episode.manifest, t, step.label || step.stage);
      const copy = $(".trace .copy");
      copy.dataset.reference = code || "";
      copy.disabled = !code;
      $("#step-panels").innerHTML = inferencePanels(t, stage, episode.key);
    }
    $("#follow").classList.remove("active");
    $("#follow").textContent = "回到最新";
    if (page === "Live") {
      $("#live strong").textContent = "檢視中";
      $("#live span").textContent = "已暫停跟隨";
    }
    $("#play").textContent = "▶";
  }
};
document.onchange = (e) => {
  if (e.target.id !== "guide-turn") return;
  guideChoice = { turn: +e.target.value, step: 0 };
  updateGuideRequests();
};
function options(items, pinned) {
  if (pinned && !items.some(x => x.key === pinned.key))
    items = [pinned, ...items.slice(0, 9)];
  return items.map(x =>
    `<option value="${esc(x.key)}" ${x.key === pinned?.key ? "selected" : ""}>${esc(episodeLabel(x))} · ${esc(x.key.slice(-6))}</option>`
  ).join("");
}
function updateSelector() {
  $("#catalog").innerHTML = options(catalog, episode);
}
async function getJSON(path) {
  const response = await fetch(path);
  if (!response.ok) throw new Error(String(response.status));
  return response.json();
}
async function loadDetail(key) {
  const item = await getJSON("episode/" + encodeURIComponent(key) + "/detail");
  item.key = key;
  if (item.incomplete) {
    item.manifest = { start: item.journal.created, configuration: { task: {
      goal: "尚無 manifest · " + item.journal.producer, guide: "",
    } } };
  }
  if (item.journal) item.manifest.journalId = item.journal.journalId;
  return item;
}
let selection = 0, comparison = 0;
async function selectEpisode(key, destination) {
  const request = ++selection;
  try {
    const item = await loadDetail(key);
    if (request !== selection) return;
    page = destination;
    openEpisode(item);
  } catch {
    if (request !== selection) return;
    updateSelector();
    notice("無法讀取這筆紀錄");
  }
}
$("#catalog").onchange = e => selectEpisode(e.target.value, page);
function compareParent() {
  const parent = episode?.journal?.parentJournalId;
  if (parent && parent !== episode.key) loadComparison(parent);
}
async function loadComparison(key) {
  const current = episode, request = ++comparison;
  try {
    const item = key ? await loadDetail(key) : null;
    if (current !== episode || request !== comparison) return;
    compare = item;
    if (page === "Guide") render();
  } catch {
    if (current === episode && request === comparison && page === "Guide") {
      $("#compare").value = compare?.key ?? "";
      notice("無法讀取比較指南");
    }
  }
}

const archive = $("#history");
let historyRequest = 0;
function showHistory(comparing = false) {
  $("#history-title").textContent = comparing ? "選擇比較指南" : "歷史紀錄";
  $("#history-query").value = "";
  const search = () => historyPage(comparing, $("#history-query").value.trim());
  $("#history-search").onsubmit = e => {
    e.preventDefault();
    search();
  };
  archive.showModal();
  search();
}
$("#history-open").onclick = () => showHistory();
$("#history-close").onclick = () => archive.close();
async function historyPage(comparing, query, offset = 0, bound = "") {
  const request = ++historyRequest;
  const list = $("#history-list"), status = $("#history-status");
  const prev = $("#history-prev"), next = $("#history-next");
  prev.disabled = next.disabled = true;
  status.textContent = "查詢中…";
  list.replaceChildren();
  try {
    const params = new URLSearchParams({q: query, offset, bound});
    const data = await getJSON("history?" + params);
    if (request !== historyRequest || !archive.open) return;
    const {items, total, limit} = data;
    const start = data.offset, end = start + items.length;
    status.textContent = items.length ? `${start + 1}–${end} / ${total}` : "找不到紀錄";
    prev.disabled = !start;
    next.disabled = end >= total;
    prev.onclick = () => historyPage(comparing, query, Math.max(0, start - limit), data.bound);
    next.onclick = () => historyPage(comparing, query, end, data.bound);
    for (const item of items) {
      const button = document.createElement("button");
      button.innerHTML = esc(episodeLabel(item)) + `<small>${esc(item.producer)} · ${esc(item.key)}</small>`;
      button.disabled = comparing && item.key === episode?.key;
      button.onclick = () => {
        archive.close();
        if (comparing) return loadComparison(item.key);
        if (page === "Live") follow = false;
        selectEpisode(item.key, page === "Live" ? "Replay" : page);
      };
      list.append(button);
    }
    list.scrollTop = 0;
  } catch {
    if (request === historyRequest) status.textContent = "查詢失敗，請重新搜尋";
  }
}
async function refresh() {
  try {
    const current = episode;
    const state = await getJSON(current ? "live?selected=" + encodeURIComponent(current.key) : "live");
    const changed = state.latestKey !== latest || state.active !== active;
    if (state.count !== catalogCount || revision !== state.revision) {
      catalog = await getJSON("catalog");
      revision = state.revision;
      catalogCount = state.count;
      updateSelector();
    }
    if (current && current === episode && state.selectedState) {
      if (state.selectedState === "missing" && !current.missing) {
        current.missing = true;
        stream?.close();
        notice("紀錄來源已移除，保留已載入內容。");
      } else if (state.selectedState !== "missing" && (current.missing ||
          (current.incomplete && state.selectedState.startsWith("ready")) ||
          (!current.journal?.closed && state.selectedState.endsWith("-closed")))) {
        const detail = await loadDetail(current.key);
        if (episode === current) {
          if (current.missing) openEpisode(detail);
          else {
            episode = detail;
            schedule();
          }
        }
      }
    }
    latest = state.latestKey;
    active = state.active;
    discoveryError = state.failed;
    notice();
    if (page === "Live" && (follow || !episode) && latest && latest !== episode?.key)
      await selectEpisode(latest, "Live");
    else if (page === "Live" && (changed || !episode)) render();
  } catch {
    discoveryError = true;
    notice();
  } finally {
    setTimeout(refresh, 750);
  }
}
refresh();
// Hold the selected request still while Live advances in the background.
function showInput(turn, i, turnIndex = selected) {
  const step = turn.steps[i], input = step.input;
  const modal = $("#model-input"), box = modal.querySelector("pre");
  const views = inputViews(step);
  $("#input-title").textContent = (turn.proof ? "Proof" : "Turn " + num(turnIndex)) + " · " + (step.label || step.stage).toUpperCase();
  const options = $("#input-options");
  function show(index) {
    const [name, text] = views[index];
    for (const [n, button] of [...options.children].entries())
      button.setAttribute("aria-pressed", String(n === index));
    $("#input-info").textContent = input
      ? input.ids.length + " tokens · " + input.imageKeys.length + " 張圖片" +
        (index === 0 ? " · 圖片佔位符已折疊" : "")
      : "僅有記錄的 Prompt，未取得原始輸入序列。";
    box.textContent = text;
    box.scrollTop = 0;
    for (const [selector, marker] of [
      ["#input-history", "Earlier turns across windows"],
      ["#input-current", text.includes("Observe：\n") ? "Observe：" : text.includes("CURRENT ACTION INTENT:") ? "CURRENT ACTION INTENT:" : "LATEST SCREEN NOW:"],
    ]) {
      const button = $(selector);
      const at = text.lastIndexOf(marker);
      button.hidden = at < 0;
      button.onclick = () => {
        const range = document.createRange();
        range.setStart(box.firstChild, at);
        range.setEnd(box.firstChild, at + marker.length);
        box.scrollTop += range.getBoundingClientRect().top - box.getBoundingClientRect().top - 12;
      };
    }
    $("#copy-input").onclick = () => copyReference(text, "複製 " + name);
  }
  options.replaceChildren(...views.map(([name], n) => {
    const button = document.createElement("button");
    button.textContent = name;
    button.onclick = () => show(n);
    return button;
  }));
  const status = $("#copy-status");
  status.hidden = true;
  modal.append(status);
  modal.onclose = () => {
    status.hidden = true;
    document.body.append(status);
    options.replaceChildren();
    box.textContent = "";
    for (const button of modal.querySelectorAll("#input-tools button")) button.onclick = null;
  };
  $("#dismiss-input").onclick = () => modal.close();
  show(0);
  modal.showModal();
}
