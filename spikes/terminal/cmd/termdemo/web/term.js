// termdemo page: one xterm.js terminal, SSE for output, POST for input.
(function () {
  "use strict";
  const csrf = document.querySelector('meta[name="csrf"]').content;
  const statusEl = document.getElementById("status");
  const logEl = document.getElementById("log");
  const violationsEl = document.getElementById("violations");

  // Count and show every CSP refusal, so the spike can read them off the page.
  let violations = 0;
  document.addEventListener("securitypolicyviolation", (e) => {
    violations++;
    violationsEl.textContent = String(violations);
    logEl.textContent += `CSP blocked ${e.effectiveDirective}: ${e.blockedURI || "inline"} ${e.sample || ""}\n`;
  });

  const term = new Terminal({ cursorBlink: true, fontFamily: "Cascadia Mono, Consolas, monospace", fontSize: 14 });
  const fit = new FitAddon.FitAddon();
  term.loadAddon(fit);
  term.open(document.getElementById("term"));
  fit.fit();
  term.focus();

  // Keystrokes: batched for a few milliseconds, and sent one request at a
  // time. Two fetches in flight can arrive out of order, which would
  // scramble what was typed.
  let chain = Promise.resolve();
  let pending = "";
  let timer = null;
  function post(path, body, type) {
    chain = chain.then(() =>
      fetch(path, { method: "POST", headers: { "X-CSRF-Token": csrf, "Content-Type": type }, body })
        .then((r) => { if (!r.ok) logEl.textContent += `${path}: ${r.status}\n`; })
        .catch((err) => { logEl.textContent += `${path}: ${err}\n`; }));
  }
  function flush() {
    timer = null;
    const b = pending;
    pending = "";
    post("/in", b, "application/octet-stream");
  }
  term.onData((d) => {
    pending += d;
    if (!timer) timer = setTimeout(flush, 5);
  });

  let open = false;
  term.onResize(({ cols, rows }) => {
    if (open) post("/resize", JSON.stringify({ cols, rows }), "application/json");
  });
  new ResizeObserver(() => fit.fit()).observe(document.getElementById("term"));

  // Output: base64 chunks, written as bytes so split characters rejoin.
  const q = new URLSearchParams({ csrf, cols: term.cols, rows: term.rows });
  const es = new EventSource("/out?" + q);
  es.onopen = () => { open = true; statusEl.textContent = `running (${term.cols}x${term.rows})`; };
  es.onmessage = (e) => {
    const bin = atob(e.data);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
    term.write(bytes);
  };
  es.addEventListener("exit", (e) => {
    open = false;
    statusEl.textContent = `exited with code ${e.data}`;
    term.write(`\r\n[program exited with code ${e.data}]\r\n`);
    es.close();
  });
  // No automatic reconnect: that would start a fresh program each time.
  es.onerror = () => { if (es.readyState !== EventSource.CLOSED) { es.close(); statusEl.textContent = "disconnected"; open = false; } };
})();
