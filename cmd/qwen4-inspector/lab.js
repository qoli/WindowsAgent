"use strict";

// Snapshot the reference on open. Live continues independently underneath.
(() => {
  const dialog = $("#lab"), id = $("#lab-step"), editor = $("#lab-json");
  const screen = $("#lab-screen"), img = screen.querySelector("img");
  const svg = screen.querySelector("svg"), run = $("#lab-run");
  const status = $("#lab-status"), output = $("#lab pre");
  const copy = $("#lab [data-copy-panel]");
  let frame, overlay, controller;
  editor.value = json({
    tool: "locate-object", container: "grid", position: "left",
    object: "empty grid slot", relation: "BOTTOM@1, LEFT@1",
  });

  function reset(clearFrame) {
    controller?.abort();
    controller = overlay = null;
    output.textContent = svg.innerHTML = $("#lab-key").textContent = status.textContent = "";
    copy.disabled = true;
    if (clearFrame) {
      frame = null;
      img.hidden = true;
      img.removeAttribute("src");
      screen.querySelector("small").hidden = false;
    }
    run.disabled = !frame;
    if (frame) showKey();
  }
  function showKey() {
    $("#lab-key").innerHTML = "Frame " + esc(frame.sequence) + " · " +
      img.naturalWidth + " × " + img.naturalHeight + (overlay ? " · " + overlay.key : "");
  }
  function draw() {
    if (!overlay) return;
    svg.innerHTML = overlay.draw(screen.clientWidth, screen.clientHeight);
  }
  new ResizeObserver(draw).observe(screen);
  for (const layer of ["dino", "sam", "point"]) {
    const toggle = $("#lab-" + layer);
    toggle.onchange = () => screen.classList.toggle("hide-" + layer, !toggle.checked);
    toggle.onchange();
  }
  async function request(test) {
    reset(!test);
    const step = id.value.trim();
    if (!step || (test && !frame)) return;
    const job = controller = new AbortController();
    run.disabled = true;
    status.textContent = test ? "定位中，首次載入模型需要一些時間…" : "載入原圖中…";
    try {
      const url = "locator-test?step=" + encodeURIComponent(step);
      if (test) JSON.parse(editor.value);
      const response = await fetch(test ? url + "&frame=" + frame.sha256 : url, {
        signal: job.signal,
        ...(test ? {method: "POST", headers: {"Content-Type": "application/json"}, body: editor.value} : {}),
      });
      if (!response.ok) throw new Error(await response.text());
      const data = await response.json();
      if (job.signal.aborted) return;
      if (!test) {
        img.src = "episode/" + encodeURIComponent(data.journal) + "/" + data.sha256;
        await img.decode();
        if (job.signal.aborted) return;
        frame = data;
        img.hidden = false;
        screen.querySelector("small").hidden = true;
        screen.style.aspectRatio = img.naturalWidth + "/" + img.naturalHeight;
        if (frame.request) editor.value = json(frame.request);
        status.textContent = frame.request ? "已載入此步驟的工具參數" : "已載入原圖，請確認測試參數";
      } else {
        if (data.frame !== frame.sha256) throw new Error("原圖不符，請重新載入");
        overlay = objectOverlay({stage: "locate-object", endpoint: "測試", location: data},
          img.naturalWidth, img.naturalHeight);
        draw();
        output.textContent = json(data);
        copy.disabled = false;
        status.textContent = (data.failure || "定位完成") + " · " + fmt(data.elapsedMs);
      }
      showKey();
    } catch (error) {
      if (!job.signal.aborted) status.textContent = error.message;
    } finally {
      if (controller === job) {
        run.disabled = !frame;
        controller = null;
      }
    }
  }

  id.oninput = () => reset(true);
  id.onkeydown = e => { if (e.key === "Enter") request(false); };
  editor.oninput = () => reset(false);
  $("#lab-load").onclick = () => request(false);
  run.onclick = () => request(true);
  $("#lab-copy").onclick = () => copyReference(editor.value, "複製參數");
  $("#lab-open").onclick = () => {
    const ref = $(".trace .copy")?.dataset.reference;
    const feedback = $("#copy-status");
    feedback.hidden = true;
    dialog.append(feedback);
    dialog.showModal();
    if (ref?.startsWith("jr_") && ref.includes("/") && ref !== id.value) {
      id.value = ref;
      request(false);
    }
  };
  $("#lab-close").onclick = () => dialog.close();
  dialog.onclose = () => {
    if (controller) reset(!frame);
    const feedback = $("#copy-status");
    feedback.hidden = true;
    document.body.append(feedback);
  };
})();
