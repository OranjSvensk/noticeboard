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
})();
