(() => {
  if (window.__batRedrawInstalled) return;
  window.__batRedrawInstalled = true;
  const send = window.__batRedraw;
  if (typeof send !== "function") return;
  const ignoreSelector = window.__batRedrawIgnore || ".xterm-rows, .xterm-helper-textarea, .xterm-accessibility";
  const origin = performance.timeOrigin;
  const now = () => origin + performance.now();
  const ids = new WeakMap();
  let nextId = 1;
  const idOf = (node) => {
    let id = ids.get(node);
    if (!id) {
      id = nextId++;
      ids.set(node, id);
    }
    return id;
  };
  const clip = (text, n = 80) => {
    if (text == null) return null;
    const flat = String(text).replace(/\s+/g, " ").trim();
    return flat.length > n ? flat.slice(0, n) + "…" : flat;
  };
  const describe = (node) => {
    if (!node) return "?";
    if (node.nodeType === 3) return "#text(" + clip(node.data, 40) + ")<" + describe(node.parentElement);
    if (node.nodeType !== 1) return node.nodeName;
    const parts = [];
    let el = node;
    for (let depth = 0; el && el.nodeType === 1 && depth < 4; depth++) {
      let part = el.tagName.toLowerCase();
      if (el.id) part += "#" + el.id;
      const classes = typeof el.className === "string" ? el.className.trim().split(/\s+/).filter(Boolean).slice(0, 3) : [];
      if (classes.length) part += "." + classes.join(".");
      const label = el.getAttribute && (el.getAttribute("aria-label") || el.getAttribute("data-testid"));
      if (label) part += "[" + clip(label, 30) + "]";
      parts.unshift(part);
      if (el.id) break;
      el = el.parentElement;
    }
    return parts.join(">");
  };
  const ignored = (node) => {
    const el = node && (node.nodeType === 1 ? node : node.parentElement);
    return !!(el && el.closest && el.closest(ignoreSelector));
  };
  const visibleBox = (node) => {
    const el = node && node.nodeType === 1 ? node : node && node.parentElement;
    if (!el || !el.getBoundingClientRect) return null;
    const r = el.getBoundingClientRect();
    if (r.width === 0 && r.height === 0) return null;
    return [Math.round(r.x), Math.round(r.y), Math.round(r.width), Math.round(r.height)];
  };
  let queue = [];
  let measure = [];
  let ignoredCount = 0;
  const push = (event) => {
    event.t = event.t || now();
    queue.push(event);
  };
  const flush = () => {
    if (measure.length) {
      for (const [added, node] of measure.slice(0, 200)) added.box = node.isConnected ? visibleBox(node) : null;
      measure = [];
    }
    if (queue.length === 0 && ignoredCount === 0) return;
    const batch = queue;
    queue = [];
    if (ignoredCount) {
      batch.push({ k: "ignored", n: ignoredCount, t: now() });
      ignoredCount = 0;
    }
    try {
      send(JSON.stringify(batch));
    } catch (e) {}
  };
  const loaderNode = (node) =>
    node.nodeType === 1 &&
    ((node.localName === "link" && /\b(modulepreload|prefetch|preload)\b/i.test(node.rel || "")) ||
      (node.localName === "script" && (node.id === "rmx-data" || node.type === "importmap")) ||
      (node.localName === "iframe" && node.parentNode === document.head && node.style.display === "none"));
  const mutations = new MutationObserver((records) => {
    const t = now();
    for (const record of records) {
      if (ignored(record.target)) {
        ignoredCount++;
        continue;
      }
      if (record.type === "childList") {
        for (const node of record.addedNodes) {
          if (node.nodeType === 3 && !node.data.trim()) continue;
          const added = { t, k: "add", id: idOf(node), n: describe(node), p: describe(record.target), txt: clip(node.textContent, 60), loader: loaderNode(node) || undefined };
          push(added);
          measure.push([added, node]);
        }
        for (const node of record.removedNodes) {
          if (node.nodeType === 3 && !node.data.trim()) continue;
          push({ t, k: "remove", id: idOf(node), n: describe(node), p: describe(record.target), txt: clip(node.textContent, 60), loader: loaderNode(node) || undefined });
        }
      } else if (record.type === "attributes") {
        const value = record.target.getAttribute(record.attributeName);
        if (value === record.oldValue) {
          push({ t, k: "attr-same", id: idOf(record.target), n: describe(record.target), a: record.attributeName });
          continue;
        }
        push({ t, k: "attr", id: idOf(record.target), n: describe(record.target), a: record.attributeName, old: clip(record.oldValue, 120), v: clip(value, 120) });
      } else if (record.type === "characterData") {
        if (record.oldValue === record.target.data) {
          push({ t, k: "text-same", id: idOf(record.target), n: describe(record.target) });
          continue;
        }
        push({ t, k: "text", id: idOf(record.target), n: describe(record.target), old: clip(record.oldValue), v: clip(record.target.data) });
      }
    }
  });
  const start = () => {
    mutations.observe(document, { subtree: true, childList: true, attributes: true, attributeOldValue: true, characterData: true, characterDataOldValue: true });
  };
  start();
  const observe = (type, handler) => {
    try {
      new PerformanceObserver((list) => list.getEntries().forEach(handler)).observe({ type, buffered: true });
    } catch (e) {}
  };
  observe("layout-shift", (entry) => {
    push({
      t: origin + entry.startTime,
      k: "shift",
      score: Math.round(entry.value * 10000) / 10000,
      input: entry.hadRecentInput,
      src: (entry.sources || []).map((s) => ({ n: describe(s.node), from: [s.previousRect.x, s.previousRect.y, s.previousRect.width, s.previousRect.height].map(Math.round), to: [s.currentRect.x, s.currentRect.y, s.currentRect.width, s.currentRect.height].map(Math.round) })),
    });
  });
  observe("long-animation-frame", (entry) => {
    push({
      t: origin + entry.startTime,
      k: "loaf",
      dur: Math.round(entry.duration),
      block: Math.round(entry.blockingDuration || 0),
      scripts: (entry.scripts || []).slice(0, 4).map((s) => clip((s.invoker || "") + " " + (s.sourceURL || "").split("/").pop() + ":" + (s.sourceFunctionName || "") + " " + Math.round(s.duration) + "ms", 120)),
    });
  });
  observe("paint", (entry) => push({ t: origin + entry.startTime, k: "paint", name: entry.name }));
  observe("largest-contentful-paint", (entry) => push({ t: origin + entry.startTime, k: "lcp", n: describe(entry.element), size: entry.size }));
  observe("event", (entry) => {
    if (entry.duration >= 100 && /^(click|pointerdown|pointerup|keydown|keyup|keypress|input|beforeinput|change|submit)$/.test(entry.name)) push({ t: origin + entry.startTime, k: "slow-input", name: entry.name, dur: Math.round(entry.duration), n: describe(entry.target) });
  });
  window.addEventListener("error", (e) => push({ k: "error", msg: clip(e.message, 200), src: clip((e.filename || "") + ":" + e.lineno, 120) }));
  window.addEventListener("unhandledrejection", (e) => push({ k: "error", msg: clip("unhandled rejection: " + (e.reason && (e.reason.stack || e.reason.message) || e.reason), 300) }));
  document.addEventListener("visibilitychange", () => push({ k: "visibility", v: document.visibilityState }));
  let last = 0;
  const tick = (ts) => {
    if (last && document.visibilityState === "visible" && ts - last > 50) push({ t: origin + ts, k: "frame-gap", dur: Math.round(ts - last) });
    last = ts;
    flush();
    requestAnimationFrame(tick);
  };
  requestAnimationFrame(tick);
  setInterval(flush, 250);
  push({ k: "install", url: location.href });
})();
