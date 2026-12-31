"use strict";

// Match by call ID, never by adjacency. input.sending precedes the last
// local checks. Only a matching submission confirms that dispatch occurred.
function actionTimings(events) {
  const turns = new Map();
  let number = 0;
  // Go timestamps may have sub-millisecond precision. Normalize for Safari.
  function timestamp(value) {
    if (typeof value !== "string") return NaN;
    return Date.parse(
      value.replace(
        /\.(\d+)Z$/,
        (_, digits) => "." + digits.padEnd(3, "0").slice(0, 3) + "Z",
      ),
    );
  }
  const actions = [];
  function delta(end, start) {
    return Number.isFinite(end) && Number.isFinite(start) && end >= start
      ? end - start
      : null;
  }
  for (const row of events) {
    const data = row.data;
    if (row.event === "turn") {
      number++;
      if (data.turn.id) turns.set(data.turn.id, { number, data });
    } else if (row.event === "input.sending") {
      const turn = turns.get(data.callId);
      if (turn) turn.send = row;
    } else if (row.event === "submission") {
      const id = data.call?.callId;
      const turn = turns.get(id);
      if (!turn || turn.submitted) continue;
      turn.submitted = true;
      const { pullStartedAt, pullMs } = turn.data;
      // Use only Harness timestamps. Windows observedAt has a separate clock.
      const received =
        typeof pullStartedAt === "string" &&
        Number.isFinite(pullMs) &&
        pullMs >= 0
          ? timestamp(pullStartedAt) + pullMs
          : NaN;
      const sent = turn.send?.elapsedMs;
      actions.push({
        id,
        number: turn.number,
        op: turn.data.turn.op,
        sent,
        screen: delta(timestamp(turn.send?.at), received),
        interval: delta(sent, actions.at(-1)?.sent),
      });
    }
  }
  return actions;
}

function averageTiming(actions, key) {
  const values = actions.map((a) => a[key]).filter(Number.isFinite);
  return values.length
    ? values.reduce((a, b) => a + b, 0) / values.length
    : null;
}
