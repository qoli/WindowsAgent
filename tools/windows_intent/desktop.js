// An expression for the Codex Desktop Agent tool context, not a Node service.
// Only the current user's explicitly authorized target is accepted.
(async function route(
  tools,
  threadId,
  {
    seconds = 1800,
    untilStopped = false,
    limit = Infinity,
    report = () => {},
    workdir,
  } = {},
) {
  const uuid = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/;
  if (!uuid.test(threadId) || !Number.isFinite(seconds) || seconds <= 0)
    throw Error("invalid session");
  if (typeof untilStopped !== "boolean") throw Error("invalid duration");
  const deadline = untilStopped ? Infinity : Date.now() + seconds * 1000;
  let session = "";
  const cli = async (args, reply) => {
    const cmd =
      "python3 -B tools/windows_intent/receiver.py " +
      args +
      " --worker --thread " +
      threadId +
      (session ? " --session " + session : "");
    let r = await tools.exec_command({
      ...(workdir ? { workdir } : {}),
      cmd: reply ? cmd + " --handshake" : cmd,
      tty: !!reply,
      yield_time_ms: reply ? 300 : 1000,
      max_output_tokens: 20000,
    });
    let output = r.output;
    if (reply && r.session_id) {
      // Never type into a PTY until the receiver confirms echo is off.
      while (r.session_id && !output.includes("\n")) {
        r = await tools.write_stdin({
          session_id: r.session_id,
          chars: "",
          yield_time_ms: 1000,
          max_output_tokens: 20000,
        });
        output += r.output;
      }
      if (!r.session_id || output.trim() !== "F9_READY")
        throw Error("reply channel not ready");
      output = "";
    }
    // The answer never enters an argument, log, or command string. JSON
    // escapes control characters and only the first write contains data.
    let input = reply ? JSON.stringify(reply) + "\n" : "";
    while (r.session_id) {
      r = await tools.write_stdin({
        session_id: r.session_id,
        chars: input,
        yield_time_ms: 12000,
        max_output_tokens: 20000,
      });
      input = "";
      output += r.output;
    }
    let data;
    try {
      data = JSON.parse(output);
    } catch {
      throw Error("invalid receiver response");
    }
    if (r.exit_code !== 0 || data.error)
      throw Error(data.error || "receiver failed");
    return data;
  };
  function parsed(result) {
    if (result.isError) throw Error("Desktop tool failed");
    return JSON.parse(result.content[0].text);
  }
  async function target() {
    const { thread } = parsed(
      await tools.mcp__codex_app__read_thread({
        threadId,
        includeTurns: false,
      }),
    );
    if (
      thread?.id !== threadId ||
      thread.hostId !== "local" ||
      thread.kind !== "codex"
    )
      throw Error("target must be an existing local Codex thread");
    return thread.status.type;
  }
  async function update(task, reply) {
    const { id, turnId } = task;
    try {
      const osd = await cli("answer --id " + id + " --turn " + turnId, reply);
      report({ state: "osd", id, turnId, osd });
    } catch {
      report({ state: "osd_unconfirmed", id, turnId });
    }
  }
  // Desktop steers an active turn in place. Neither a turn ID nor a
  // timestamp isolates the new answer. Only follow public messages AFTER
  // the exact, unique, last screenshot belonging to this F9 batch.
  async function poll(task) {
    const result = parsed(
      await tools.mcp__codex_app__read_thread({
        threadId,
        includeTurns: true,
        includeOutputs: false,
        turnLimit: 2,
        itemLimit: 100,
        maxOutputCharsPerItem: 6000,
      }),
    );
    if (result.thread?.id !== threadId) throw Error("unexpected thread");
    const turn = result.turns?.find((t) => t.id === task.turnId);
    async function finish(reply) {
      await update(task, reply);
      return true;
    }
    if (!turn) {
      if (++task.misses > 4) return finish({ skip: "unconfirmed" });
      return false;
    }
    task.misses = 0;
    if (["interrupted", "failed", "cancelled"].includes(turn.status))
      return finish({ skip: "interrupted" });
    const index = turn.items.findIndex(
      (i) => i.type === "imageView" && i.path === task.lastImage,
    );
    if (index < 0 && !task.viewing) {
      if (turn.status === "completed") return finish({ skip: "no_answer" });
      return false;
    }
    const isDelivery = (i) =>
      i.type === "functionCallOutput" &&
      i.name === "send_message_to_thread" &&
      i.namespace === "codex_app";
    // The target may have become active between our metadata read and
    // send. Detect a mixed turn from its public item sequence as well.
    const prior = turn.items.slice(0, Math.max(0, index));
    if (
      index < 0 ||
      turn.nextItemCursor ||
      prior.some((i) => i.type === "userMessage") ||
      prior.filter(isDelivery).length > 1
    )
      task.mixed = true;
    let after = index >= 0 ? turn.items.slice(index + 1) : turn.items;
    const boundary = after.findIndex(
      (i) => i.type === "userMessage" || isDelivery(i),
    );
    if (boundary >= 0) after = after.slice(0, boundary);
    if (!task.viewing) {
      task.viewing = true;
      task.view = task.lastImage;
      if (!task.reconnected && turn.status !== "completed")
        await update(task, { stage: "viewing" });
    }
    // Associate each OSD update with the image visible to the author at
    // that point, not a later follow-up frame appearing in the same poll.
    let view = index >= 0 ? task.lastImage : task.view;
    let message;
    for (const item of after) {
      if (item.type === "imageView") view = item.path || "";
      if (
        item.type !== "agentMessage" ||
        typeof item.text !== "string" ||
        !item.text.trim()
      )
        continue;
      const text = item.text.trim().slice(0, 6000);
      if (item.phase === "commentary" && /^F9完畢\s*[|｜]/.test(text)) {
        const conclusion = text.replace(/^F9完畢\s*[|｜]/, "").trim();
        // A streaming prefix alone is not a completed conclusion.
        if (conclusion.includes("<!--F9OSD") && conclusion.endsWith("-->"))
          return finish({ stage: "final", text: conclusion, view });
        message = { text: conclusion, view };
      } else if (item.phase === "commentary" && /^F9\s*[|｜]/.test(text)) {
        message = { text, view };
      } else if (item.phase === "final_answer") {
        // Steered threads may also contain an unrelated task. Never
        // export that task's final text, even when the turn ID matches.
        const xml = text.match(
          /<!--\s*F9OSD\s+<overlay\b[\s\S]*?<\/overlay>\s*-->\s*$/,
        )?.[0];
        if (task.mixed && !xml) continue;
        message = { text: task.mixed ? xml : text, view, final: true };
      }
    }
    task.view = view;
    if (boundary >= 0) return finish({ skip: "interrupted" });
    if (turn.status === "completed") {
      if (!message?.final) return finish({ skip: "no_answer" });
      return finish({ stage: "final", text: message.text, view: message.view });
    }
    if (message) {
      let { text, view } = message;
      if (text.includes("<") && !text.endsWith("-->"))
        text = text.split("<")[0].trim();
      if (text && text !== task.previous) {
        task.previous = text;
        await update(task, { stage: "partial", text, view });
      }
    }
    return false;
  }
  await target();
  const lease = await cli("listen");
  if (!/^[0-9a-f]{32}$/.test(lease.token)) throw Error("invalid session token");
  session = lease.token;
  if (lease.worker)
    report({ state: "listening", pid: lease.worker.pid, untilStopped });
  let current = null,
    sent = 0;
  const canSend = () => Date.now() < deadline && sent < limit;
  try {
    if (lease.resume) {
      const { id, turnId, lastImage, until } = lease.resume;
      if (
        !/^[a-f0-9]{32}$/.test(id) ||
        !uuid.test(turnId) ||
        typeof lastImage !== "string" ||
        !lastImage ||
        !Number.isSafeInteger(until)
      )
        throw Error("invalid answer receipt");
      current = {
        id,
        turnId,
        lastImage,
        until,
        reconnected: true,
        mixed: true,
        misses: 0,
        viewing: false,
        previous: "",
      };
      report({ state: "following_answer", id, turnId });
    }
    while (current || canSend()) {
      if (canSend()) {
        const wait = current
          ? 0
          : Math.max(
              0,
              Math.min(240, Math.ceil((deadline - Date.now()) / 1000)),
            );
        const item = await cli("wait --seconds " + wait);
        if (item.state === "paused") return { state: "paused", sent };
        if (item.state === "idle") {
          if (!current && item.receiver !== "connected")
            report({ state: "receiver_offline" });
        } else {
          if (
            item.state !== "pending" ||
            item.threadId !== threadId ||
            !/^[a-f0-9]{32}$/.test(item.id)
          )
            throw Error("invalid pending request");
          const status = await target();
          if (!["idle", "active"].includes(status))
            throw Error("target unavailable: " + status);
          const steering = status === "active";
          if (!canSend()) continue;
          const request = await cli(
            "claim --id " + item.id + (steering ? " --steering" : ""),
          );
          if (request.state === "changed") {
            await new Promise((done) => setTimeout(done, 350));
            continue;
          }
          if (
            request.id !== item.id ||
            request.threadId !== threadId ||
            typeof request.prompt !== "string" ||
            !request.lastImage
          )
            throw Error("invalid claim");
          // No automatic retry after a lost acknowledgement. A dispatching
          // receipt must first be reconciled with Desktop history.
          const ack = parsed(
            await tools.mcp__codex_app__send_message_to_thread({
              threadId,
              prompt: request.prompt,
            }),
          );
          if (ack.threadId !== threadId || !uuid.test(ack.turnId))
            throw Error("unconfirmed send");
          await cli("ack --id " + item.id + " --turn " + ack.turnId);
          sent++;
          report({ state: "sent", id: item.id, turnId: ack.turnId, steering });
          if (current) await update(current, { skip: "redirected" });
          current = {
            id: item.id,
            turnId: ack.turnId,
            lastImage: request.lastImage,
            mixed: steering || current?.turnId === ack.turnId,
            misses: 0,
            viewing: false,
            previous: "",
            until: Date.now() + 150000,
          };
          // When more batches are already waiting, check their cancellation
          // and send eligibility before doing an expensive history read.
          // If a cancellation won, poll this accepted turn normally.
          if (item.latest && item.latest !== item.id && canSend()) continue;
          await update(current, { stage: "accepted" });
        }
      }
      if (!current) continue;
      try {
        if (await poll(current)) {
          current = null;
          continue;
        }
      } catch {
        if (++current.misses > 4) {
          await update(current, { skip: "unconfirmed" });
          current = null;
          continue;
        }
      }
      const pulse = await cli("pulse --id " + current.id);
      if (pulse.state !== "listening") return { state: "paused", sent };
      if (Number.isSafeInteger(pulse.watchUntilMs))
        current.until = Math.max(current.until, pulse.watchUntilMs + 150000);
      if (Date.now() >= current.until) {
        await update(current, { skip: "timeout" });
        current = null;
        continue;
      }
      await new Promise((done) => setTimeout(done, 750));
    }
    return { state: "finished", sent };
  } finally {
    await cli("close");
  }
});
