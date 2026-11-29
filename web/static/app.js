// noticeboard UI: live updates, lease countdowns and the detail panel.
// No inline scripts anywhere, so the page can forbid them (see the
// Content-Security-Policy the server sends).
(function () {
  "use strict";

  // Live updates: the server sends "change" after every board change, and
  // the board (and an open detail panel) reload their fragment.
  var live = document.getElementById("live");
  function connect() {
    var es = new EventSource("/events");
    es.addEventListener("open", function () { if (live) live.classList.add("on"); });
    es.addEventListener("change", function () {
      // The board and the projects overview both carry data-live. The
      // tokens page doesn't: a refresh would wipe a just-issued token.
      document.querySelectorAll("[data-live]").forEach(function (el) {
        htmx.trigger(el, "refresh");
      });
      var open = document.querySelector("#detail .detail-inner");
      if (open) htmx.trigger(open, "refresh");
    });
    es.addEventListener("error", function () {
      if (live) live.classList.remove("on");
      // EventSource retries by itself; nothing else to do.
    });
  }
  if (window.EventSource) connect();

  // Lease countdowns: "12 min left", updated every 30 seconds.
  function leaseText(iso) {
    var ms = Date.parse(iso) - Date.now();
    if (isNaN(ms)) return "";
    if (ms <= 0) return "lapsing";
    var min = Math.ceil(ms / 60000);
    return min >= 120 ? Math.round(min / 60) + " h left" : min + " min left";
  }
  function tick() {
    document.querySelectorAll("time.lease").forEach(function (el) {
      el.textContent = leaseText(el.getAttribute("datetime"));
    });
  }
  setInterval(tick, 30000);
  document.addEventListener("htmx:afterSwap", tick);

  // Closing the detail panel, and Copy buttons (data-copy="#id" copies
  // that element's text, for a just-issued token).
  document.addEventListener("click", function (e) {
    if (e.target.closest("[data-close-detail]")) {
      document.getElementById("detail").innerHTML = "";
    }
    var copy = e.target.closest("[data-copy]");
    if (copy) {
      var src = document.querySelector(copy.getAttribute("data-copy"));
      if (src && navigator.clipboard) {
        navigator.clipboard.writeText(src.textContent).then(function () {
          copy.textContent = "Copied";
        }, function () {
          copy.textContent = "Copy failed; select the text instead";
        });
      }
    }
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape") {
      var d = document.getElementById("detail");
      if (d) d.innerHTML = "";
    }
    // Enter on a focused card opens it, like a click.
    if (e.key === "Enter" && e.target.classList && e.target.classList.contains("card")) {
      e.target.click();
    }
  });

  // Drag-and-drop, with the browser's own drag events (no library).
  // A drop sends the same request as the detail panel's buttons, so the
  // board decides every move. The card isn't moved on the page first: if
  // the board refuses, it simply stays put and the panel says why. The
  // buttons stay for anyone not using a mouse.
  var dragged = null;

  function clearDropMarks() {
    document.querySelectorAll(".column.drop-ok, .column.drop-over").forEach(function (c) {
      c.classList.remove("drop-ok", "drop-over");
    });
  }

  function csrfHeaders() {
    try {
      return JSON.parse(document.body.getAttribute("hx-headers") || "{}");
    } catch (err) {
      return {};
    }
  }

  document.addEventListener("dragstart", function (e) {
    var card = e.target.closest && e.target.closest(".card[draggable]");
    if (!card) return;
    dragged = card;
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", card.dataset.id);
    // Highlight the columns this card may go to.
    var ok = (card.dataset.drop || "").split(" ");
    document.querySelectorAll(".column[data-status]").forEach(function (c) {
      if (ok.indexOf(c.dataset.status) >= 0) c.classList.add("drop-ok");
    });
  });

  document.addEventListener("dragend", function () {
    dragged = null;
    clearDropMarks();
  });

  document.addEventListener("dragover", function (e) {
    var col = dragged && e.target.closest && e.target.closest(".column[data-status]");
    if (!col) return;
    // Any column accepts the drop, so a move the board refuses comes back
    // with its reason instead of silently doing nothing.
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    if (!col.classList.contains("drop-over")) {
      clearOver();
      col.classList.add("drop-over");
    }
  });

  function clearOver() {
    document.querySelectorAll(".column.drop-over").forEach(function (c) { c.classList.remove("drop-over"); });
  }

  document.addEventListener("drop", function (e) {
    var col = dragged && e.target.closest && e.target.closest(".column[data-status]");
    if (!col) return;
    e.preventDefault();
    var card = dragged, to = col.dataset.status, from = card.dataset.status;
    dragged = null;
    clearDropMarks();
    if (to === from) return;

    var id = card.dataset.id;
    if (from === "open" && to === "claimed") {
      // A claim needs an agent: open the card at its Assign form.
      htmx.ajax("GET", "/b/" + encodeURIComponent(id), { target: "#detail" }).then(function () {
        var input = document.querySelector('#detail input[name="agent"]');
        if (input) input.focus();
      });
      return;
    }
    htmx.ajax("POST", "/b/" + encodeURIComponent(id) + "/act", {
      target: "#detail",
      headers: csrfHeaders(),
      values: { to: to, version: card.dataset.version, drag: "1" }
    }).then(function () {
      // A move that worked answers with no content; refresh now rather
      // than wait for the live update.
      document.querySelectorAll("[data-live]").forEach(function (el) { htmx.trigger(el, "refresh"); });
    });
  });
})();
