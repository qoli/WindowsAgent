"use strict";

// A recorder may serve several episodes. The manifest start distinguishes
// those runs, while the turn ID also matches the dispatched callId.
function reference(manifest, turn, stage) {
  if (manifest.journalId) {
    if (!turn) return manifest.journalId;
    const n = /-(\d+)$/.exec(turn.id)?.[1];
    const match = /^([a-z0-9_-]+)(?: #(\d+))?$/i.exec(stage);
    if (n && match)
      return [manifest.journalId, n, match[1].toLowerCase(), match[2]].filter(Boolean).join("/");
  }
  const parts = [manifest.runId, manifest.start];
  if (turn) {
    parts.push(turn.id, stage);
    const receipt = turn.events?.find(
      (row) =>
        ["receipt", "submission"].includes(row.event) &&
        row.data?.call?.callId === turn.id &&
        row.data.invocationId,
    );
    if (receipt) parts.push(receipt.data.invocationId);
  }
  return parts.filter(Boolean).join(" ");
}

function copyButton(code, label) {
  return `<button class="copy" data-reference="${esc(code)}" ${code ? "" : "disabled"}>${label}</button>`;
}

let copyTimer,
  copySequence = 0;
async function copyReference(code, label) {
  const sequence = ++copySequence;
  const panel = document.querySelector("#copy-status");
  const field = panel.querySelector("textarea");
  const message = panel.querySelector("span");
  clearTimeout(copyTimer);
  let copied = false;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(code);
      copied = true;
    } else {
      // LAN HTTP on mobile browsers may lack the async clipboard API.
      // Keep selection and copy inside the original tap gesture.
      field.hidden = false;
      field.value = code;
      panel.hidden = false;
      field.focus({ preventScroll: true });
      field.select();
      field.setSelectionRange(0, code.length);
      copied = document.execCommand("copy");
    }
  } catch {
    // A denied write must never show a success notice.
  }
  if (sequence !== copySequence) return;
  panel.hidden = false;
  field.hidden = copied;
  if (copied) {
    message.textContent = "已" + label;
    copyTimer = setTimeout(() => {
      panel.hidden = true;
    }, 2200);
  } else {
    message.textContent = "請長按下方內容複製";
    field.value = code;
    field.focus({ preventScroll: true });
    field.select();
    field.setSelectionRange(0, code.length);
  }
}

function episodeLabel(e) {
  const j = e.journal ?? e;
  const parts = [e.name];
  if (j?.episodeIndex === 1) parts.push("首輪");
  else if (j?.continuationReason === "handoff")
    parts.push("HANDOFF " + j.handoffRound);
  else if (j?.episodeIndex) {
    const reason = {
      model_done: "DONE 後接續",
      halt: "中止後接續",
      decision_budget: "決策額度後接續",
    }[j.continuationReason] ?? "接續";
    parts.push("第 " + j.episodeIndex + " 輪 " + reason);
  } else if (j?.producer) parts.push(j.producer);
  const start = new Date(e.manifest?.start ?? e.start);
  if (Number.isFinite(start.getTime()))
    parts.push(start.toLocaleString("zh-TW", { hour12: false }));
  return parts.join(" · ");
}

function comparisonIndex(items, current) {
  const parent = items[current]?.journal?.parentJournalId;
  if (parent) {
    const i = items.findIndex((item) => item.journal?.journalId === parent);
    if (i >= 0 && i !== current) return i;
  }
  return current === 0 ? 1 : 0;
}
