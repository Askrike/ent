(() => {
  if (window.__redrawInstalled) return;
  window.__redrawInstalled = true;
  const send = window.__redraw;
  if (typeof send !== "function") return;
  const ignoreSelector = window.__redrawIgnore || ".xterm-rows, .xterm-helper-textarea, .xterm-accessibility";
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
  const relativeTime = /\b\d+(?:[.,]\d+)?\s*(?:ms|s|secs?|seconds?|m|mins?|minutes?|h|hrs?|hours?|d|days?|w|wks?|weeks?|mo|months?|y|yrs?|years?)\b/gi;
  const clockTime = /\b\d{1,2}:\d{2}(?::\d{2})?(?:\s?[ap]\.?m\.?)?/gi;
  const normalizeText = (text) =>
    String(text || "")
      .replace(/[⠀-⣿◜-◥▖-▟]/g, "")
      .replace(clockTime, "#:#")
      .replace(relativeTime, "#t")
      .replace(/\s+/g, " ")
      .trim();
  const visibleText = (el) => {
    const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    let text = "";
    for (let node = walker.nextNode(); node && text.length < 400; node = walker.nextNode()) {
      const parent = node.parentElement;
      if (!parent) continue;
      const hidden = parent.closest("svg, style, script, [aria-hidden=true]");
      if (hidden && hidden !== el && el.contains(hidden)) continue;
      text += " " + node.data;
    }
    return normalizeText(text);
  };
  const shown = (el) => {
    const r = el.getBoundingClientRect();
    if (r.width === 0 && r.height === 0) return false;
    const s = getComputedStyle(el);
    return s.visibility !== "hidden" && s.display !== "none" && s.opacity !== "0";
  };
  const stateAttributes = ["data-state", "data-status", "data-visible", "data-from", "data-problem", "data-busy", "data-tone", "data-transitional", "aria-busy", "aria-expanded", "aria-pressed", "aria-selected", "aria-checked"];
  const describeState = (el) => {
    const d = { tag: el.localName };
    const role = el.getAttribute("role");
    if (role) d.role = role;
    const label = el.getAttribute("aria-label");
    if (label) d.label = normalizeText(label);
    const title = el.getAttribute("title");
    if (title && title.length <= 40) d.title = normalizeText(title);
    const tone = typeof el.className === "string" && el.className.match(/\btone-([\w-]+)/);
    if (tone) d.tone = tone[1];
    for (const name of stateAttributes) {
      if (el.hasAttribute(name)) d[name.replace(/^(data|aria)-/, "")] = el.getAttribute(name) || "yes";
    }
    if (el.disabled || el.getAttribute("aria-disabled") === "true") d.disabled = true;
    if (el.placeholder) d.placeholder = normalizeText(el.placeholder);
    if ("value" in el && (el.localName === "textarea" || el.localName === "input")) d.valueLength = String(el.value || "").length;
    if (el.querySelector(".spin, .spinner, [class*=spinner]") || el.matches(".spin")) d.spinner = true;
    if (document.activeElement === el) d.focused = true;
    const text = visibleText(el);
    if (text) d.text = text.length > 120 ? text.slice(0, 120) + "…" : text;
    return d;
  };
  const probeList = () => (Array.isArray(window.__redrawProbes) ? window.__redrawProbes : []);
  const computeState = () => {
    const sig = { url: [{ tag: "location", path: location.pathname }] };
    for (const probe of probeList()) {
      let found;
      try {
        found = [...document.querySelectorAll(probe.selector)].filter(shown);
      } catch (e) {
        continue;
      }
      if (probe.tail > 0) found = found.slice(-probe.tail);
      else found = found.slice(0, 20);
      if (found.length) sig[probe.name] = found.map(describeState);
    }
    return sig;
  };
  let lastState = "";
  let statePending = false;
  const recordState = () => {
    statePending = false;
    let sig;
    try {
      sig = computeState();
    } catch (e) {
      return;
    }
    const encoded = JSON.stringify(sig);
    if (encoded === lastState) return;
    lastState = encoded;
    push({ k: "state", sig });
  };
  const scheduleState = () => {
    if (statePending || window.top !== window) return;
    statePending = true;
    if (document.visibilityState === "visible") requestAnimationFrame(recordState);
    else setTimeout(recordState, 0);
  };
  window.__redrawScheduleState = scheduleState;
  if (window.top === window) new MutationObserver(scheduleState).observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
  if (window.top === window) {
    for (const type of ["input", "focusin", "focusout", "scroll", "resize", "transitionend", "animationend"]) window.addEventListener(type, scheduleState, true);
    setInterval(scheduleState, 500);
  }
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
