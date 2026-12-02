// All page behaviour lives in this file: the CSP allows no inline script.
"use strict";

// The toast: a success fades after five seconds; an error stays. The ×
// closes either.
(function () {
  var toast = document.getElementById("vq-toast");
  if (!toast) {
    return;
  }
  function close() {
    toast.classList.add("opacity-0");
    setTimeout(function () { toast.remove(); }, 600);
  }
  var btn = toast.querySelector("[data-toast-close]");
  if (btn) {
    btn.addEventListener("click", close);
  }
  if (!toast.hasAttribute("data-sticky")) {
    setTimeout(close, 5000);
  }
})();

// A page that answers a POST it must never repeat (the one showing a new
// API token) carries data-replace-url: its history entry becomes a GET of
// that address, so a refresh or a return to it doesn't offer to resubmit.
(function () {
  var el = document.querySelector("[data-replace-url]");
  if (el && window.history && window.history.replaceState) {
    window.history.replaceState(null, "", el.getAttribute("data-replace-url"));
  }
})();

// A bookmark of a project's settings with an old #anchor (the settings were
// one long page) is replaced by the page that holds that section (AA-R12).
(function () {
  var m = /^\/p\/([^/]+)\/settings\/?$/.exec(window.location.pathname);
  var pages = {
    workflow: "workflow", repository: "repository", tags: "tags", links: "links",
    statuses: "statuses", milestones: "milestones", icon: "", key: "", archive: "archive"
  };
  var h = window.location.hash.replace(/^#/, "").toLowerCase();
  if (m && Object.prototype.hasOwnProperty.call(pages, h) && pages[h] !== "") {
    window.location.replace("/p/" + m[1] + "/settings/" + pages[h]);
  }
})();

// vqToast shows an error toast for a failure the page sees itself (an
// upload, a board drop), cloned from the Shell's #vq-toast-template. With
// href (a path on this site) and label it carries a link, as a created
// ticket's "Open".
window.vqToast = function (message, ok, href, label) {
  var tpl = document.getElementById(ok ? "vq-toast-ok-template" : "vq-toast-template");
  if (!tpl) {
    return;
  }
  var old = document.getElementById("vq-toast");
  if (old) {
    old.remove();
  }
  var el = tpl.content.firstElementChild.cloneNode(true);
  el.id = "vq-toast";
  el.querySelector("[data-toast-message]").textContent = message;
  var link = el.querySelector("[data-toast-link]");
  if (link && href && label && href.charAt(0) === "/" && href.charAt(1) !== "/") {
    link.setAttribute("href", href);
    link.textContent = label;
    link.hidden = false;
  }
  var btn = el.querySelector("[data-toast-close]");
  if (btn) {
    btn.addEventListener("click", function () { el.remove(); });
  }
  document.body.appendChild(el);
  if (ok) {
    setTimeout(function () {
      el.classList.add("opacity-0");
      setTimeout(function () { el.remove(); }, 600);
    }, 5000);
  }
};

// A sign-in that ended (hosted mode, VAQ-267: Sign out of every browser, a
// password change, the idle timeout) leaves an open page whose requests the
// gate refuses: an htmx or JSON request gets 401, any other fetch is sent
// on to /signin. vqSignedOut takes a status, a fetch Response or an
// XMLHttpRequest; when it shows the sign-in ended it sends the browser to
// the sign-in page with this page as next (once, however many requests
// fail) and answers true. No page keeps a draft across a navigation, so
// what was typed is not kept. Local mode has no sign-in: neither answer
// ever comes, and nothing changes there.
(function () {
  var leaving = false;
  function pathOf(u) {
    try {
      return new URL(u, window.location.href).pathname;
    } catch (e) {
      return "";
    }
  }
  window.vqSignedOut = function (res) {
    if (res === null || res === undefined) {
      return false;
    }
    var status = typeof res === "number" ? res : res.status;
    var final = typeof res === "object" ? (res.responseURL || (res.redirected ? res.url : "")) : "";
    var ended = status === 401 || (final !== "" && pathOf(final) === "/signin" && window.location.pathname !== "/signin");
    if (!ended) {
      return false;
    }
    if (!leaving) {
      leaving = true;
      window.location.assign("/signin?next=" + encodeURIComponent(window.location.pathname + window.location.search));
    }
    return true;
  };
  // Every htmx request: the swap is stopped, so nothing half-answered
  // lands while the page leaves.
  function htmxSignedOut(ev) {
    if (ev.detail && ev.detail.xhr && window.vqSignedOut(ev.detail.xhr)) {
      ev.detail.shouldSwap = false;
    }
  }
  document.addEventListener("htmx:beforeSwap", htmxSignedOut, true);
  document.addEventListener("htmx:responseError", htmxSignedOut, true);
})();

// Work this (VAQ-232): Copy ([data-copy]) puts its [data-work-this]'s
// line ([data-work-line]) on the clipboard and says "Copied."; when the
// clipboard is refused or missing it selects the line instead, with no
// error, so the owner can copy it by hand. Without JS the line is plain
// selectable text.
window.vqCopyWork = function (box) {
  var line = box ? box.querySelector("[data-work-line]") : null;
  if (!line) {
    return false;
  }
  var text = line.textContent;
  function select() {
    var sel = window.getSelection ? window.getSelection() : null;
    if (!sel) {
      return;
    }
    var range = document.createRange();
    range.selectNodeContents(line);
    sel.removeAllRanges();
    sel.addRange(range);
  }
  var clip = navigator.clipboard;
  if (!clip || !clip.writeText) {
    select();
    return true;
  }
  var done;
  try {
    done = clip.writeText(text);
  } catch (e) {
    select();
    return true;
  }
  Promise.resolve(done).then(function () {
    window.vqToast("Copied.", true);
  }, select);
  return true;
};
document.addEventListener("click", function (ev) {
  var btn = ev.target.closest ? ev.target.closest("[data-copy]") : null;
  if (btn) {
    ev.preventDefault();
    window.vqCopyWork(btn.closest("[data-work-this]"));
  }
});

// vq:toast (an HX-Trigger or HX-Trigger-After-Settle with {"message": …})
// shows a plain notice for an answer an htmx part can't redirect with
// (VAQ-222, a save on a ticket someone else claims), or with "error": true
// the error toast (a stale save in place, VAQ-173).
document.body.addEventListener("vq:toast", function (e) {
  if (e.detail && e.detail.message) {
    window.vqToast(e.detail.message, !e.detail.error);
  }
});

// vqEditing is whether the owner is at work in el: a field in it has the
// focus, or one holds unsent text (a note being typed). Swapping el would
// lose that, so a live refresh waits (busy, below), and so does a late
// inbox answer's (VAQ-219).
window.vqEditing = function (el) {
  var active = document.activeElement;
  // A list row's select box (VAQ-179) isn't text being typed: a refresh
  // carries the selection over, so it never holds one.
  if (active && el.contains(active) && active.matches("input, textarea, select, [contenteditable]") && !active.matches("[data-select]")) {
    return true;
  }
  var fields = el.querySelectorAll("input:not([data-select]), textarea");
  for (var i = 0; i < fields.length; i++) {
    var f = fields[i];
    if (f.type === "checkbox" || f.type === "radio") {
      if (f.checked !== f.defaultChecked) {
        return true;
      }
    } else if (f.type !== "hidden" && f.value !== f.defaultValue) {
      return true;
    }
  }
  return false;
};

// The board: every [data-board-column] list is a Sortable in one group, so
// cards drag within and between columns. A drop posts the card's new
// status and neighbours (by ticket key) through htmx, which swaps in the
// board the server renders back. window.vqDragging is true mid-drag, so a
// live refresh can wait (see the stream handler), and so does a drop's
// answer: a board that arrives mid-drag isn't swapped in under the card;
// when that drag ends without a move the board is fetched afresh, and when
// it ends in a move that drop's answer is the latest. A drop that fails
// (an error answer, or no answer) puts its own card back, says so and
// fetches the board again. Each drop's request carries a number in a
// Vaquero-Drop header, and where its card came from is remembered under that
// number, so when two drops overlap the failed one's card is the one put
// back.
window.vqDragging = false;
(function () {
  function key(el) {
    return el && el.dataset ? el.dataset.card || "" : "";
  }
  var deferred = false; // a board answer was held back mid-drag
  var drops = {}; // drop number → {item, from, index}: where its card came from
  var dropSeq = 0;
  function dropOf(ev) {
    var cfg = ev.detail && ev.detail.requestConfig;
    var n = cfg && cfg.headers ? Number(cfg.headers["Vaquero-Drop"]) : NaN;
    return isNaN(n) ? 0 : n;
  }
  function refreshBoard() {
    var board = document.getElementById("board");
    if (board && window.htmx) {
      window.htmx.trigger(board, "vq:change");
    }
  }
  function isDrop(ev) {
    var cfg = ev.detail && ev.detail.requestConfig;
    return !!cfg && cfg.verb === "post" && /^\/t\/[^/]+\/move$/.test(cfg.path || "");
  }
  document.body.addEventListener("htmx:beforeSwap", function (ev) {
    var target = ev.detail && ev.detail.target;
    if (target && target.id === "board" && window.vqDragging && ev.detail.shouldSwap) {
      ev.detail.shouldSwap = false;
      deferred = true;
    }
  });
  function dropFailed(ev) {
    if (!isDrop(ev)) {
      return;
    }
    var n = dropOf(ev);
    var d = drops[n];
    delete drops[n];
    if (d && d.item.isConnected && !window.vqDragging) {
      // Out first, so the index counts the list as it was before the drag
      // (an upward move in one column would otherwise land one too low).
      d.item.remove();
      d.from.insertBefore(d.item, d.from.children[d.index] || null);
    }
    window.vqToast("The card couldn't be moved. Try again.");
    refreshBoard();
  }
  document.body.addEventListener("htmx:responseError", dropFailed);
  document.body.addEventListener("htmx:sendError", dropFailed);
  // A drop that succeeded answers with the whole board, so it and every
  // earlier drop (including one htmx dropped from its queue) are settled.
  document.body.addEventListener("htmx:afterRequest", function (ev) {
    if (!isDrop(ev) || !ev.detail.successful) {
      return;
    }
    var n = dropOf(ev);
    Object.keys(drops).forEach(function (k) {
      if (Number(k) <= n) {
        delete drops[k];
      }
    });
  });
  function init(root) {
    if (!window.Sortable || !window.htmx) {
      return;
    }
    root.querySelectorAll("[data-board-column]").forEach(function (list) {
      if (list.dataset.sortable) {
        return;
      }
      list.dataset.sortable = "1";
      window.Sortable.create(list, {
        group: "board",
        animation: 150,
        // Pointer-event dragging rather than native HTML5 drag and drop:
        // consistent across browsers and touch, and drivable in tests.
        forceFallback: true,
        draggable: "[data-card]",
        onStart: function () {
          window.vqDragging = true;
        },
        onEnd: function (ev) {
          window.vqDragging = false;
          if (ev.from === ev.to && ev.oldIndex === ev.newIndex) {
            if (deferred) {
              deferred = false;
              refreshBoard();
            }
            document.dispatchEvent(new CustomEvent("vq:dragend"));
            return;
          }
          deferred = false; // this drop's answer will be the latest board
          dropSeq += 1;
          drops[dropSeq] = { item: ev.item, from: ev.from, index: ev.oldIndex };
          var board = document.getElementById("board");
          var before = key(ev.item.previousElementSibling);
          var after = key(ev.item.nextElementSibling);
          // At the foot of a capped column the card would land past the
          // cut and vanish; it takes the last place shown instead, just
          // above the card that held it (VAQ-367).
          if (ev.to.hasAttribute("data-capped") && !after && before) {
            after = before;
            before = "";
          }
          window.htmx.ajax("POST", "/t/" + key(ev.item) + "/move", {
            target: "#board",
            swap: "outerHTML",
            headers: { "Vaquero-Drop": String(dropSeq) },
            values: {
              status: ev.to.dataset.status,
              before: before,
              after: after,
              filter: board ? board.dataset.filter : "",
            },
          });
          document.dispatchEvent(new CustomEvent("vq:dragend"));
        },
      });
    });
  }
  init(document);
  document.body.addEventListener("htmx:afterSettle", function () {
    init(document);
  });
})();

// A target replaced while its request was on its way (the final review's
// I1). htmx resolves hx-target when a request is sent, and swaps the
// answer into that element even when a live refresh has replaced it since
// (a chip saved while the head refreshes, Edit plan while #plan does, two
// Commits loads at once): the answer would be lost, or the swap would
// throw. htmx sends beforeSwap to the target itself, and a detached one
// doesn't bubble to the page, so each target gets a listener when its
// first request is sent. Its answer goes to the live element with the
// same id, sent through the page's beforeSwap listeners again (so a live
// refresh still asks the busy rule there, and the strip keeps its cells);
// any other answer waits while the live copy is busy (the same rule,
// window.vqBusy, else window.vqEditing on a page with no live part), and
// that part refreshes later. With no live copy
// nothing is swapped. Decision cards keep their own rule (below).
(function () {
  function guard(ev) {
    var old = ev.currentTarget;
    var d = ev.detail || {};
    if (ev.target !== old || old.isConnected || !d.shouldSwap) {
      return;
    }
    var live = old.id ? document.getElementById(old.id) : null;
    if (!live) {
      d.shouldSwap = false;
      return;
    }
    var trig = d.requestConfig && d.requestConfig.triggeringEvent;
    var held = window.vqBusy || window.vqEditing;
    if (!(trig && trig.type === "vq:change") && held(live)) {
      d.shouldSwap = false;
      if (live.hasAttribute("data-live")) {
        live.dataset.vqDeferred = "1";
      }
      return;
    }
    d.target = live;
    d.elt = live;
    live.dispatchEvent(new CustomEvent("htmx:beforeSwap", { bubbles: true, cancelable: true, detail: d }));
  }
  document.addEventListener("htmx:beforeRequest", function (ev) {
    var t = ev.detail && ev.detail.target;
    if (!t || !t.id || t.vqGuarded || (t.closest && t.closest("[data-decision]"))) {
      return;
    }
    t.vqGuarded = true;
    t.addEventListener("htmx:beforeSwap", guard);
  }, true);
})();

// Leaving the page (VAQ-281): a form that posts for real (a delete, say) is
// about to navigate to its own redirect. The delete's event also triggers a
// live refresh, and the refresh of an object the delete just removed answers
// with a reload, which would land the owner somewhere else than the delete
// sends them. From the submit on, no live refresh is sent and the answer to
// one already out is dropped, until the page is gone (or 5 s pass, should
// the post never navigate). A form that only closes a dialog
// (method="dialog", or a formmethod="dialog" button) never navigates, so
// it sets nothing.
(function () {
  var leaving = false;
  var timer = 0;
  function live(ev) {
    var cfg = ev.detail && ev.detail.requestConfig;
    var trig = cfg && cfg.triggeringEvent;
    return !!trig && trig.type === "vq:change";
  }
  document.addEventListener("submit", function (ev) {
    if (ev.defaultPrevented) { return; } // htmx's own, or the confirm dialog's first pass
    var sub = ev.submitter;
    var method = sub && sub.hasAttribute("formmethod") ? sub.getAttribute("formmethod") : ev.target.getAttribute("method");
    if ((method || "").toLowerCase() === "dialog") { return; } // closes a dialog, never navigates
    leaving = true;
    clearTimeout(timer);
    timer = setTimeout(function () { leaving = false; }, 5000);
  });
  window.addEventListener("pageshow", function () { leaving = false; });
  document.body.addEventListener("htmx:beforeRequest", function (ev) {
    if (leaving && live(ev)) { ev.preventDefault(); }
  });
  document.body.addEventListener("htmx:beforeOnLoad", function (ev) {
    if (leaving && live(ev)) { ev.preventDefault(); }
  });
})();

// Live updates. One EventSource per tab (not per page part) listens to
// /events/stream; on "change" every [data-live] element gets a vq:change
// event, which its hx-trigger turns into a refresh. The stream opens from
// the event sequence the page was rendered at (the body's data-event-seq,
// sent as ?since=), and each change carries its sequence as the event id,
// so the server announces at once anything the page missed: before the
// stream connected, while the server restarted (the browser reconnects
// with Last-Event-ID) or while the tab was hidden. A hidden tab closes its
// stream, since browsers allow only six connections to one host, and
// reopens it from the last sequence it saw when shown again. A refresh of
// #board waits while a card is being dragged.
(function () {
  if (!document.querySelector("[data-live], [data-live-mcp]") || !window.EventSource || !window.htmx) {
    return;
  }
  var source = null;
  var pending = false;
  var seen = document.body.getAttribute("data-event-seq") || "";
  function refresh() {
    document.querySelectorAll("[data-live]").forEach(function (el) {
      if (el.id === "board" && window.vqDragging) {
        pending = true;
        return;
      }
      if (busy(el)) {
        el.dataset.vqDeferred = "1";
        return;
      }
      delete el.dataset.vqDeferred;
      window.htmx.trigger(el, "vq:change");
    });
  }
  // A live part is busy, and its refresh waits, while swapping it would
  // cost the owner something: a field in it has focus or holds unsent text
  // (a note being typed), a pointer is down anywhere on the page (a click
  // between press and release must land on the same button, and a part
  // swapped above it would move that button away, so the click is lost),
  // focus is in a refusal it
  // shows (data-hold), or the confirm dialog is open (its form may be in
  // the part). A busy part is flagged once
  // (data-vq-deferred), with no listener per skip; one document-level
  // check refreshes the flagged parts when they are no longer busy.
  var pointerDown = false;
  window.vqBusy = function (el) { return busy(el); };
  function busy(el) {
    var confirm = document.getElementById("vq-confirm");
    if (confirm && confirm.open) {
      return true;
    }
    // Quick create's dialog holds the live parts under it as well (VAQ-177).
    var create = document.getElementById("vq-create");
    if (create && create.open) {
      return true;
    }
    var pal = document.getElementById("vq-palette");
    if (pal && pal.open) {
      return true; // the command palette holds the live parts too (VAQ-177)
    }
    if (pointerDown) {
      return true;
    }
    // A menu open in it (the ticket page's "…" menu, a filter menu) would
    // close under the owner.
    if (el.querySelector("details[data-menu][open]")) {
      return true;
    }
    // The list's bulk bar sits outside the list: while one of its menus is
    // open or a tag is being typed, a refresh of the list waits (VAQ-179).
    if (el.id === "list" && window.vqBulkHolds && window.vqBulkHolds()) {
      return true;
    }
    // An open plan editor (VAQ-175) stays until it is saved or cancelled,
    // even when nothing is typed in it yet.
    if (el.querySelector("[data-plan-form]")) {
      return true;
    }
    // A refusal shown in place (an inbox card) waits to be read: the part
    // holds while focus is in it.
    var active = document.activeElement;
    if (active && el.contains(active) && active.closest("[data-hold]")) {
      return true;
    }
    if (window.vqEditing(el)) {
      return true;
    }
    // The parts a refresh also swaps out of band (the ticket head's tab
    // counts, Work log, References and Links, V-R37) hold it the same way,
    // and so does an open Add reference or Add link form in them.
    var oob = el.getAttribute("hx-select-oob");
    if (oob) {
      var ids = oob.split(",");
      for (var i = 0; i < ids.length; i++) {
        var part = document.querySelector(ids[i].split(":")[0].trim());
        if (part && (part.querySelector("details[data-ref-add][open], details[data-link-add][open]") || window.vqEditing(part))) {
          return true;
        }
      }
    }
    return false;
  }
  // A refresh sent while its part was idle can come back after the owner
  // started typing in it (a note opened just after an answer). The busy
  // rule is asked again before the swap: a busy part keeps what it shows
  // and is flagged, so the recheck below refreshes it later.
  document.body.addEventListener("htmx:beforeSwap", function (ev) {
    var d = ev.detail || {};
    var trig = d.requestConfig && d.requestConfig.triggeringEvent;
    var el = d.elt;
    if (!trig || trig.type !== "vq:change" || !el || !el.hasAttribute || !el.hasAttribute("data-live")) {
      return;
    }
    if (busy(el)) {
      d.shouldSwap = false;
      el.dataset.vqDeferred = "1";
    }
  });
  function recheck() {
    if (!document.hasFocus()) {
      return;
    }
    document.querySelectorAll("[data-live][data-vq-deferred]").forEach(function (el) {
      if (!busy(el)) {
        delete el.dataset.vqDeferred;
        window.htmx.trigger(el, "vq:change");
      }
    });
  }
  function recheckSoon() {
    setTimeout(recheck, 0); // after focus has moved to its new element
  }
  document.addEventListener("focusout", recheckSoon);
  document.addEventListener("toggle", recheckSoon, true); // a menu closed
  document.addEventListener("input", recheckSoon);
  window.addEventListener("focus", recheckSoon);
  document.addEventListener("pointerdown", function () {
    pointerDown = true;
  }, true);
  // Let go (or the window left mid-press), the parts held meanwhile
  // refresh, after the click the release makes. A press that opens the
  // context menu may never see its release, so the menu lets go too.
  ["pointerup", "pointercancel", "contextmenu"].forEach(function (name) {
    document.addEventListener(name, function () {
      pointerDown = false;
      recheckSoon();
    }, true);
  });
  window.addEventListener("blur", function () {
    pointerDown = false;
  });
  var confirmDialog = document.getElementById("vq-confirm");
  if (confirmDialog) {
    confirmDialog.addEventListener("close", recheckSoon);
  }
  var createDialog = document.getElementById("vq-create");
  if (createDialog) {
    createDialog.addEventListener("close", recheckSoon);
  }
  var paletteDialog = document.getElementById("vq-palette");
  if (paletteDialog) {
    paletteDialog.addEventListener("close", recheckSoon);
  }
  // A write answered in place (a decision card) asks for a refresh with
  // HX-Trigger-After-Settle vq:refresh on the body, once its card has
  // gone, through the same busy rule as the stream's, so a note typed
  // elsewhere on the page waits and the answered card's own note doesn't.
  document.body.addEventListener("vq:refresh", refresh);
  // A session change that wrote no event ("sessions", ruling Z-R5)
  // refreshes only the parts that show sessions ([data-live-sessions]),
  // through the same busy rule. The sidebar's Now group is drawn only
  // while a session is live: when it is absent, it is fetched and put
  // before the Projects heading (an empty answer adds nothing).
  var nowPending = false;
  function refreshSessions() {
    document.querySelectorAll("[data-live-sessions]").forEach(function (el) {
      if (busy(el)) {
        el.dataset.vqDeferred = "1";
        return;
      }
      delete el.dataset.vqDeferred;
      window.htmx.trigger(el, "vq:change");
    });
    var heading = document.querySelector("#vq-sidebar > h2");
    if (!heading || document.getElementById("vq-now") || nowPending) {
      return;
    }
    nowPending = true;
    window.htmx.ajax("GET", "/now/fragment", { target: heading, swap: "beforebegin" }).then(
      function () { nowPending = false; },
      function () { nowPending = false; }
    );
  }
  // MCP calls refresh only the parts that follow them (the MCP activity page).
  function refreshMCP() {
    document.querySelectorAll("[data-live-mcp]").forEach(function (el) {
      window.htmx.trigger(el, "vq:mcp");
    });
  }
  function open() {
    if (source) {
      return;
    }
    source = new EventSource("/events/stream" + (seen ? "?since=" + encodeURIComponent(seen) : ""));
    source.addEventListener("change", function (ev) {
      if (ev.lastEventId) {
        seen = ev.lastEventId;
      }
      refresh();
    });
    source.addEventListener("sessions", refreshSessions);
    source.addEventListener("mcp", refreshMCP);
    window.vqStream = source;
  }
  function close() {
    if (source) {
      source.close();
      source = null;
      window.vqStream = null;
    }
  }
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) {
      close();
    } else {
      // The stream reopens from the last sequence seen and announces
      // anything missed while hidden; without one, refresh to be sure.
      // Sessions live outside the sequence (a hook or a wait writes no
      // event), so the stream can't announce what they did meanwhile:
      // ask for them again.
      if (!seen) {
        refresh();
      }
      open();
      refreshMCP();
      refreshSessions();
    }
  });
  window.addEventListener("pagehide", close);
  document.addEventListener("vq:dragend", function () {
    if (pending) {
      pending = false;
      refresh();
    }
  });
  if (!document.hidden) {
    open();
  }
})();

// A board refresh replaces #board: rails that were open stay open, and the
// columns keep their sideways scroll.
(function () {
  var openRails = null;
  var scroll = 0;
  document.body.addEventListener("htmx:beforeSwap", function (ev) {
    var target = ev.detail && ev.detail.target;
    if (!target || target.id !== "board" || !ev.detail.shouldSwap) {
      return;
    }
    openRails = Array.prototype.map.call(target.querySelectorAll("details[data-rail][open]"), function (d) {
      return d.dataset.rail;
    });
    var cols = target.querySelector("[data-board-scroll]");
    scroll = cols ? cols.scrollLeft : 0;
  });
  document.body.addEventListener("htmx:afterSettle", function () {
    var board = document.getElementById("board");
    if (!board || openRails === null) {
      return;
    }
    openRails.forEach(function (id) {
      var d = board.querySelector('details[data-rail="' + id + '"]');
      if (d) {
        d.open = true;
      }
    });
    var cols = board.querySelector("[data-board-scroll]");
    if (cols) {
      cols.scrollLeft = scroll;
    }
    openRails = null;
  });
})();

// Confirm before a destructive post: a form carrying data-confirm="question"
// (or a submit button carrying it) opens the Shell's #vq-confirm dialog instead of posting. Its confirm
// button takes the label of the button that submitted the form; Cancel,
// Escape or a click on the backdrop close it and nothing is posted; confirm
// submits the original form, with its original submitter. Without this
// script the form posts directly. window.vqAsk(question, okLabel,
// onConfirm) asks in the same dialog with no form (AD-R14): onConfirm runs
// on confirm, nothing on Cancel, Escape or the backdrop, and the focus goes
// back where it was.
(function () {
  var dialog = document.getElementById("vq-confirm");
  if (!dialog) {
    return;
  }
  var message = dialog.querySelector("[data-confirm-message]");
  var ok = dialog.querySelector("[data-confirm-ok]");
  var cancel = dialog.querySelector("[data-confirm-cancel]");
  var pending = null;
  // Capture, and stop the submit there, so a form that posts with htmx
  // (an inbox card's Withdraw) asks too: htmx's own listener on the form
  // runs only for the confirmed submit.
  document.addEventListener("submit", function (ev) {
    var form = ev.target;
    if (!form.matches || !form.matches("form")) {
      return;
    }
    // The question is the submitter's own data-confirm (a form with several
    // buttons, one of which removes something), else the form's.
    var submitter = ev.submitter || null;
    var question = (submitter && submitter.dataset && submitter.dataset.confirm) || form.dataset.confirm;
    if (!question) {
      return;
    }
    if (form.dataset.confirmed === "1") {
      delete form.dataset.confirmed;
      return; // confirmed: let it post
    }
    ev.preventDefault();
    ev.stopPropagation();
    pending = { form: form, submitter: submitter };
    message.textContent = question;
    var label = submitter ? submitter.textContent.trim() : "";
    ok.textContent = label || "Confirm";
    dialog.showModal();
    cancel.focus();
  }, true);
  window.vqAsk = function (question, okLabel, onConfirm) {
    if (dialog.open) {
      return;
    }
    pending = { ask: onConfirm, back: document.activeElement };
    message.textContent = question;
    ok.textContent = okLabel || "Confirm";
    dialog.showModal();
    cancel.focus();
  };
  cancel.addEventListener("click", function () { dialog.close(); });
  dialog.addEventListener("click", function (ev) {
    if (ev.target !== dialog) {
      return;
    }
    // The dialog's own padding is the dialog too: close only for a click
    // outside its box, on the backdrop.
    var r = dialog.getBoundingClientRect();
    if (ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom) {
      dialog.close();
    }
  });
  dialog.addEventListener("close", function () {
    // The close event comes a task after close(): when a new question has
    // reopened the dialog since, this one is stale and must leave it be.
    if (dialog.open) {
      return;
    }
    var p = pending;
    pending = null;
    var back = p && (p.submitter || p.back);
    if (back && back.isConnected && back !== document.body) {
      back.focus({ preventScroll: true });
    }
  });
  ok.addEventListener("click", function () {
    var p = pending;
    pending = null;
    dialog.close();
    if (!p) {
      return;
    }
    if (p.ask) {
      p.ask();
      return;
    }
    var form = p.form;
    var submitter = p.submitter;
    if (!form.isConnected) {
      // A live refresh swapped the form out: submit its replacement, found
      // by its action, with the same button.
      var action = form.getAttribute("action");
      var again = action ? document.querySelector((form.hasAttribute("data-confirm") ? "form[data-confirm]" : "form") + '[action="' + CSS.escape(action) + '"]') : null;
      if (!again) {
        if (window.vqToast) {
          window.vqToast("That item changed; try again.");
        }
        return;
      }
      form = again;
      submitter = null;
      if (p.submitter && p.submitter.name) {
        var buttons = form.querySelectorAll("button[name], input[name]");
        for (var i = 0; i < buttons.length; i++) {
          if (buttons[i].name === p.submitter.name && buttons[i].value === p.submitter.value) {
            submitter = buttons[i];
          }
        }
        if (!submitter) {
          // The button's name and value were part of the answer; without
          // them the replacement would post something else (VAQ-217).
          if (window.vqToast) {
            window.vqToast("That item changed; try again.");
          }
          return;
        }
      } else if (p.submitter) {
        submitter = form.querySelector('button[type="submit"], button:not([type])');
      }
    }
    form.dataset.confirmed = "1";
    // requestSubmit fires submit at once, which clears the flag; when a
    // field fails validation no submit follows, so clear it anyway and the
    // next submit asks again.
    setTimeout(function () {
      delete form.dataset.confirmed;
    }, 0);
    if (submitter && submitter.form === form) {
      form.requestSubmit(submitter);
    } else {
      form.requestSubmit();
    }
  });
})();

// The ticket page's folded link form: opening it hides its button (CSS),
// so the cursor goes to the ticket box instead of being lost.
document.addEventListener("toggle", function (ev) {
  var d = ev.target;
  if (!d.matches || !d.matches("details[data-link-add]") || !d.open) {
    return;
  }
  var box = d.querySelector('input[name="to"]');
  if (box) {
    box.focus();
  }
}, true);

// What a card's focus lands on: the card itself when it is marked
// data-card-focus (an inbox card, whose first link is a ticket), else its
// first link.
window.vqFocusTarget = function (card) {
  return card.matches("[data-card-focus]") ? card : card.querySelector("a");
};

// A Working now block's last line (Focus and Live): the server draws the
// session's newest event inline (data-now-at, its time), so a refresh never
// blanks it. A session on a branch may have a newer commit, which only GET
// data-now-url answers (it runs git; the answer marks a commit with
// data-now-commit, its time): each address is asked at most every 30 s, the
// answer is kept, and put into a block a refresh replaced only while the
// commit is newer than the block's own event, so a new event shows at once.
(function () {
  var cache = {};
  var pending = {};
  var ttl = 30000;
  function apply(el, c) {
    if (c && c.commit > Number(el.dataset.nowAt || 0)) {
      el.innerHTML = c.html;
    }
  }
  function put(url, c) {
    document.querySelectorAll("[data-now-url]").forEach(function (el) {
      if (el.dataset.nowUrl === url) {
        apply(el, c);
      }
    });
  }
  function fill() {
    var live = {};
    document.querySelectorAll("[data-now-url]").forEach(function (el) {
      var url = el.dataset.nowUrl;
      live[url] = true;
      var c = cache[url];
      if (c) {
        apply(el, c);
        if (Date.now() - c.at < ttl) {
          return;
        }
      }
      if (pending[url]) {
        return;
      }
      pending[url] = true;
      fetch(url, { headers: { "HX-Request": "true" }, credentials: "same-origin" }).then(function (r) {
        return !window.vqSignedOut(r) && r.ok ? r.text() : null;
      }).then(function (html) {
        delete pending[url];
        if (html !== null) {
          var m = /data-now-commit="(\d+)"/.exec(html);
          cache[url] = { html: html, at: Date.now(), commit: m ? Number(m[1]) : 0 };
          put(url, cache[url]);
        }
      }, function () {
        delete pending[url];
      });
    });
    Object.keys(cache).forEach(function (url) {
      if (!live[url]) {
        delete cache[url];
      }
    });
  }
  fill();
  document.body.addEventListener("htmx:afterSwap", fill);
})();

// Keyboard shortcuts (listed in the ? dialog): c quick create, / the
// command palette, g f Focus, g b board, g l list, g r runs, g d docs,
// g v live, g a activity, g i inbox, j/k next/previous card (enter on its
// focused link opens it), ? shortcuts.
// Ignored while typing in a field, except Cmd+K or Ctrl+K, which opens the
// command palette from anywhere.
(function () {
  var dialog = document.getElementById("vq-shortcuts");
  var opener = document.querySelector("[data-shortcuts-open]");
  if (opener && dialog) {
    opener.addEventListener("click", function () { dialog.showModal(); });
  }
  function project() {
    var el = document.querySelector("[data-project]");
    return el ? el.dataset.project : "";
  }
  function typing(el) {
    if (!el) {
      return false;
    }
    var tag = el.tagName;
    // A checkbox or button holding focus (a list row's select box after a
    // click) isn't a place to type: j, k, x and the rest still work.
    if (tag === "INPUT") {
      return !/^(checkbox|radio|button|submit|reset)$/.test(el.type);
    }
    return tag === "TEXTAREA" || tag === "SELECT" || el.isContentEditable;
  }
  // Visible cards only: a collapsed rail's cards are skipped.
  function cards() {
    return Array.prototype.slice.call(document.querySelectorAll("[data-card]")).filter(function (el) {
      // checkVisibility sees a closed <details>; getClientRects is the fallback.
      return el.checkVisibility ? el.checkVisibility() : el.getClientRects().length > 0;
    });
  }
  // j and k move real focus to the next or previous card's link (or the
  // card itself, for one marked data-card-focus: an inbox card), starting
  // from the card that holds focus (after Tab or a click, too). The card
  // draws its ring while its link is focused (focus-within in its class).
  function focusCard(step) {
    var list = cards();
    if (!list.length) {
      return;
    }
    var active = document.activeElement;
    var at = active && active.closest ? list.indexOf(active.closest("[data-card]")) : -1;
    var next = at < 0 ? 0 : Math.max(0, Math.min(list.length - 1, at + step));
    var link = window.vqFocusTarget(list[next]);
    if (link) {
      link.focus({ preventScroll: true });
    }
    list[next].scrollIntoView({ block: "nearest", inline: "nearest" });
  }
  var pendingG = false;
  document.addEventListener("keydown", function (ev) {
    if ((ev.metaKey || ev.ctrlKey) && !ev.altKey && !ev.shiftKey && (ev.key === "k" || ev.key === "K")) {
      // Cmd or Ctrl+K opens the command palette from anywhere, a field
      // included (VAQ-177, AB-R1); another dialog open keeps its own.
      ev.preventDefault();
      if (window.vqPalette) {
        window.vqPalette.open("");
      }
      return;
    }
    if (ev.metaKey || ev.ctrlKey || ev.altKey || typing(ev.target)) {
      return;
    }
    if (document.querySelector("dialog[open]")) {
      return; // an open dialog closes itself on esc
    }
    var k = ev.key;
    var p = project();
    // Escape clears a list's selection, when nothing else is open for it
    // to close (a menu, the sidebar drawer; a dialog returned above).
    if (k === "Escape" && window.vqBulkClear && window.vqBulkClear(true)) {
      ev.preventDefault();
      return;
    }
    if (pendingG) {
      pendingG = false;
      if (k === "f") {
        window.location.href = p ? "/p/" + p : "/";
      } else if (k === "b") {
        window.location.href = p ? "/p/" + p + "/board" : "/";
      } else if (k === "l") {
        window.location.href = p ? "/p/" + p + "/list" : "/";
      } else if (k === "r") {
        window.location.href = p ? "/p/" + p + "/runs" : "/";
      } else if (k === "d") {
        window.location.href = p ? "/p/" + p + "/docs" : "/";
      } else if (k === "v") {
        window.location.href = p ? "/p/" + p + "/live" : "/live";
      } else if (k === "a") {
        window.location.href = p ? "/p/" + p + "/activity" : "/activity";
      } else if (k === "i") {
        window.location.href = "/inbox";
      }
      ev.preventDefault();
      return;
    }
    // Wall mode (VAQ-176): w on Live enters it and leaves it, Escape leaves
    // it. The address is replaced, so Back doesn't step through it.
    if ((k === "w" || k === "Escape") && document.querySelector("#live")) {
      var wall = !!document.querySelector("#live[data-wall]");
      if (k === "w" || wall) {
        var u = new URL(window.location.href);
        if (wall) {
          u.searchParams.delete("wall");
        } else {
          u.searchParams.set("wall", "1");
        }
        ev.preventDefault();
        window.location.replace(u.toString());
        return;
      }
    }
    switch (k) {
      case "g":
        pendingG = true;
        setTimeout(function () { pendingG = false; }, 1500);
        break;
      case "c":
        // Quick create over this page (VAQ-177); with no project to create
        // in there is no dialog, and c goes to the new-project form.
        if (!window.vqQuickCreate || !window.vqQuickCreate({ project: p })) {
          window.location.href = p ? "/p/" + p + "/new" : "/projects/new";
        }
        break;
      case "/":
        if (!window.vqPalette) {
          return;
        }
        window.vqPalette.open("");
        break;
      case "j":
        focusCard(1);
        break;
      case "k":
        focusCard(-1);
        break;
      case "y": // the ticket page's Work this line (VAQ-232)
        if (!window.vqCopyWork(document.querySelector("[data-work-this-page] [data-work-this]"))) {
          return;
        }
        break;
      // The ticket page's fields (VAQ-173, ruling V-R14): s status,
      // p priority, a assignee, m milestone, l tags, e the description.
      case "s":
      case "p":
      case "a":
      case "m":
      case "l":
      case "e":
        // With rows selected on a list the same keys open the bulk bar's
        // menus (AB-R1); otherwise they are the ticket page's.
        if (!(window.vqOpenBulk && window.vqOpenBulk(k)) && !window.vqOpenField(k)) {
          return;
        }
        break;
      case "x": // a list's focused row: select or unselect it (VAQ-179)
        if (!window.vqToggleRow || !window.vqToggleRow()) {
          return;
        }
        break;
      case "?":
        if (dialog) {
          dialog.showModal();
        }
        break;
      default:
        return;
    }
    ev.preventDefault();
  });
  // A board or list refresh replaces the cards: the focused card's link is
  // focused again in the new markup, so j and k carry on from it.
  var refocus = "";
  document.body.addEventListener("htmx:beforeSwap", function (ev) {
    if (!ev.detail.shouldSwap) {
      return;
    }
    var active = document.activeElement;
    var card = active && active.closest ? active.closest("[data-card]") : null;
    refocus = card ? card.dataset.card : "";
  });
  document.body.addEventListener("htmx:afterSettle", function () {
    if (!refocus) {
      return;
    }
    var card = document.querySelector('[data-card="' + refocus + '"]');
    var link = card ? window.vqFocusTarget(card) : null;
    refocus = "";
    if (link && (document.activeElement === document.body || !document.activeElement)) {
      link.focus({ preventScroll: true });
    }
  });
})();

// The sidebar (VAQ-171). From md it sits beside the page: the current
// project is scrolled into view inside it. Below md it is a drawer: the
// top bar's menu button opens it over a backdrop (data-open on the
// sidebar, aria-expanded on the button); a link in it, Escape and the
// backdrop close it. Without JavaScript the menu button is a link home.
// A project's Focus, board and list record themselves as its last view
// (vq:last-view:{KEY}); its other pages (a ticket, settings) mark that
// view in the sidebar, Focus until one is recorded (ruling T-R2).
(function () {
  var side = document.getElementById("vq-sidebar");
  var menu = document.querySelector("[data-menu-button]");
  var backdrop = document.querySelector("[data-sidebar-backdrop]");
  if (!side) {
    return;
  }
  var project = side.dataset.placeProject;
  var view = side.dataset.placeView;
  try {
    if (project && (view === "focus" || view === "board" || view === "list" || view === "runs" || view === "docs" || view === "live")) {
      localStorage.setItem("vq:last-view:" + project, view);
    } else if (project && side.querySelector("[data-last-view]")) {
      var last = localStorage.getItem("vq:last-view:" + project);
      var to = last && side.querySelector('[data-nav-view="' + last + '"]');
      if (to) {
        side.querySelectorAll("[data-nav-view][data-current]").forEach(function (a) {
          a.removeAttribute("data-current");
        });
        to.setAttribute("data-current", "");
      }
    }
  } catch (e) {
    // No storage (a private window): Focus stays marked.
  }
  function reveal() {
    var cur = side.querySelector('[data-nav-project][aria-current="page"]');
    if (!cur || !side.checkVisibility()) {
      return;
    }
    var s = side.getBoundingClientRect();
    var r = cur.getBoundingClientRect();
    if (r.top < s.top || r.bottom > s.bottom) {
      side.scrollTop += r.top - s.top - (s.height - r.height) / 2;
    }
  }
  reveal();
  function isOpen() {
    return side.hasAttribute("data-open");
  }
  function open() {
    side.setAttribute("data-open", "");
    if (backdrop) {
      backdrop.hidden = false;
    }
    if (menu) {
      menu.setAttribute("aria-expanded", "true");
    }
    reveal();
  }
  function close(refocus) {
    if (!isOpen()) {
      return;
    }
    side.removeAttribute("data-open");
    if (backdrop) {
      backdrop.hidden = true;
    }
    if (menu) {
      menu.setAttribute("aria-expanded", "false");
      if (refocus) {
        menu.focus();
      }
    }
  }
  document.addEventListener("vq:sidebar-open", open);
  if (menu) {
    menu.addEventListener("click", function (ev) {
      ev.preventDefault();
      if (isOpen()) {
        close(false);
      } else {
        open();
        var first = side.querySelector("a");
        if (first) {
          first.focus({ preventScroll: true });
        }
      }
    });
  }
  if (backdrop) {
    backdrop.addEventListener("click", function () { close(false); });
  }
  side.addEventListener("click", function (ev) {
    if (ev.target.closest && ev.target.closest("a")) {
      close(false);
    }
  });
  // So does a search sent from it, and a page brought back from the
  // back-forward cache with the drawer open.
  side.addEventListener("submit", function () { close(false); });
  window.addEventListener("pageshow", function (ev) {
    if (ev.persisted) {
      close(false);
    }
  });
  // The search hint names the platform's key: Cmd on macOS (the server's
  // default), else Ctrl.
  var hint = side.querySelector("[data-search-hint]");
  var platform = (navigator.userAgentData && navigator.userAgentData.platform) || navigator.platform || "";
  if (hint && !/mac/i.test(platform)) {
    hint.textContent = "Ctrl+K";
  }
  document.addEventListener("keydown", function (ev) {
    if (ev.key === "Escape" && isOpen() && !document.querySelector("dialog[open]")) {
      ev.preventDefault();
      close(true);
    }
  });
  // Grown past md, the drawer is the sidebar again.
  window.addEventListener("resize", function () {
    if (isOpen() && window.matchMedia("(min-width: 48rem)").matches) {
      close(false);
    }
  });
})();

// Filter menus (Priority, Milestone, Tags, Status): disclosures holding
// links. One is open at a time; a click outside it or esc closes it (esc
// puts focus back on its button). Opening the Tags menu focuses its search
// box, which hides the tags that don't contain what is typed; Enter there
// follows the first tag still shown.
(function () {
  function openMenus() {
    return document.querySelectorAll("details[data-menu][open]");
  }
  function visibleItems(menu) {
    return Array.prototype.filter.call(menu.querySelectorAll("[data-menu-item]"), function (li) {
      return !li.hidden;
    });
  }
  document.addEventListener("toggle", function (ev) {
    var d = ev.target;
    if (!d.matches || !d.matches("details[data-menu]") || !d.open) {
      return;
    }
    openMenus().forEach(function (o) {
      if (o !== d) {
        o.open = false;
      }
    });
    // The search box, else a type-ahead's box (the ticket page's Parent
    // and Tags), else a field menu's current choice or its first.
    var box = d.querySelector("[data-menu-search]") || d.querySelector("[data-menu-focus]") ||
      d.querySelector("[data-menu-choice][aria-current]") || d.querySelector("[data-menu-choice]");
    if (box) {
      box.focus({ preventScroll: true });
    }
  }, true);
  // A menu that closes puts back what its boxes held, so Escape on a
  // type-ahead restores it. A type-ahead goes back to the ticket's own
  // value as its default too: a refused save drew the refused text as the
  // default, and a box whose value differs from its default holds unsent
  // text, which would hold the head's live refreshes (VAQ-255).
  document.addEventListener("toggle", function (ev) {
    var d = ev.target;
    if (d.matches && d.matches("details[data-menu]") && !d.open) {
      d.querySelectorAll("form").forEach(function (f) { f.reset(); });
      d.querySelectorAll("[data-current]").forEach(function (i) { i.defaultValue = i.value = i.dataset.current; });
    }
  }, true);
  document.addEventListener("click", function (ev) {
    openMenus().forEach(function (d) {
      if (!d.contains(ev.target)) {
        d.open = false;
      }
    });
  });
  document.addEventListener("keydown", function (ev) {
    if (ev.key !== "Escape" || ev.defaultPrevented) {
      return;
    }
    var open = openMenus();
    if (!open.length) {
      return;
    }
    ev.preventDefault();
    open.forEach(function (d) {
      d.open = false;
      var s = d.querySelector("summary");
      if (s) {
        s.focus({ preventScroll: true });
      }
    });
  });
  document.addEventListener("input", function (ev) {
    var box = ev.target;
    if (!box.matches || !box.matches("[data-menu-search]")) {
      return;
    }
    var menu = box.closest("details[data-menu]");
    var q = box.value.trim().toLowerCase();
    var shown = 0;
    menu.querySelectorAll("[data-menu-item]").forEach(function (li) {
      var hit = !q || li.getAttribute("data-menu-item").toLowerCase().indexOf(q) >= 0;
      li.hidden = !hit;
      if (hit) {
        shown += 1;
      }
    });
    var empty = menu.querySelector("[data-menu-empty]");
    if (empty) {
      empty.hidden = shown > 0;
    }
  });
  document.addEventListener("keydown", function (ev) {
    var box = ev.target;
    if (ev.key !== "Enter" || !box.matches || !box.matches("[data-menu-search]")) {
      return;
    }
    ev.preventDefault();
    var first = visibleItems(box.closest("details[data-menu]"))[0];
    var link = first && first.querySelector("a");
    if (link) {
      link.click();
    }
  });
})();

// The ticket's lifecycle strip (VAQ-174): a head refresh redraws the git
// cells unfilled, and their own request fills them again. Until it does,
// the cells keep what they showed, so they never flash back to "…".
// The head comes back as a swap of its own (a chip, a live refresh) or out
// of band (a description save), and both keep the cells.
(function () {
  var kept = "";
  function before(ev) {
    var target = ev.detail && ev.detail.target;
    if (!target || target.id !== "ticket-head" || !ev.detail.shouldSwap) {
      return;
    }
    var git = document.getElementById("strip-git");
    kept = git && !git.hasAttribute("hx-get") ? git.innerHTML : "";
  }
  // Only the head's own swap puts the cells back: a live refresh swaps
  // the tab counts and tabs out of band first (V-R37), and their swaps
  // must leave what was kept alone.
  function after(ev) {
    var target = ev.detail && ev.detail.target;
    if (!target || target.id !== "ticket-head") {
      return;
    }
    var git = document.getElementById("strip-git");
    if (kept && git && git.hasAttribute("hx-get")) {
      git.innerHTML = kept;
    }
    kept = "";
  }
  document.body.addEventListener("htmx:beforeSwap", before);
  document.body.addEventListener("htmx:oobBeforeSwap", before);
  document.body.addEventListener("htmx:afterSwap", after);
  document.body.addEventListener("htmx:oobAfterSwap", after);
})();

// VAQ-262: a refresh of the runs list tells the page's runs-state request
// (outside #runs) to ask again, so its states follow the list.
document.body.addEventListener("htmx:afterSettle", function (ev) {
  var target = (ev.detail && ev.detail.target) || ev.target;
  if (target && target.id === "runs") {
    document.body.dispatchEvent(new CustomEvent("vq:runs-swapped"));
  }
});

// Focus, the inbox and the runs pages: a live refresh replaces #focus,
// #inbox, #runs or #run-work, and the disclosures that were open ("N more
// ready", "M waiting", a group's "N more"; a ruling, Show plan, Answered
// today; the merged runs, a folded work log entry) stay open.
(function () {
  var keepIDs = ["focus", "inbox", "runs", "run-work", "feed"];
  var keep = null;
  var keepID = "";
  document.body.addEventListener("htmx:beforeSwap", function (ev) {
    var target = ev.detail && ev.detail.target;
    if (!target || !keepIDs.includes(target.id) || !ev.detail.shouldSwap) {
      return;
    }
    keepID = target.id;
    keep = Array.prototype.map.call(target.querySelectorAll("details[data-keep][open]"), function (d) {
      return d.dataset.keep;
    });
  });
  document.body.addEventListener("htmx:afterSwap", function () {
    var focus = document.getElementById(keepID);
    if (!focus || keep === null) {
      return;
    }
    keep.forEach(function (name) {
      var d = focus.querySelector('details[data-keep="' + name + '"]');
      if (d) {
        d.open = true;
      }
    });
    keep = null;
  });
})();

// Activity's ticket and date boxes (VAQ-176) apply as soon as they change;
// Enter submits their form on its own.
document.addEventListener("change", function (ev) {
  var f = ev.target && ev.target.closest ? ev.target.closest("[data-autosubmit]") : null;
  if (f && f.requestSubmit) {
    f.requestSubmit();
  }
});

// The list: each status group is a disclosure, and which are open is
// remembered per project in this browser (a click on a group's header
// records it; a group the list is filtered to stays open). Done and
// cancelled groups show 50 tickets and load 50 more at a time; a live
// refresh of #list says how many each shows (shown=ID:N, the group's id: a
// status id, `priority:2`, `assignee:ID`, `milestone:ID`, `category:todo`, or
// `done` and `cancelled` for the closed groups of any grouping, AB-R11), so the
// server renders as many again.
(function () {
  function list() {
    return document.getElementById("list");
  }
  function storageKey(el) {
    return "vq:list-groups:" + (el.dataset.listProject || "");
  }
  function load(el) {
    try {
      return JSON.parse(window.localStorage.getItem(storageKey(el)) || "{}") || {};
    } catch (e) {
      return {};
    }
  }
  function save(el, state) {
    try {
      window.localStorage.setItem(storageKey(el), JSON.stringify(state));
    } catch (e) {
      // Storage refused (a private window): the groups just aren't remembered.
    }
  }
  // A board column's link names its status's group in the address
  // (#status-ID, VAQ-367): that group opens, and stays open across live
  // refreshes until its header is clicked, whatever this browser remembers,
  // and what it remembers is left as it was.
  var named = "";
  try {
    named = decodeURIComponent(window.location.hash.slice(1));
  } catch (e) {
    named = "";
  }
  function apply() {
    var el = list();
    if (!el) {
      return;
    }
    var state = load(el);
    el.querySelectorAll("details[data-list-group]").forEach(function (d) {
      var id = d.dataset.listGroup;
      if (named && d.id === named) {
        d.open = true;
      } else if (!d.hasAttribute("data-force-open") && Object.prototype.hasOwnProperty.call(state, id)) {
        d.open = !!state[id];
      }
    });
  }
  document.addEventListener("click", function (ev) {
    var s = ev.target.closest ? ev.target.closest("details[data-list-group] > summary") : null;
    var el = list();
    if (!s || !el) {
      return;
    }
    var d = s.parentElement;
    if (named && d.id === named) {
      named = ""; // the person takes it from here
    }
    var state = load(el);
    state[d.dataset.listGroup] = !d.open; // the click is about to toggle it
    save(el, state);
  });
  document.body.addEventListener("htmx:configRequest", function (ev) {
    var elt = ev.detail && ev.detail.elt;
    if (!elt || elt.id !== "list") {
      return;
    }
    var shown = [];
    elt.querySelectorAll("details[data-list-group][data-paged]").forEach(function (d) {
      var n = d.querySelectorAll("[data-card]").length;
      if (n > 0) {
        shown.push(d.dataset.listGroup + ":" + n);
      }
    });
    if (shown.length) {
      ev.detail.parameters.shown = shown.join(",");
    }
  });
  // Applied straight after the swap, before the new groups' toggle events.
  document.body.addEventListener("htmx:afterSwap", apply);
  apply();
  if (named) {
    var target = document.getElementById(named);
    if (target && target.matches("details[data-list-group]")) {
      target.scrollIntoView({ block: "start" });
    }
  }
})();

// Rails below md: an open rail's cards overlay the columns (see the rail
// template), so one is open at a time, and its close control or Escape
// closes it and puts focus back on its strip. From md rails open in place
// and these do nothing.
(function () {
  var narrow = window.matchMedia("not all and (min-width: 48rem)");
  function closeRail(d) {
    d.open = false;
    var s = d.querySelector("summary");
    if (s) {
      s.focus({ preventScroll: true });
    }
  }
  // The rail opened most recently: toggle events come a task late, so two
  // quick taps would otherwise let the first rail's event close the second.
  var latest = null;
  function onlyOpen(d) {
    document.querySelectorAll("details[data-rail][open]").forEach(function (o) {
      if (o !== d) {
        o.open = false;
      }
    });
  }
  document.addEventListener("click", function (ev) {
    var btn = ev.target.closest ? ev.target.closest("[data-rail-close]") : null;
    var d = btn ? btn.closest("details[data-rail]") : null;
    if (d) {
      ev.preventDefault();
      closeRail(d);
      return;
    }
    // A tap on a closed rail's strip opens it once this click is done:
    // close the others now, in the same task.
    var s = ev.target.closest ? ev.target.closest("details[data-rail] > summary") : null;
    d = s ? s.parentElement : null;
    if (!narrow.matches || !d || d.open || ev.defaultPrevented) {
      return;
    }
    latest = d;
    onlyOpen(d);
  });
  // A rail opened another way (the keyboard opens one through a click
  // too). toggle doesn't bubble: listen in the capture phase.
  document.addEventListener("toggle", function (ev) {
    var d = ev.target;
    if (!narrow.matches || !d.matches || !d.matches("details[data-rail]") || !d.open) {
      return;
    }
    if (latest && latest !== d && latest.open && latest.isConnected) {
      d.open = false; // a later tap opened another rail
      return;
    }
    latest = d;
    onlyOpen(d);
  }, true);
  document.addEventListener("keydown", function (ev) {
    if (ev.key !== "Escape" || !narrow.matches || ev.defaultPrevented) {
      return;
    }
    if (document.querySelector("dialog[open]")) {
      return; // an open dialog closes itself
    }
    var open = document.querySelector("details[data-rail][open]");
    if (open) {
      ev.preventDefault();
      closeRail(open);
    }
  });
})();

// Claim countdowns: every [data-claim-expires] (a lease's end, an ISO
// instant) reads "12 min left", rewritten every 30 seconds and after each
// swap. A lease that has run out reads "lapsing" until the sweep returns
// the ticket and the live refresh redraws the card.
(function () {
  function words(ms) {
    if (ms <= 0) { return "lapsing"; }
    var min = Math.ceil(ms / 60000);
    if (min < 60) { return min + " min left"; }
    var h = Math.floor(min / 60), m = min % 60;
    return h + " h " + (m ? m + " min " : "") + "left";
  }
  function tick() {
    var now = Date.now();
    document.querySelectorAll("[data-claim-expires]").forEach(function (el) {
      var at = Date.parse(el.getAttribute("data-claim-expires"));
      if (!isNaN(at)) { el.textContent = words(at - now); }
    });
  }
  tick();
  setInterval(tick, 30000);
  document.body.addEventListener("htmx:afterSettle", tick);
})();

// The Markdown editor (VAQ-6): CodeMirror (window.vqCM, the vendored
// bundle) mounted over every textarea[data-editor] (AD-R5). The textarea
// stays the form field: hidden, its value set on every change (and an
// input event sent), its defaultValue never touched, so vqEditing and the
// busy rule see typed text. Without the bundle the textarea is the box.
// The text is never changed: Enter inserts a bare line break (no indent
// copied, no trailing space removed), and nothing re-bullets or renumbers.
// A line holding only an attachment's image shows the image, and one
// holding only a link to an attachment a file chip, while the cursor is
// off it (AD-R7). Uploads hold their place with "Uploading {name}…", a
// widget that maps through edits, never text (AD-R8); a form with an
// upload still running doesn't submit. Cmd/Ctrl+Enter submits, Escape
// cancels through the box's Cancel or leaves the box, Tab leaves it
// (AD-R11). window.vqFocusBox(textarea, at) focuses a body box: the
// editor when mounted (textarea.vqView), else the textarea.
(function () {
  var LINE = /^\s*(!?)\[((?:\\.|[^\\\]])*)\]\((\/attachments\/([0-9A-Za-z]{26})\/[^\s)]+)\)\s*$/;
  var CODE = /Code|HTML|Comment/;
  var sizes = {}; // attachment id → bytes, from this page's uploads
  var holdSeq = 0;
  var mounted = []; // the textareas with a live editor
  var parts = null; // the pieces every editor shares, made once
  var waiting = [];
  var loading = false;

  function nonce() {
    var s = document.querySelector("script[nonce]");
    return s ? s.nonce : "";
  }
  // withLib runs fn once the bundle is there, loading it (src, the box's
  // data-editor) when the page didn't: a box read into a page without one.
  function withLib(src, fn) {
    if (window.vqCM) {
      fn();
      return;
    }
    waiting.push(fn);
    if (loading || !src) {
      return;
    }
    loading = true;
    var tag = document.createElement("script");
    tag.src = src;
    tag.nonce = nonce();
    tag.addEventListener("load", function () {
      var w = waiting;
      waiting = [];
      w.forEach(function (f) { f(); });
    });
    // A load that fails leaves the boxes waiting as textareas, which they
    // already are; the next box read in tries again.
    tag.addEventListener("error", function () {
      loading = false;
      waiting = [];
      tag.remove();
    });
    document.head.appendChild(tag);
  }

  function sizeWords(n) {
    if (n >= 1073741824) { return (n / 1073741824).toFixed(1) + " GB"; }
    if (n >= 1048576) { return (n / 1048576).toFixed(1) + " MB"; }
    return Math.ceil(n / 1024) + " KB";
  }
  function sizeOf(id) {
    if (sizes[id] !== undefined) {
      return sizes[id];
    }
    var row = document.querySelector('#attachments [data-attachment-id="' + id + '"]');
    var n = row ? parseInt(row.getAttribute("data-size") || "", 10) : NaN;
    return isNaN(n) ? -1 : n;
  }

  function shared() {
    if (parts) {
      return parts;
    }
    var CM = window.vqCM;
    var addHold = CM.StateEffect.define();
    var dropHold = CM.StateEffect.define();
    var Hold = CM.widget({
      toDOM: function () {
        var s = document.createElement("span");
        s.className = "vq-editor-uploading";
        s.textContent = "Uploading " + this.name + "…";
        return s;
      },
      eq: function (o) { return o.id === this.id; }
    });
    var holds = CM.StateField.define({
      create: function () { return CM.Decoration.none; },
      update: function (set, tr) {
        set = set.map(tr.changes);
        tr.effects.forEach(function (e) {
          if (e.is(addHold)) {
            var d = CM.Decoration.widget({ widget: new Hold({ id: e.value.id, name: e.value.name }), side: 1, hold: e.value.id });
            set = set.update({ add: [d.range(e.value.pos)] });
          } else if (e.is(dropHold)) {
            set = set.update({ filter: function (f, t, v) { return v.spec.hold !== e.value; } });
          }
        });
        return set;
      },
      provide: function (f) { return CM.EditorView.decorations.from(f); }
    });
    var Img = CM.widget({
      toDOM: function (view) {
        var img = document.createElement("img");
        img.className = "vq-editor-img";
        img.loading = "lazy";
        img.alt = this.alt;
        img.src = this.src;
        img.addEventListener("load", function () { view.requestMeasure(); });
        return img;
      },
      eq: function (o) { return o.src === this.src && o.alt === this.alt; },
      ignoreEvent: function () { return false; } // a click puts the cursor there, showing the Markdown
    });
    var Chip = CM.widget({
      toDOM: function (view) {
        var s = document.createElement("span");
        s.className = "vq-editor-chip";
        var ta = view.dom.vqBox;
        var glyph = ta && ta.parentNode.querySelector("template[data-editor-file]");
        if (glyph) {
          s.appendChild(glyph.content.cloneNode(true));
        }
        var name = document.createElement("span");
        name.className = "vq-editor-chip-name";
        name.textContent = this.name;
        s.appendChild(name);
        var n = sizeOf(this.id);
        if (n >= 0) {
          var size = document.createElement("span");
          size.className = "vq-editor-chip-size";
          size.textContent = sizeWords(n);
          s.appendChild(size);
        }
        return s;
      },
      eq: function (o) { return o.id === this.id && o.name === this.name; },
      ignoreEvent: function () { return false; }
    });
    function onLine(sel, line) {
      return sel.ranges.some(function (r) { return r.from <= line.to && r.to >= line.from; });
    }
    // The line's one image or link, found in the syntax tree (never inside
    // code), or null.
    function inPlace(state, tree, line) {
      var m = LINE.exec(line.text);
      if (!m) {
        return null;
      }
      var start = line.from + line.text.search(/\S/);
      var end = line.from + line.text.lastIndexOf(")") + 1;
      var want = m[1] ? "Image" : "Link";
      var found = false;
      for (var n = tree.resolveInner(start, 1); n; n = n.parent) {
        if (CODE.test(n.name)) {
          return null;
        }
        if (n.name === want && n.from === start && n.to === end) {
          found = true;
        }
      }
      if (!found) {
        return null;
      }
      var label = m[2].replace(/\\(.)/g, "$1");
      return m[1] ? new Img({ src: m[3], alt: label }) : new Chip({ id: m[4], name: label });
    }
    function build(view) {
      var st = view.state;
      var tree = CM.syntaxTree(st);
      var out = [];
      var last = -1;
      view.visibleRanges.forEach(function (r) {
        for (var pos = r.from; pos <= r.to;) {
          var line = st.doc.lineAt(pos);
          pos = line.to + 1;
          if (line.number <= last) {
            continue;
          }
          last = line.number;
          if (view.hasFocus && onLine(st.selection, line)) {
            continue;
          }
          var w = inPlace(st, tree, line);
          if (w) {
            out.push(CM.Decoration.replace({ widget: w }).range(line.from, line.to));
          }
        }
      });
      return CM.Decoration.set(out, true);
    }
    var inPlacePlugin = CM.ViewPlugin.define(function (view) {
      return {
        decorations: build(view),
        update: function (u) {
          if (u.docChanged || u.viewportChanged || u.selectionSet || u.focusChanged || CM.syntaxTree(u.startState) !== CM.syntaxTree(u.state)) {
            this.decorations = build(u.view);
          }
        }
      };
    }, { decorations: function (v) { return v.decorations; } });
    // Enter is a bare line break: CodeMirror's own copies the line's indent
    // and drops trailing white space, which would change the text.
    function newline(view) {
      view.dispatch(view.state.replaceSelection("\n"), { scrollIntoView: true, userEvent: "input" });
      return true;
    }
    parts = { CM: CM, addHold: addHold, dropHold: dropHold, holds: holds, inPlace: inPlacePlugin, newline: newline };
    return parts;
  }

  // The box's Cancel: the description's, the plan's or a comment edit's.
  function cancelOf(ta) {
    return ta.form ? ta.form.querySelector("[data-desc-cancel], [data-plan-cancel], [data-comment-cancel]") : null;
  }

  // Ticket suggestions (AD-R9): typing a key's prefix and what follows it
  // ("VAQ-1", "VAQ-paste im") asks /suggest/tickets, debounced, and lists
  // the tickets. Choosing one puts in the plain key. Lower case, code and
  // a finished "VAQ-12 " open nothing; titles go in as text, never HTML.
  var KEYSTART = /(^|[\s(])([A-Z][A-Z0-9]{0,9}-)/g;
  var KEYREST = /^[A-Za-z0-9\u00c0-\uffff -]{0,40}$/;
  function suggestToken(context) {
    var line = context.state.doc.lineAt(context.pos);
    // One character before the 80 looked at is context only: a token can't
    // start at the cut, as if the cut were a word boundary.
    var cut = Math.max(0, context.pos - line.from - 81);
    var before = line.text.slice(cut, context.pos - line.from);
    var lead = cut > 0 ? 1 : 0;
    var base = line.from + cut;
    var m, best = null;
    KEYSTART.lastIndex = 0;
    while ((m = KEYSTART.exec(before)) !== null) {
      var start = m.index + m[1].length;
      var text = before.slice(start);
      if (start >= lead && KEYREST.test(text.slice(m[2].length))) {
        best = { from: base + start, text: text };
      }
      KEYSTART.lastIndex = m.index + m[1].length + 1;
    }
    if (!best || /^[A-Z0-9]+-[0-9]+\s/.test(best.text)) {
      return null;
    }
    var node = window.vqCM.syntaxTree(context.state).resolveInner(context.pos, -1);
    for (; node; node = node.parent) {
      if (CODE.test(node.name)) {
        return null;
      }
    }
    return best;
  }
  function suggestSource(url) {
    var timer = null;
    var ctl = null;
    var pending = null;
    return function (context) {
      var tok = suggestToken(context);
      if (!tok) {
        return null;
      }
      if (pending) {
        pending(null);
      }
      clearTimeout(timer);
      if (ctl) {
        ctl.abort();
      }
      return new Promise(function (resolve) {
        pending = resolve;
        context.addEventListener("abort", function () {
          clearTimeout(timer);
          if (ctl) {
            ctl.abort();
          }
          resolve(null);
        });
        timer = setTimeout(function () {
          ctl = new AbortController();
          fetch(url + (url.indexOf("?") < 0 ? "?" : "&") + "q=" + encodeURIComponent(tok.text), { signal: ctl.signal, headers: { Accept: "application/json" } })
            .then(function (r) { return !window.vqSignedOut(r) && r.ok ? r.json() : null; })
            .then(function (a) {
              pending = null;
              if (!a || !a.tickets || !a.tickets.length) {
                resolve(null);
                return;
              }
              resolve({
                from: tok.from,
                filter: false,
                options: a.tickets.map(function (t) {
                  return { label: t.key, detail: t.title, apply: t.key };
                })
              });
            })
            .catch(function () { resolve(null); });
        }, 150);
      });
    };
  }

  function mount(ta) {
    if (ta.vqView || !ta.isConnected || !window.vqCM) {
      return;
    }
    var P = shared();
    var CM = P.CM;
    // A box typed in before the bundle came keeps its text (the doc), the
    // focus and its cursor.
    var focused = document.activeElement === ta;
    var start = ta.selectionStart;
    var attrs = { "aria-multiline": "true" };
    // A hidden required field can't be focused to say it is empty, so it
    // would stop its form's submit with no message: the editor says it is
    // required, and the server decides.
    if (ta.required) {
      ta.required = false;
      attrs["aria-required"] = "true";
    }
    ["aria-labelledby", "aria-describedby", "aria-invalid", "aria-label"].forEach(function (a) {
      if (ta.hasAttribute(a)) {
        attrs[a] = ta.getAttribute(a);
      }
    });
    var accept = CM.completionKeymap.filter(function (b) { return b.key === "Enter"; })[0];
    var keys = [
      CM.Prec.highest(CM.keymap.of([
        { key: "Tab", run: function (view) { return accept.run(view); } },
        { key: "Mod-Enter", run: function () {
          if (ta.form) {
            ta.form.requestSubmit();
          }
          return true;
        } },
        { key: "Escape", run: function (view) {
          if (view.dom.querySelector(".cm-tooltip-autocomplete")) {
            return CM.closeCompletion(view); // the list closes first
          }
          var cancel = cancelOf(ta);
          if (cancel) {
            cancel.click();
            return true;
          }
          if (view.dom.closest("dialog")) {
            return false; // the dialog closes itself on esc
          }
          view.contentDOM.blur();
          return true;
        } }
      ])),
      CM.Prec.high(CM.keymap.of([{ key: "Enter", run: P.newline }])),
      CM.keymap.of(CM.historyKeymap),
      CM.keymap.of(CM.defaultKeymap)
    ];
    var ext = [
      CM.EditorView.cspNonce.of(nonce()),
      CM.history(),
      keys,
      // The list's own keys but Escape, which keys above takes: it asks
      // whether a list is showing before it cancels or leaves the box.
      CM.Prec.highest(CM.keymap.of(CM.completionKeymap.filter(function (b) { return b.key !== "Escape"; }))),
      ta.getAttribute("data-suggest-url") ? CM.autocompletion({
        override: [suggestSource(ta.getAttribute("data-suggest-url"))],
        icons: false,
        defaultKeymap: false,
        activateOnTyping: true,
        // CodeMirror ignores Enter and Tab for 75 ms after a list opens;
        // a page flag lets the browser tests keep their keys honest.
        interactionDelay: typeof window.vqInteractionDelay === "number" ? window.vqInteractionDelay : 75,
        maxRenderedOptions: 8
      }) : [],
      CM.markdownLanguage,
      CM.syntaxHighlighting(CM.classHighlighter),
      CM.EditorView.lineWrapping,
      CM.EditorView.editorAttributes.of({ class: "vq-editor", "data-rows": ta.getAttribute("data-rows") || "4" }),
      CM.EditorView.contentAttributes.of(attrs),
      P.holds,
      P.inPlace,
      CM.EditorView.updateListener.of(function (u) {
        if (u.docChanged) {
          ta.value = u.state.doc.toString();
          ta.dispatchEvent(new Event("input", { bubbles: true }));
        }
      })
    ];
    if (ta.placeholder) {
      ext.push(CM.placeholder(ta.placeholder));
    }
    var view = new CM.EditorView({ doc: ta.value, extensions: ext });
    ta.parentNode.insertBefore(view.dom, ta.nextSibling);
    ta.hidden = true;
    ta.vqView = view;
    view.dom.vqBox = ta;
    mounted.push(ta);
    ta.vqUploads = 0;
    // vqHold holds a file's place at the cursor, on a line of its own
    // (AD-R8): put(markdown) swaps in the server's Markdown where the place
    // is now, or at the end when the place was deleted; drop() removes it.
    // Places are filled in the order they were held, whichever upload
    // answers first: a later file held at the same spot (a second paste, or
    // the next file of a drop, while the first image loads) is then always
    // after the earlier one's text, which a hold's side 1 keeps it after.
    ta.vqHold = function (name) {
      var v = ta.vqView;
      if (!v) {
        return null;
      }
      var id = ++holdSeq;
      var st = v.state;
      var pos = st.selection.main.head;
      var tx = {};
      if (pos > 0 && st.doc.sliceString(pos - 1, pos) !== "\n") {
        tx.changes = { from: pos, insert: "\n" };
        pos += 1;
        tx.selection = { anchor: pos };
      }
      tx.effects = P.addHold.of({ id: id, pos: pos, name: name });
      v.dispatch(tx);
      ta.vqUploads += 1;
      var before = ta.vqHeld;
      var release;
      ta.vqHeld = new Promise(function (r) { release = r; });
      function finish(text, file) {
        var go = function () {
          try {
            fill(text, file);
          } finally {
            release();
          }
        };
        if (before) {
          before.then(go);
        } else {
          go();
        }
      }
      function fill(text, file) {
        ta.vqUploads -= 1;
        if (file && file.id && typeof file.size === "number") {
          sizes[file.id] = file.size;
        }
        var w = ta.vqView;
        if (!w) {
          return;
        }
        var at = null;
        w.state.field(P.holds).between(0, w.state.doc.length, function (from, to, d) {
          if (d.spec.hold === id) {
            at = from;
            return false;
          }
        });
        var done = { effects: P.dropHold.of(id) };
        if (text) {
          if (at === null) {
            var doc = w.state.doc;
            var lead = doc.length === 0 || doc.sliceString(doc.length - 1) === "\n" ? "" : "\n";
            done.changes = { from: doc.length, insert: lead + text };
          } else {
            // The file's own line: a break before it unless the place is
            // at a line's start, and after it unless a line ends there.
            var d = w.state.doc;
            var pre = at > 0 && d.sliceString(at - 1, at) !== "\n" ? "\n" : "";
            var post = at < d.length && d.sliceString(at, at + 1) !== "\n" ? "\n" : "";
            done.changes = { from: at, insert: pre + text + post };
            var sel = w.state.selection.main;
            if (sel.empty && sel.head === at) {
              done.selection = { anchor: at + pre.length + text.length };
            }
          }
        }
        w.dispatch(done);
      }
      return {
        // An image's Markdown goes in once the image has loaded (the
        // widget holds the place meanwhile): its line is then drawn at its
        // full height at once. Put in first, the image grew the box a moment
        // later and the editor scrolled the page to keep the cursor's line
        // still, moving what was under the pointer.
        put: function (markdown, file) {
          if (!file || !file.image || !file.url) {
            finish(markdown, file);
            return;
          }
          var im = new Image();
          var done = false;
          var go = function () {
            if (!done) {
              done = true;
              finish(markdown, file);
            }
          };
          im.addEventListener("load", go);
          im.addEventListener("error", go);
          im.src = file.url;
        },
        drop: function () { finish("", null); }
      };
    };
    if (focused) {
      window.vqFocusBox(ta, start);
    }
  }

  function unmount(ta) {
    if (ta.vqView) {
      ta.vqView.destroy();
      ta.vqView = null;
    }
    var i = mounted.indexOf(ta);
    if (i >= 0) {
      mounted.splice(i, 1);
    }
  }
  // unmountIn destroys every editor in root (root itself included): the
  // one helper every path that removes a box goes through, so no view
  // outlives its box with its window and document listeners. An htmx swap
  // runs it for each element it cleans up; other code that clears a part
  // holding a box sends vq:unmount on it first (quick create's More
  // fields). A box removed any other way is caught at the next mount.
  function unmountIn(root) {
    if (root.matches && root.matches("textarea[data-editor]")) {
      unmount(root);
    }
    if (root.querySelectorAll) {
      root.querySelectorAll("textarea[data-editor]").forEach(unmount);
    }
  }

  function mountIn(root) {
    mounted.slice().forEach(function (ta) {
      if (!ta.isConnected) {
        unmount(ta);
      }
    });
    var list = [];
    if (root.matches && root.matches("textarea[data-editor]")) {
      list.push(root);
    } else if (root.querySelectorAll) {
      list = Array.prototype.slice.call(root.querySelectorAll("textarea[data-editor]"));
    }
    list.forEach(function (ta) {
      if (!ta.vqView) {
        withLib(ta.getAttribute("data-editor"), function () { mount(ta); });
      }
    });
  }

  window.vqFocusBox = function (ta, at) {
    if (!ta) {
      return;
    }
    if (!ta.vqView && ta.matches("textarea[data-editor]")) {
      mount(ta);
    }
    var v = ta.vqView;
    if (v) {
      var n = v.state.doc.length;
      var pos = typeof at === "number" ? Math.max(0, Math.min(at, n)) : n;
      v.dispatch({ selection: { anchor: pos }, scrollIntoView: true });
      v.focus();
      return;
    }
    var p = typeof at === "number" ? at : ta.value.length;
    ta.focus();
    ta.setSelectionRange(p, p);
  };

  document.addEventListener("DOMContentLoaded", function () { mountIn(document); });
  document.addEventListener("htmx:load", function (ev) { mountIn(ev.target); });
  // A live part the busy repository left unchecked (data-vq-retry, VAQ-334)
  // asks once more 3 s later, as a vq:change, so a form open in it holds the
  // refresh like any other.
  function retryLater(root) {
    var els = root.matches && root.matches("[data-vq-retry]") ? [root] : [];
    if (root.querySelectorAll) {
      els = els.concat(Array.prototype.slice.call(root.querySelectorAll("[data-vq-retry]")));
    }
    els.forEach(function (el) {
      setTimeout(function () {
        if (el.isConnected) { window.htmx.trigger(el, "vq:change"); }
      }, 3000);
    });
  }
  document.addEventListener("DOMContentLoaded", function () { retryLater(document); });
  document.addEventListener("htmx:load", function (ev) { retryLater(ev.target); });
  document.addEventListener("htmx:beforeCleanupElement", function (ev) {
    if (ev.target.matches && ev.target.matches("textarea[data-editor]")) {
      unmount(ev.target);
    }
  });
  document.addEventListener("vq:unmount", function (ev) { unmountIn(ev.target); });
  // A click on a box's label focuses its editor: the textarea it names is
  // hidden.
  document.addEventListener("click", function (ev) {
    var label = ev.target.closest ? ev.target.closest("label[for]") : null;
    var ta = label ? document.getElementById(label.htmlFor) : null;
    if (ta && ta.vqView) {
      ev.preventDefault();
      window.vqFocusBox(ta);
    }
  });
  // A form reset (quick create's, on close) resets the textarea; the
  // editor follows once it has.
  document.addEventListener("reset", function (ev) {
    var form = ev.target;
    setTimeout(function () {
      form.querySelectorAll("textarea[data-editor]").forEach(function (ta) {
        var v = ta.vqView;
        if (v && v.state.doc.toString() !== ta.value) {
          v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: ta.value } });
        }
      });
    }, 0);
  });
  // A form with an upload still running in one of its boxes doesn't
  // submit (the Save button, Cmd/Ctrl+Enter, a confirm's resubmit): the
  // text would go without the file. Capture, so htmx never sees it.
  document.addEventListener("submit", function (ev) {
    var form = ev.target;
    if (!form.querySelectorAll) {
      return;
    }
    var boxes = form.querySelectorAll("textarea[data-editor]");
    for (var i = 0; i < boxes.length; i++) {
      if (boxes[i].vqUploads > 0) {
        ev.preventDefault();
        ev.stopImmediatePropagation();
        if (window.vqToast) {
          window.vqToast("Wait for the upload to finish.");
        }
        return;
      }
    }
  }, true);
})();

// Attachments: paste or drop files on a [data-attach-url] text box, or drop
// or choose them on the well, and each is uploaded to that address. In a
// text box the file's place is held by "Uploading {name}…" at the cursor,
// then swapped for the Markdown the server answers with (or removed, and
// the refusal shown as a toast). In a mounted editor the place is the
// editor's widget (textarea.vqHold, above), never text; its paste and drop
// are taken in the capture phase, before CodeMirror's own (which would
// read a dropped file in as text). Handlers sit on the document so they
// survive the live refresh that replaces the attachments section.
(function () {
  var uploadCount = 0;
  var toast = window.vqToast;

  function hasFiles(ev) {
    var dt = ev.dataTransfer;
    return !!dt && Array.prototype.indexOf.call(dt.types || [], "Files") >= 0;
  }

  // The placeholder goes at the cursor, and the cursor moves past it.
  function insertAtCursor(box, text) {
    var start = box.selectionStart, end = box.selectionEnd;
    if (typeof start !== "number") { start = end = box.value.length; }
    // Each file starts its own line; the break stays outside the placeholder.
    var lead = start > 0 && box.value.charAt(start - 1) !== "\n" ? "\n" : "";
    box.value = box.value.slice(0, start) + lead + text + box.value.slice(end);
    box.selectionStart = box.selectionEnd = start + lead.length + text.length;
  }

  function swapPlaceholder(box, placeholder, text) {
    var at = box.value.indexOf(placeholder);
    if (at < 0) {
      // The line was deleted mid-upload; keep the result rather than lose it.
      if (text) {
        box.value += (box.value === "" || box.value.slice(-1) === "\n" ? "" : "\n") + text;
      }
      return;
    }
    var cursor = box.selectionStart;
    box.value = box.value.slice(0, at) + text + box.value.slice(at + placeholder.length);
    var delta = text.length - placeholder.length;
    if (cursor > at) { cursor += delta; }
    box.selectionStart = box.selectionEnd = cursor;
  }

  function refreshList() {
    if (!window.htmx) { return; }
    document.querySelectorAll("#attachments[data-live]").forEach(function (el) {
      window.htmx.trigger(el, "vq:change");
    });
  }

  function upload(url, max, file, box) {
    var name = file.name || "file";
    if (max > 0 && file.size > max) {
      toast("Files can be at most " + Math.round(max / 1048576) + " MB.");
      return Promise.resolve();
    }
    var hold = box && box.vqView && box.vqHold ? box.vqHold(name) : null;
    uploadCount += 1;
    var placeholder = "Uploading " + name + " (" + uploadCount + ")…";
    if (box && !hold) { insertAtCursor(box, placeholder); }
    var form = new FormData();
    form.append("file", file, name);
    return fetch(url, { method: "POST", body: form, credentials: "same-origin" })
      .then(function (res) {
        if (window.vqSignedOut(res)) {
          if (hold) {
            hold.drop();
          } else if (box) {
            swapPlaceholder(box, placeholder, "");
          }
          return;
        }
        return res.json().catch(function () { return {}; }).then(function (body) {
          if (res.ok && body.markdown) {
            if (hold) {
              hold.put(body.markdown, body);
            } else if (box) {
              swapPlaceholder(box, placeholder, body.markdown);
            }
            return;
          }
          if (hold) {
            hold.drop();
          } else if (box) {
            swapPlaceholder(box, placeholder, "");
          }
          toast((body.error && body.error.message) || "The upload failed. Try again.");
        });
      })
      .catch(function () {
        if (hold) {
          hold.drop();
        } else if (box) {
          swapPlaceholder(box, placeholder, "");
        }
        toast("The upload failed. Try again.");
      });
  }

  function uploadAll(target, files, box) {
    var url = target.getAttribute("data-attach-url");
    var max = parseInt(target.getAttribute("data-max-bytes") || "0", 10);
    var list = Array.prototype.slice.call(files);
    // One at a time, so the placeholders land in the order the files came.
    list.reduce(function (p, f) {
      return p.then(function () { return upload(url, max, f, box); });
    }, Promise.resolve()).then(refreshList);
  }

  function boxOf(ev) {
    return ev.target.closest ? ev.target.closest("textarea[data-attach-url]") : null;
  }
  function wellOf(ev) {
    return ev.target.closest ? ev.target.closest("[data-attach-well]") : null;
  }

  // The textarea of the mounted editor the event is in, when it takes
  // uploads.
  function editorOf(ev) {
    var ed = ev.target.closest ? ev.target.closest(".cm-editor") : null;
    var ta = ed && ed.vqBox;
    return ta && ta.vqView && ta.hasAttribute("data-attach-url") ? ta : null;
  }
  document.addEventListener("paste", function (ev) {
    var ta = editorOf(ev);
    var files = ev.clipboardData && ev.clipboardData.files;
    if (!ta || !files || files.length === 0 || (ev.clipboardData.getData("text/plain") || "").trim()) { return; }
    ev.preventDefault();
    ev.stopPropagation();
    uploadAll(ta, files, ta);
  }, true);
  document.addEventListener("dragover", function (ev) {
    if (editorOf(ev) && hasFiles(ev)) { ev.preventDefault(); }
  }, true);
  document.addEventListener("drop", function (ev) {
    var ta = editorOf(ev);
    if (!ta || !hasFiles(ev)) { return; }
    ev.preventDefault();
    ev.stopPropagation();
    var v = ta.vqView;
    var at = v.posAtCoords({ x: ev.clientX, y: ev.clientY });
    if (at !== null) {
      v.dispatch({ selection: { anchor: at } });
    }
    uploadAll(ta, ev.dataTransfer.files, ta);
  }, true);

  document.addEventListener("paste", function (ev) {
    var box = boxOf(ev);
    var files = ev.clipboardData && ev.clipboardData.files;
    if (!box || !files || files.length === 0) { return; }
    // A paste that carries text (a copied document or cell) keeps its
    // default. An image copied from a page or an app carries HTML but no
    // text, and the browser hides a copied file's name, so both upload.
    if ((ev.clipboardData.getData("text/plain") || "").trim()) { return; }
    ev.preventDefault();
    uploadAll(box, files, box);
  });

  document.addEventListener("dragover", function (ev) {
    var t = boxOf(ev) || wellOf(ev);
    if (!t || !hasFiles(ev)) { return; }
    ev.preventDefault();
    var well = wellOf(ev);
    if (well) { well.setAttribute("data-over", ""); }
  });
  document.addEventListener("dragleave", function (ev) {
    var well = wellOf(ev);
    if (well && !well.contains(ev.relatedTarget)) { well.removeAttribute("data-over"); }
  });
  document.addEventListener("drop", function (ev) {
    var box = boxOf(ev), well = wellOf(ev);
    if (well) { well.removeAttribute("data-over"); }
    if (!(box || well) || !hasFiles(ev)) { return; }
    ev.preventDefault();
    uploadAll(box || well, ev.dataTransfer.files, box);
  });

  document.addEventListener("click", function (ev) {
    var btn = ev.target.closest ? ev.target.closest("[data-attach-choose]") : null;
    if (!btn) { return; }
    var well = btn.closest("[data-attach-well]");
    var input = well && well.querySelector("[data-attach-input]");
    if (input) { input.click(); }
  });
  document.addEventListener("change", function (ev) {
    var input = ev.target;
    if (!input.matches || !input.matches("[data-attach-input]")) { return; }
    var well = input.closest("[data-attach-well]");
    if (well && input.files.length > 0) { uploadAll(well, input.files, null); }
    input.value = "";
  });
})();

// The ticket page's tabs (VAQ-173): each [data-tabs] group's panels
// ([data-tab-panel]) become tabs under its [role=tablist], shown once the
// group carries data-tabbed (without JavaScript every panel shows,
// stacked). A panel opens when the address's hash names it or something in
// it (#plan, #links, #c-{comment}), else when it holds a refused field,
// else the group's first; choosing a tab writes its name as the hash with
// replaceState. Arrow keys, Home and End move between a group's tabs.
// Copy link ([data-copy-link]) copies the address without its hash.
(function () {
  var groups = document.querySelectorAll("[data-tabs]");
  function tabs(g) {
    return g.querySelectorAll('[role="tablist"] [data-tab]');
  }
  function show(g, name) {
    tabs(g).forEach(function (t) {
      var on = t.getAttribute("data-tab") === name;
      t.setAttribute("aria-selected", on ? "true" : "false");
      t.tabIndex = on ? 0 : -1;
    });
    g.querySelectorAll("[data-tab-panel]").forEach(function (p) {
      p.hidden = p.getAttribute("data-tab-panel") !== name;
    });
  }
  // panelFor is the group and panel the hash names, or null.
  function panelFor(hash) {
    var id = (hash || "").replace(/^#/, "");
    if (!id) {
      return null;
    }
    var el = null;
    try {
      el = document.getElementById(decodeURIComponent(id));
    } catch (e) {
      return null;
    }
    var p = el && el.closest("[data-tab-panel]");
    if (!p) {
      p = document.querySelector('[data-tab-panel="' + id.toLowerCase().replace(/[^a-z0-9-]/g, "") + '"]');
    }
    return p ? { group: p.closest("[data-tabs]"), name: p.getAttribute("data-tab-panel"), el: el } : null;
  }
  function fromHash(scroll) {
    var hit = panelFor(location.hash);
    if (!hit || !hit.group) {
      return;
    }
    show(hit.group, hit.name);
    if (scroll) {
      (hit.el || hit.group).scrollIntoView({ block: "start" });
    }
  }
  groups.forEach(function (g) {
    var first = tabs(g)[0];
    if (!first) {
      return;
    }
    var name = first.getAttribute("data-tab");
    var bad = g.querySelector('[data-tab-panel] [aria-invalid="true"]');
    if (bad) {
      name = bad.closest("[data-tab-panel]").getAttribute("data-tab-panel");
    }
    g.setAttribute("data-tabbed", "");
    show(g, name);
    g.addEventListener("click", function (ev) {
      var t = ev.target.closest ? ev.target.closest('[role="tablist"] [data-tab]') : null;
      if (!t || !g.contains(t)) {
        return;
      }
      var n = t.getAttribute("data-tab");
      show(g, n);
      if (window.history && window.history.replaceState) {
        window.history.replaceState(null, "", "#" + n);
      }
    });
    g.addEventListener("keydown", function (ev) {
      var t = ev.target.closest ? ev.target.closest('[role="tablist"] [data-tab]') : null;
      if (!t || ev.altKey || ev.ctrlKey || ev.metaKey) {
        return;
      }
      var all = Array.prototype.slice.call(tabs(g));
      var i = all.indexOf(t);
      var next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: all.length - 1 }[ev.key];
      if (next === undefined) {
        return;
      }
      ev.preventDefault();
      var to = all[(next + all.length) % all.length];
      to.focus();
      to.click();
    });
  });
  if (groups.length) {
    fromHash(false);
    // A link within the page (the newest work log line's "#work-log").
    window.addEventListener("hashchange", function () { fromHash(true); });
  }
  document.addEventListener("click", function (ev) {
    var btn = ev.target.closest ? ev.target.closest("[data-copy-link]") : null;
    if (!btn) {
      return;
    }
    var link = location.href.split("#")[0];
    var menu = btn.closest("details[data-menu]");
    if (menu) {
      menu.open = false;
    }
    // Refused the clipboard, the notice shows the address to copy by hand.
    function refused() {
      window.vqToast(link, true);
    }
    var clip = navigator.clipboard;
    if (!clip || !clip.writeText) {
      refused();
      return;
    }
    Promise.resolve().then(function () { return clip.writeText(link); }).then(function () {
      window.vqToast("Link copied.", true);
    }, refused);
  });
})();

// Click to edit (AD-R14). A click in the rendered description, or in one's
// own comment ([data-click-edit] names its part), opens that part's editor
// through its Edit ([data-edit-control], the same htmx GET), unless it
// lands on or in a link, an image, a task box, a button, a summary or a
// git name, ends a text selection in the part, or is a middle or modified
// click. The clicked text node's text around the click (40 characters at
// most) and the click's offset in it are kept; when the editor settles,
// window.vqClickCaret(elt, source) finds that snippet in the source (the
// match nearest the click's fraction of the text) and gives the cursor's
// place, or nothing (the end) without a match or for another request.
// A box's Cancel, and so Escape, with changes asks "Discard your
// changes?" first (AD-R11). Changes: the text differs from what the box
// opened with, or a refused save kept a draft there (its role="alert"
// note). Without JavaScript nothing is clickable and Edit is a link.
(function () {
  var SKIP = "a, img, input, button, select, textarea, label, summary, [data-git]";
  var CANCELS = "[data-desc-cancel], [data-plan-cancel], [data-comment-cancel]";
  var caret = null;

  function pointAt(x, y) {
    if (document.caretPositionFromPoint) {
      var c = document.caretPositionFromPoint(x, y);
      return c ? { node: c.offsetNode, offset: c.offset } : null;
    }
    if (document.caretRangeFromPoint) {
      var r = document.caretRangeFromPoint(x, y);
      return r ? { node: r.startContainer, offset: r.startOffset } : null;
    }
    return null;
  }

  function selectedIn(el) {
    var sel = window.getSelection ? window.getSelection() : null;
    if (!sel || sel.isCollapsed || sel.rangeCount === 0) {
      return false;
    }
    return el.contains(sel.anchorNode) || el.contains(sel.focusNode) || sel.getRangeAt(0).intersectsNode(el);
  }

  document.addEventListener("click", function (ev) {
    if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) {
      return;
    }
    var t = ev.target && ev.target.nodeType === 1 ? ev.target : ev.target && ev.target.parentElement;
    var el = t ? t.closest("[data-click-edit]") : null;
    if (!el) {
      return;
    }
    var skip = t.closest(SKIP);
    if ((skip && el.contains(skip)) || selectedIn(el)) {
      return;
    }
    var part = document.getElementById(el.getAttribute("data-click-edit"));
    var control = part ? part.querySelector("[data-edit-control]") : null;
    if (!control) {
      return;
    }
    caret = { control: control, snippet: "", offset: 0, frac: 1 };
    var at = pointAt(ev.clientX, ev.clientY);
    if (at && at.node && at.node.nodeType === 3 && el.contains(at.node)) {
      var text = at.node.data;
      var o = Math.max(0, Math.min(at.offset, text.length));
      var from = Math.max(0, o - 20);
      var to = Math.min(text.length, o + 20);
      var before = document.createRange();
      before.selectNodeContents(el);
      before.setEnd(at.node, o);
      var all = el.textContent.length;
      caret.snippet = text.slice(from, to);
      caret.offset = o - from;
      caret.frac = all ? before.toString().length / all : 0;
    }
    control.click();
  });
  // A request for that editor that fails leaves nothing to place.
  document.body.addEventListener("htmx:afterRequest", function (ev) {
    if (caret && ev.detail && ev.detail.elt === caret.control && !ev.detail.successful) {
      caret = null;
    }
  });

  window.vqClickCaret = function (elt, source) {
    var c = caret;
    if (!c || c.control !== elt) {
      return undefined;
    }
    caret = null;
    if (!c.snippet.trim()) {
      return undefined;
    }
    var want = c.frac * source.length;
    var best = -1;
    for (var i = source.indexOf(c.snippet); i >= 0; i = source.indexOf(c.snippet, i + 1)) {
      if (best < 0 || Math.abs(i - want) < Math.abs(best - want)) {
        best = i;
      }
    }
    return best < 0 ? undefined : best + c.offset;
  };

  function changed(form) {
    var alert = !!form.querySelector('[role="alert"]');
    return Array.prototype.some.call(form.querySelectorAll("textarea"), function (ta) {
      return ta.value !== ta.defaultValue || (alert && ta.value !== "");
    });
  }
  // Capture, before htmx's own listener on the link: a Cancel with changes
  // goes ahead only once Discard is chosen.
  document.addEventListener("click", function (ev) {
    var c = ev.target && ev.target.closest ? ev.target.closest(CANCELS) : null;
    if (!c || c.vqDiscard || !window.vqAsk) {
      return;
    }
    var form = c.closest("form");
    if (!form || !changed(form)) {
      return;
    }
    ev.preventDefault();
    ev.stopImmediatePropagation();
    window.vqAsk("Discard your changes?", "Discard", function () {
      if (!c.isConnected) {
        return;
      }
      c.vqDiscard = true;
      try {
        c.click();
      } finally {
        c.vqDiscard = false;
      }
    });
  }, true);
})();

// The ticket page's edits in place (VAQ-173). The title ([data-title]):
// a click, or Enter on it, swaps in its box ([data-title-form]); Enter
// saves, Escape puts the title back. The description's editor is read in
// by its Edit (htmx) and takes the focus. After a field saved in place the
// head is swapped: focus goes back to the chip it came from.
// vqOpenField is the keys s p a m l e (ruling V-R14): it opens that
// field's menu or editor, and says whether there was one.
(function () {
  var fieldMenus = { s: "field-status", p: "field-priority", a: "field-assignee", m: "field-milestone", l: "field-add_tag" };
  window.vqOpenField = function (k) {
    if (!document.querySelector("[data-field-bar]")) {
      return false;
    }
    if (k === "e") {
      var tab = document.querySelector('#ticket-doc [role="tab"][data-tab="description"]');
      if (tab && tab.getAttribute("aria-selected") !== "true") {
        tab.click();
      }
      var box = document.querySelector("#ticket-desc textarea");
      if (box) {
        window.vqFocusBox(box);
        return true;
      }
      var edit = document.querySelector("[data-desc-edit]");
      if (!edit) {
        return false;
      }
      edit.click();
      return true;
    }
    var d = document.querySelector('details[data-menu="' + fieldMenus[k] + '"]');
    if (!d) {
      return false;
    }
    d.open = true; // the menus' toggle listener focuses its box or choice
    d.scrollIntoView({ block: "nearest" });
    return true;
  };
  function titleParts(el) {
    var head = el.closest("#ticket-head");
    return head ? { h1: head.querySelector("[data-title]"), form: head.querySelector("[data-title-form]") } : null;
  }
  function openTitle(h1) {
    var t = titleParts(h1);
    if (!t || !t.form) {
      return;
    }
    t.h1.hidden = true;
    t.form.hidden = false;
    var box = t.form.querySelector('input[name="title"]');
    box.focus();
    box.select();
  }
  function closeTitle(form) {
    var t = titleParts(form);
    form.reset();
    // A stale save's "Current title" line goes with the draft it explained.
    var line = form.querySelector("[data-title-current]");
    if (line) {
      line.remove();
    }
    form.hidden = true;
    t.h1.hidden = false;
    t.h1.focus();
  }
  document.addEventListener("click", function (ev) {
    var h1 = ev.target.closest ? ev.target.closest("[data-title]") : null;
    var item = ev.target.closest ? ev.target.closest("[data-title-edit]") : null;
    if (item) {
      // The "…" menu's Edit title, a link to ?edit=title without JavaScript.
      ev.preventDefault();
      var menu = item.closest("details[data-menu]");
      if (menu) {
        menu.open = false;
      }
      h1 = item.closest("#ticket-head").querySelector("[data-title]");
    }
    if (h1) {
      openTitle(h1);
    }
  });
  document.addEventListener("keydown", function (ev) {
    var el = ev.target;
    if (!el.matches || ev.altKey || ev.ctrlKey || ev.metaKey) {
      return;
    }
    if (ev.key === "Enter" && el.matches("[data-title]")) {
      ev.preventDefault();
      openTitle(el);
    } else if (ev.key === "Escape" && el.matches("[data-title-form] input")) {
      ev.preventDefault();
      closeTitle(el.form);
    }
  });
  // The chip a save came from, to focus again in the head that answers.
  var savedFrom = "";
  document.body.addEventListener("htmx:beforeRequest", function (ev) {
    var form = ev.detail && ev.detail.elt;
    if (!form || !form.closest || !form.closest("#ticket-head")) {
      return;
    }
    var field = form.closest("[data-field], details[data-menu]");
    savedFrom = form.matches("[data-title-form]") ? "title" : field ? field.getAttribute("data-menu") || field.getAttribute("data-field") : "";
  });
  // A request that failed (no answer, an error status) never settles a
  // head, so its chip is forgotten here; a successful one is cleared by the
  // head's own afterSettle.
  document.body.addEventListener("htmx:afterRequest", function (ev) {
    if (ev.detail && ev.detail.successful === false) {
      savedFrom = "";
    }
  });
  // A head answering the page's own save names the version it was saved
  // from (data-saved-from) beside its version now (data-version). An open
  // description editor still at that version moves to the new one, so the
  // page's own change (a chip, the title) never makes it stale; an editor
  // at any other version saw a change made elsewhere, and stays as it was,
  // to be refused.
  function carryVersion() {
    var head = document.getElementById("ticket-head");
    var from = head && head.getAttribute("data-saved-from");
    if (!from) {
      return;
    }
    head.removeAttribute("data-saved-from");
    var box = document.querySelector('[data-desc-form] input[name="version"]');
    if (box && box.value === from) {
      box.value = head.getAttribute("data-version");
    }
  }
  // A head swapped under an open, edited title box (a chip saved, a live
  // refresh, a description save) is drawn with the box shut. The draft
  // (text, caret, focus, version) is kept on the way out and put back in
  // the head that arrives. Its version moves to the new head's only when
  // that head names it as the one it was saved from (the page's own
  // change); after any other change it stays, so saving it is refused as
  // stale. A title saved from the box itself carries nothing: the server's
  // answer is the truth (VAQ-253).
  var draft = null;
  function keepDraft(ev) {
    var target = ev.detail && ev.detail.target;
    if (!target || target.id !== "ticket-head" || ev.detail.shouldSwap === false || savedFrom === "title") {
      return;
    }
    var form = target.querySelector("[data-title-form]");
    var input = form && !form.hidden ? form.querySelector('input[name="title"]') : null;
    if (!input || input.value === input.defaultValue) {
      return;
    }
    var v = form.querySelector('input[name="version"]');
    var line = form.querySelector("[data-title-current]");
    draft = {
      current: line ? line.cloneNode(true) : null,
      text: input.value,
      start: input.selectionStart,
      end: input.selectionEnd,
      focused: document.activeElement === input,
      version: v ? v.value : ""
    };
  }
  function putDraftBack() {
    if (!draft) {
      return;
    }
    var d = draft;
    draft = null;
    var head = document.getElementById("ticket-head");
    var form = head && head.querySelector("[data-title-form]");
    var h1 = head && head.querySelector("[data-title]");
    var input = form && form.querySelector('input[name="title"]');
    if (!input) {
      return;
    }
    input.value = d.text;
    var v = form.querySelector('input[name="version"]');
    if (v) {
      v.value = d.version === head.getAttribute("data-saved-from") ? head.getAttribute("data-version") : d.version;
    }
    form.hidden = false;
    if (h1) {
      h1.hidden = true;
    }
    // A draft a stale save kept still names the title now under it.
    if (d.current && h1 && !form.querySelector("[data-title-current]") && h1.textContent !== d.text) {
      d.current.textContent = "Current title: " + h1.textContent;
      var after = form.querySelector("#f-title-error") || input;
      after.parentNode.insertBefore(d.current, after.nextSibling);
    }
    if (d.focused) {
      input.focus({ preventScroll: true });
      input.setSelectionRange(d.start, d.end);
    }
  }
  // A title save refused as stale answers the box with the title now as
  // its value and what was typed as data-draft; it goes in here, so the box
  // counts as edited (the carry above and the busy rule) and Escape puts
  // back the title (VAQ-253).
  function applyDraft() {
    var input = document.querySelector('#ticket-head [data-title-form] input[name="title"][data-draft]');
    if (input) {
      input.value = input.getAttribute("data-draft");
      input.removeAttribute("data-draft");
    }
  }
  document.body.addEventListener("htmx:beforeSwap", keepDraft);
  document.body.addEventListener("htmx:oobBeforeSwap", keepDraft);
  document.body.addEventListener("htmx:oobAfterSwap", function (ev) {
    if (ev.detail && ev.detail.target && ev.detail.target.id === "ticket-head") {
      applyDraft();
      putDraftBack();
    }
  });
  // clickedAt is where a click on the text put the cursor of the editor it
  // opened (vqClickCaret), or nothing: the end.
  function clickedAt(ev, box) {
    var d = ev.detail || {};
    var elt = (d.requestConfig && d.requestConfig.elt) || d.elt;
    return box && elt && window.vqClickCaret ? window.vqClickCaret(elt, box.value) : undefined;
  }
  document.body.addEventListener("htmx:afterSettle", function (ev) {
    applyDraft();
    putDraftBack();
    carryVersion();
    var target = ev.detail && ev.detail.target;
    if (!target) {
      return;
    }
    // An outerHTML swap's target is the element it replaced: read the
    // part that is in the page now.
    if (target.id === "ticket-desc") {
      var dbox = document.querySelector("#ticket-desc textarea");
      window.vqFocusBox(dbox, clickedAt(ev, dbox));
      return;
    }
    if (target.id === "plan") {
      window.vqFocusBox(document.querySelector("#plan [data-plan-form] textarea"));
      return;
    }
    if (target.id === "brief") {
      window.vqFocusBox(document.querySelector("#brief [data-brief-form] textarea"));
      return;
    }
    // A comment's Edit reads its box in: the cursor goes there.
    if (/^c-/.test(target.id)) {
      var cbox = document.getElementById(target.id);
      var cta = cbox && cbox.querySelector("form textarea[data-editor]");
      window.vqFocusBox(cta, clickedAt(ev, cta));
      return;
    }
    if (target.id !== "ticket-head" || !savedFrom) {
      return;
    }
    var head = document.getElementById("ticket-head");
    var again = null;
    if (savedFrom === "title") {
      var form = head.querySelector("[data-title-form]");
      again = form && !form.hidden ? form.querySelector("input") : head.querySelector("[data-title]");
    } else {
      var d = head.querySelector('details[data-menu="' + savedFrom + '"]') || head.querySelector('[data-field="' + savedFrom + '"] summary');
      again = d && d.matches("details") ? (d.open ? d.querySelector("input") : d.querySelector("summary")) : d;
    }
    savedFrom = "";
    if (again && (!document.activeElement || document.activeElement === document.body)) {
      again.focus({ preventScroll: true });
    }
  });
})();

// A refused form re-renders its page with 422 at the top, so its message
// can be off-screen (VAQ-209). On load the first invalid field in main is
// scrolled to the middle and focused (without a second scroll); with none,
// the first error alert in main (never the toast, which sits outside it)
// is scrolled into view. A page with neither never scrolls.
(function () {
  function show() {
    var main = document.querySelector("main");
    if (!main) {
      return;
    }
    var field = main.querySelector('[aria-invalid="true"]');
    if (field) {
      field.scrollIntoView({ block: "center" });
      field.focus({ preventScroll: true });
      return;
    }
    var alert = main.querySelector('[role="alert"]');
    if (alert) {
      alert.scrollIntoView({ block: "center" });
    }
  }
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", show);
  } else {
    show();
  }
})();

// Decision cards (VAQ-172), on the inbox and the ticket page alike
// ([data-decision]). When a card leaves after an answer, focus goes to the
// next card, else the one before; a refused card comes back focused, so
// it holds (data-hold). The answer can race a refresh of the part around
// the card (the stream's, or the answer's own): the card may be replaced
// by a copy before its answer comes back, or the next card by a new one
// after. So the cards are remembered by id when the answer is sent, while
// the card is in the page, and looked up again after each swap settles:
// once the answered card is gone and nothing else has the focus, the next
// card takes it. An answer that comes back after its card was replaced is
// swapped into the live copy (VAQ-219); a failed one leaves the card,
// toasts, and owes no focus.
(function () {
  if (!document.querySelector("[data-inbox], [data-ticket-decisions]")) {
    return;
  }
  function shown(el) {
    return el.checkVisibility ? el.checkVisibility() : el.getClientRects().length > 0;
  }
  var pending = null; // {answered, next}: card id, data-card value
  document.addEventListener("htmx:beforeRequest", function (ev) {
    var elt = ev.detail && ev.detail.elt;
    var card = elt && elt.tagName === "FORM" && elt.closest ? elt.closest("[data-decision]") : null;
    if (!card) {
      return;
    }
    var box = card.closest("[data-inbox], [data-ticket-decisions]") || document;
    var list = Array.prototype.slice.call(box.querySelectorAll("[data-card]")).filter(shown);
    var at = list.indexOf(card);
    var next = at < 0 ? null : list[at + 1] || list[at - 1] || null;
    var mine = { answered: card.id, next: next ? next.dataset.card : "" };
    pending = mine;
    var nowhere = false; // the answer's card is gone, with no copy to take it
    // afterRequest is sent to the form, and beforeSwap to the card the
    // answer targets: each hears it even when a refresh has taken it out
    // of the page (VAQ-219). Then the answer belongs on the live copy of
    // its card: a refusal's sentence shows there, a taken answer removes
    // it. With no copy left, or a copy the owner is at work in (a field
    // focused or holding unsent text: the busy rule), nothing is swapped
    // and a refusal's sentence is a toast.
    function retarget(e) {
      if (e.target !== card) {
        return; // a swap inside the card, such as Show plan's
      }
      card.removeEventListener("htmx:beforeSwap", retarget);
      var d = e.detail;
      if (!d.shouldSwap || card.isConnected) {
        return;
      }
      var live = document.getElementById(mine.answered);
      if (live && !window.vqEditing(live)) {
        d.target = live;
        return;
      }
      d.shouldSwap = false;
      nowhere = true;
      var t = document.createElement("template");
      t.innerHTML = d.serverResponse || "";
      var why = t.content.querySelector("[data-card-error]");
      if (why && why.textContent.trim() && window.vqToast) {
        window.vqToast(why.textContent.trim());
      }
    }
    card.addEventListener("htmx:beforeSwap", retarget);
    elt.addEventListener("htmx:afterRequest", function done(e) {
      elt.removeEventListener("htmx:afterRequest", done);
      card.removeEventListener("htmx:beforeSwap", retarget); // when none came
      var xhr = e.detail && e.detail.xhr;
      if (!e.detail.successful) {
        // An error answer or none: the card stays as it was, and no
        // focus is owed (Review Focus 4).
        if (pending === mine) {
          pending = null;
        }
        if (window.vqToast) {
          window.vqToast("The answer couldn't be sent. Try again.");
        }
        return;
      }
      // A refusal is settled here and now: the swap (and its settle, with
      // htmx's settle delay 0) ran before afterRequest, so the refused card
      // is in place. It takes the focus once, and nothing more is owed;
      // a record left behind would pull the focus back at a later swap.
      // Only when the owner hasn't moved on, as in settle: a late answer
      // never takes the focus from a field elsewhere.
      var refused = xhr && (xhr.responseText || "").trim() !== "";
      if (refused && pending === mine) {
        pending = null;
        var again = nowhere ? null : document.getElementById(mine.answered);
        var a = document.activeElement;
        var free = !a || a === document.body || (again && again.contains(a));
        if (free && again && again.hasAttribute("data-hold")) {
          again.focus({ preventScroll: true });
        }
      }
    });
  });
  function settle() {
    if (!pending) {
      return;
    }
    if (document.getElementById(pending.answered)) {
      return; // still shown: a refresh read before the answer
    }
    var p = pending;
    pending = null;
    var a = document.activeElement;
    if (a && a !== document.body) {
      return; // the owner has moved on
    }
    var next = p.next ? document.querySelector('[data-card="' + CSS.escape(p.next) + '"]') : null;
    var target = next ? window.vqFocusTarget(next) : null;
    if (target) {
      target.focus({ preventScroll: true });
      next.scrollIntoView({ block: "nearest" });
    }
  }
  document.addEventListener("htmx:afterSettle", settle);
  // An answer taken leaves an empty swap, which settles nothing; its
  // HX-Trigger-After-Settle vq:refresh comes to the body then. Heard in
  // the capture phase, before the refresh it asks for checks the busy
  // rule, so the next card has the focus by then: a refused card it
  // lands on holds (data-hold), and keeps its sentence.
  document.addEventListener("vq:refresh", settle, true);
})();

// The inbox (VAQ-172). Its keys, only on [data-inbox] and never while
// typing in a field (Review Focus 5): 1 to 9 choose the focused card's
// option ([data-option]: moving on where the option pairs, Go on an On
// hold card), Shift+1 to 9 choose it and hold ([data-option-hold],
// VAQ-222), n opens its note, o opens its first ticket (j and k are the
// shortcuts' own). Dismiss hides a lapsed claim in this browser
// (vq:inbox-dismissed: event seq to when it was dismissed, pruned after
// 24 hours, when Check has dropped the lapse anyway).
(function () {
  if (!document.querySelector("[data-inbox]")) {
    return;
  }
  function typing(el) {
    return !!el && (el.tagName === "INPUT" || el.tagName === "TEXTAREA" || el.tagName === "SELECT" || el.isContentEditable);
  }
  function focusedCard() {
    var a = document.activeElement;
    var card = a && a.closest ? a.closest("[data-decision]") : null;
    return card && card.closest("[data-inbox]") ? card : null;
  }
  document.addEventListener("keydown", function (ev) {
    if (ev.metaKey || ev.ctrlKey || ev.altKey || typing(ev.target) || document.querySelector("dialog[open]")) {
      return;
    }
    var card = focusedCard();
    if (!card) {
      return;
    }
    var k = ev.key;
    // Shift+1 to 9 choose the option and hold it (VAQ-222): ev.code, since
    // Shift turns the key into "!" and the like, differently per layout.
    var digit = /^Digit([1-9])$/.exec(ev.code || "");
    if (ev.shiftKey && digit) {
      var h = card.querySelector('[data-option-hold="' + digit[1] + '"]');
      if (h) {
        h.click();
      }
    } else if (/^[1-9]$/.test(k)) {
      var b = card.querySelector('[data-option="' + k + '"]');
      if (b) {
        b.click();
      }
    } else if (k === "n") {
      var note = card.querySelector("details[data-note]");
      if (note) {
        note.open = true;
        var box = note.querySelector("textarea");
        if (box) {
          box.focus();
        }
      }
    } else if (k === "o") {
      var link = card.querySelector("[data-ticket-link]");
      if (link) {
        window.location.href = link.href;
      }
    } else {
      return;
    }
    ev.preventDefault();
  });

  var key = "vq:inbox-dismissed";
  var day = 24 * 60 * 60 * 1000;
  function load() {
    try {
      var all = JSON.parse(window.localStorage.getItem(key) || "{}") || {};
      var kept = {};
      Object.keys(all).forEach(function (seq) {
        if (Date.now() - all[seq] < day) {
          kept[seq] = all[seq];
        }
      });
      return kept;
    } catch (e) {
      return {};
    }
  }
  function save(d) {
    try {
      window.localStorage.setItem(key, JSON.stringify(d));
    } catch (e) {
      // the row still hides for this page
    }
  }
  function apply() {
    var d = load();
    save(d); // pruned
    document.querySelectorAll('[data-inbox-group="check"]').forEach(function (group) {
      var shown = 0;
      group.querySelectorAll("[data-lapse]").forEach(function (row) {
        row.hidden = !!d[row.dataset.lapse];
        if (!row.hidden) {
          shown++;
        }
        var b = row.querySelector("[data-dismiss]");
        if (b) {
          b.hidden = false;
        }
      });
      group.hidden = shown === 0;
      var count = group.querySelector("[data-group-count]");
      if (count) {
        count.textContent = String(shown);
      }
    });
  }
  document.addEventListener("click", function (ev) {
    var b = ev.target.closest ? ev.target.closest("[data-inbox] [data-dismiss]") : null;
    if (!b) {
      return;
    }
    var row = b.closest("[data-lapse]");
    var d = load();
    d[row.dataset.lapse] = Date.now();
    save(d);
    apply();
  });
  apply();
  document.body.addEventListener("htmx:afterSettle", apply);
  // /decisions/{id} lands here at the card: give it the keyboard focus.
  var m = /^#decision-([0-9A-Za-z]+)$/.exec(window.location.hash);
  var card = m ? document.getElementById("decision-" + m[1]) : null;
  if (card) {
    card.focus({ preventScroll: true });
  }
})();

// Git names link after the page loads (VAQ-226, AA-R4). The ticket page
// draws each path, commit, branch and tag it finds as a span[data-git]; the
// root's data-git-links names the route that says which the repo has. One
// request per load and swap asks for every span not asked yet (the likely
// names first, at most 200: a bare one-word branch candidate comes last;
// a span asked and still waiting is not asked again, so the settles of
// other swaps cost nothing), and each answered key becomes an
// <a> around the span's own child nodes. The href comes from the answer and
// only when it is a page of this app (one leading /); nothing is parsed as
// HTML.
(function () {
  var MAX = 200;
  function rank(kind, ref) {
    if (kind !== "branch") { return 0; }
    return /[\/\-0-9]/.test(ref) ? 1 : 2;
  }
  function safeHref(h) {
    return typeof h === "string" && /^\/(?!\/)/.test(h) && !/[\\\u0000-\u001f\u007f-\u009f]/.test(h);
  }
  // held is whether el sits in a part the busy rule holds (a live part the
  // owner is using, or a panel with unsent text): its names are left for
  // the next settle, never rewritten under the owner.
  function held(el) {
    var part = el.closest("[data-live]") || el.closest("[data-tab-panel]");
    return !!part && ((window.vqBusy && window.vqBusy(part)) || window.vqEditing(part));
  }
  function resolveGitLinks() {
    var root = document.querySelector("[data-git-links]");
    if (!root || !window.fetch) { return; }
    var url = root.getAttribute("data-git-links");
    var spans = Array.prototype.slice.call(root.querySelectorAll("span[data-git]:not([data-git-done]):not([data-git-asked])")).filter(function (el) { return !held(el); });
    if (!url || spans.length === 0) { return; }
    var order = spans.map(function (el, i) {
      var kind = el.getAttribute("data-git");
      var ref = el.getAttribute("data-git-ref") || "";
      return { el: el, i: i, key: kind + ":" + ref, r: rank(kind, ref) };
    });
    order.sort(function (a, b) { return a.r - b.r || a.i - b.i; });
    var keys = [];
    var seen = {};
    var asked = [];
    order.forEach(function (o) {
      if (!seen[o.key]) {
        if (keys.length >= MAX) { return; }
        seen[o.key] = true;
        keys.push(o.key);
      }
      asked.push(o);
    });
    var params = new URLSearchParams();
    keys.forEach(function (k) { params.append("q", k); });
    asked.forEach(function (o) { o.el.setAttribute("data-git-asked", ""); });
    fetch(url + "?" + params.toString(), { credentials: "same-origin" })
      .then(function (r) {
        // Anything but a JSON answer (a redirect to a page) is final: the
        // spans stay marked, so later swaps don't ask again.
        if (r.status === 503) { throw new Error("busy"); } // the server is reading other repositories: names stay text, asked again at the next swap
        var json = !window.vqSignedOut(r) && r.ok && /json/.test(r.headers.get("Content-Type") || "");
        return json ? r.json() : null;
      })
      .then(function (answer) {
        var links = answer && answer.links;
        asked.forEach(function (o) {
          var el = o.el;
          if (!el.isConnected) { return; }
          if (held(el)) { el.removeAttribute("data-git-asked"); return; }
          var hit = links && Object.prototype.hasOwnProperty.call(links, o.key) ? links[o.key] : null;
          if (hit && safeHref(hit.href)) {
            var a = document.createElement("a");
            a.setAttribute("href", hit.href);
            if (typeof hit.title === "string") { a.setAttribute("title", hit.title); }
            while (el.firstChild) { a.appendChild(el.firstChild); }
            el.replaceWith(a);
          } else {
            el.setAttribute("data-git-done", "");
          }
        });
      })
      .catch(function () { // the network failed or the server was busy: ask again at the next swap
        asked.forEach(function (o) { o.el.removeAttribute("data-git-asked"); });
      });
  }
  // A commits section the server was too busy to read (503, Retry-After)
  // still swaps in its note; any other 503 stays an error.
  document.body.addEventListener("htmx:beforeSwap", function (ev) {
    var d = ev.detail || {};
    if (d.xhr && d.xhr.status === 503 && d.xhr.getResponseHeader("Retry-After") && d.target && d.target.id === "commits") {
      d.shouldSwap = true;
      d.isError = false;
    }
  });
  document.addEventListener("DOMContentLoaded", resolveGitLinks);
  if (document.readyState !== "loading") { resolveGitLinks(); }
  document.addEventListener("htmx:afterSettle", resolveGitLinks);
})();

// Bulk select in the list (VAQ-179, AB-R13). Every list row has a box
// (input[data-select], a member of #vq-bulk, hidden until this runs). The
// selection is a set of ticket keys for the page: x toggles the focused
// row, Shift+click selects the rows from the last one picked, Escape clears
// it. #vq-bulk shows while anything is selected, with its count; more than
// 100 disables it. A refresh of #list checks the rows still shown again and
// forgets the rest. The bar's menus are submit buttons; the form is sent
// with htmx and answers with vq:bulk-done: its message is the toast, the
// failed keys stay selected and the others are cleared.
(function () {
  var MAX = 100;
  var selected = new Map(); // key → the version it had when picked
  var note = ""; // what left the selection, until the next pick
  var anchor = "";
  function bar() { return document.getElementById("vq-bulk"); }
  function boxes() { return Array.prototype.slice.call(document.querySelectorAll("input[data-select]")); }
  function keyOf(box) { return box.value.split("@")[0]; }
  // The version the row was drawn at, which a refresh renews: a pick takes
  // it, and the picked one is kept apart in the Map.
  function versionOf(box) { return box.dataset.version || ""; }
  function pick(box) { if (!selected.has(keyOf(box))) { selected.set(keyOf(box), versionOf(box)); } }
  function shown(box) {
    var row = box.closest("li") || box;
    return row.checkVisibility ? row.checkVisibility() : row.getClientRects().length > 0;
  }
  // render draws the selection: the boxes, the bar's visibility and count.
  function render() {
    var form = bar();
    if (!form) {
      return;
    }
    boxes().forEach(function (b) {
      b.hidden = false;
      b.checked = selected.has(keyOf(b));
      b.value = keyOf(b) + "@" + versionOf(b);
    });
    var n = selected.size;
    form.hidden = n === 0 && !note;
    var noteEl = form.querySelector("[data-bulk-note]");
    if (noteEl) {
      noteEl.textContent = note;
      noteEl.hidden = !note;
    }
    form.querySelector("[data-bulk-count]").textContent = n + " selected";
    // With only a note showing there is nothing to change.
    form.querySelectorAll("details[data-menu], [data-bulk-clear], [data-bulk-count]").forEach(function (el) { el.hidden = n === 0; });
    var over = n > MAX;
    var limit = form.querySelector("[data-bulk-limit]");
    if (limit) {
      limit.hidden = !over;
    }
    form.querySelectorAll("button[type=submit]").forEach(function (b) { b.disabled = over; });
    if (n === 0) {
      anchor = "";
      closeMenus();
    }
  }
  function closeMenus() {
    var form = bar();
    if (form) {
      form.querySelectorAll("details[open]").forEach(function (d) { d.open = false; });
    }
  }
  document.addEventListener("click", function (ev) {
    var box = ev.target.closest ? ev.target.closest("input[data-select]") : null;
    if (!box) {
      return;
    }
    if (ev.shiftKey && anchor) {
      var list = boxes().filter(shown);
      var a = list.findIndex(function (b) { return keyOf(b) === anchor; });
      var z = list.indexOf(box);
      if (a >= 0 && z >= 0) {
        list.slice(Math.min(a, z), Math.max(a, z) + 1).forEach(function (b) {
          if (box.checked) { pick(b); } else { selected.delete(keyOf(b)); }
        });
      }
    }
    if (box.checked) { pick(box); } else { selected.delete(keyOf(box)); }
    anchor = keyOf(box);
    note = "";
    render();
  });
  // The bar posts the version a row had when it was picked, not the one a
  // refresh drew, so a change made meanwhile fails that row alone. It is
  // written into the post as it is sent, and render puts the drawn one back.
  document.addEventListener("submit", function (ev) {
    if (ev.target.id !== "vq-bulk") {
      return;
    }
    boxes().forEach(function (b) {
      if (b.checked && selected.has(keyOf(b))) {
        b.value = keyOf(b) + "@" + selected.get(keyOf(b));
      }
    });
  }, true);
  document.addEventListener("htmx:afterRequest", function (ev) {
    if (ev.target && ev.target.id === "vq-bulk") {
      render();
    }
  });
  document.addEventListener("click", function (ev) {
    if (ev.target.closest && ev.target.closest("[data-bulk-clear]")) {
      note = "";
      window.vqBulkClear(false);
      render();
    }
  });
  window.vqToggleRow = function () {
    var active = document.activeElement;
    var row = active && active.closest ? active.closest("[data-card]") : null;
    var box = row ? row.querySelector("input[data-select]") : null;
    if (!box || !bar()) {
      return false;
    }
    if (selected.has(keyOf(box))) { selected.delete(keyOf(box)); } else { pick(box); }
    anchor = keyOf(box);
    note = "";
    render();
    return true;
  };
  // vqBulkClear empties the selection. With guard it does so only when
  // nothing else is open for Escape to close.
  window.vqBulkCount = function () { return selected.size; };
  window.vqBulkClear = function (guard) {
    var form = bar();
    if (!form || (selected.size === 0 && !note)) {
      return false;
    }
    if (guard && (form.querySelector("details[open]") || document.querySelector("details[data-menu][open], #vq-sidebar[data-open]"))) {
      return false;
    }
    selected.clear();
    note = "";
    render();
    return true;
  };
  var menus = { s: "bulk-status", p: "bulk-priority", a: "bulk-assignee", m: "bulk-milestone", l: "bulk-tags" };
  window.vqOpenBulk = function (k) {
    var form = bar();
    if (!form || selected.size === 0 || !menus[k]) {
      return false;
    }
    var d = form.querySelector('details[data-menu="' + menus[k] + '"]');
    if (!d) {
      return false;
    }
    d.open = true;
    var first = d.querySelector("[data-menu-focus], button");
    if (first) {
      first.focus({ preventScroll: true });
    }
    form.scrollIntoView({ block: "nearest" });
    return true;
  };
  // A refresh of #list waits while a bar menu is open or a tag is typed.
  window.vqBulkHolds = function () {
    var form = bar();
    if (!form || form.hidden) {
      return false;
    }
    var tag = form.querySelector("[data-bulk-tag]");
    return !!form.querySelector("details[open]") || !!(tag && tag.value !== "");
  };
  // Add tag: the typed name goes in the button's value as it is sent.
  document.addEventListener("click", function (ev) {
    var add = ev.target.closest ? ev.target.closest("[data-bulk-add]") : null;
    if (!add) {
      return;
    }
    var box = document.querySelector("[data-bulk-tag]");
    var name = box ? box.value.trim() : "";
    if (!name) {
      ev.preventDefault();
      if (box) { box.focus(); }
      return;
    }
    add.value = "add_tag:" + name;
  });
  document.addEventListener("keydown", function (ev) {
    if (ev.key === "Enter" && ev.target.matches && ev.target.matches("[data-bulk-tag]")) {
      ev.preventDefault();
      var add = document.querySelector("[data-bulk-add]");
      if (add) { add.click(); }
    }
  });
  document.body.addEventListener("vq:bulk-done", function (ev) {
    var d = ev.detail || {};
    if (d.message && window.vqToast) {
      window.vqToast(d.message, !d.error);
    }
    var failed = Array.isArray(d.failed) ? d.failed : [];
    if (failed.length) {
      selected.forEach(function (v, k) { if (failed.indexOf(k) < 0) { selected.delete(k); } });
    } else if (!d.error) {
      selected.clear();
    }
    note = "";
    var tag = document.querySelector("[data-bulk-tag]");
    if (tag) { tag.value = ""; }
    closeMenus();
    render();
  });
  // A refresh of the list (or the next page of a group) brings new boxes:
  // the rows still shown are checked again, the rest drop out.
  function reapply() {
    if (!bar()) {
      return;
    }
    // A row that is no longer shown (gone, filtered out, or moved into a
    // closed group such as Done) leaves the selection, and the bar says so.
    var shownKeys = new Set(boxes().filter(function (b) { return !b.closest("details[data-paged]:not([open])"); }).map(keyOf));
    var left = 0;
    selected.forEach(function (v, k) { if (!shownKeys.has(k)) { selected.delete(k); left++; } });
    if (left) {
      note = left === 1 ? "1 selected row changed and was unselected." : left + " selected rows changed and were unselected.";
    }
    render();
  }
  document.addEventListener("htmx:afterSettle", reapply);
  document.addEventListener("DOMContentLoaded", render);
  if (document.readyState !== "loading") { render(); }
})();

// Quick create (VAQ-177, AB-R2): c, or the top bar's New ticket, opens
// #vq-create over the page. The project is the page's, else the last one
// used, else the first. Enter in the title creates the ticket and the
// dialog closes; the toast names it and links Open. More fields fetches the
// new-ticket form's other fields and again, keeping the description,
// priority, tags and parent, when the project changes.
(function () {
  var KEY = "vq:create-project";
  function dlg() { return document.getElementById("vq-create"); }
  function form() { return document.getElementById("vq-create-form"); }
  function pick() { var f = form(); return f ? f.querySelector("[name=project]") : null; }
  function field(name) { var f = form(); return f ? f.querySelector("[name=" + name + "]") : null; }
  function remembered() {
    try { return window.localStorage.getItem(KEY) || ""; } catch (e) { return ""; }
  }
  function remember(key) {
    try { window.localStorage.setItem(KEY, key); } catch (e) { /* no storage: fine */ }
  }
  function hasProject(key) {
    var s = pick();
    return !!key && !!s && Array.prototype.some.call(s.options, function (o) { return o.value === key; });
  }
  // The extra fields are loaded once More fields is first pressed and stay
  // in the form; Fewer fields only hides them, so what was typed is kept and
  // posted (VAQ-282). loaded() is the more flag, shown() is the box open.
  function loaded() {
    var flag = field("more");
    return !!flag && flag.value === "1";
  }
  function more() {
    var box = document.getElementById("vq-create-fields");
    return loaded() && !!box && !box.hidden;
  }
  function fullLink() {
    var f = form();
    var a = f && f.querySelector("[data-create-full]");
    var s = pick();
    if (!a || !s) { return; }
    var title = field("title");
    var href = "/p/" + encodeURIComponent(s.value) + "/new";
    if (title && title.value) {
      href += "?title=" + encodeURIComponent(title.value);
    }
    a.setAttribute("href", href);
  }
  function fetchFields(keep) {
    var f = form();
    var q = new URLSearchParams();
    ["body", "priority", "tags", "parent", "draft"].forEach(function (n) {
      var el = keep ? f.querySelector("[name=" + n + "]") : null;
      if (el && el.value) { q.set(n, el.value); }
    });
    var url = "/p/" + encodeURIComponent(pick().value) + "/new/fields" + (q.toString() ? "?" + q.toString() : "");
    window.htmx.ajax("GET", url, { target: "#vq-create-fields", swap: "innerHTML" });
  }
  function setMore(on, keep) {
    var f = form();
    var box = document.getElementById("vq-create-fields");
    var btn = f && f.querySelector("[data-create-more]");
    var flag = field("more");
    var shut = field("shut");
    if (!f || !box || !btn || !flag || !shut) { return; }
    btn.setAttribute("aria-expanded", on ? "true" : "false");
    btn.textContent = on ? "Fewer fields" : "More fields";
    shut.value = on ? "" : (loaded() ? "1" : "");
    box.hidden = !on;
    if (!on) { return; }
    if (loaded()) { return; } // opened before: the fields are all there
    flag.value = "1";
    fetchFields(keep);
  }
  // clearFields drops the extra fields for good: a fresh dialog.
  function clearFields() {
    var box = document.getElementById("vq-create-fields");
    var flag = field("more");
    if (!box || !flag) { return; }
    box.dispatchEvent(new CustomEvent("vq:unmount", { bubbles: true })); // its editor goes with it
    box.innerHTML = "";
    flag.value = "";
  }
  function reset() {
    var f = form();
    if (!f) { return; }
    f.reset();
    f.querySelectorAll("[role=alert]").forEach(function (a) { a.remove(); });
    f.querySelectorAll("[aria-invalid]").forEach(function (a) { a.removeAttribute("aria-invalid"); });
    clearFields();
    setMore(false);
  }
  // vqQuickCreate opens the dialog; false when the page has none (no
  // project to create in).
  window.vqQuickCreate = function (opts) {
    var d = dlg();
    if (!d || !form()) {
      return false;
    }
    opts = opts || {};
    if (!d.open) {
      reset();
      var key = [opts.project, remembered()].find(hasProject);
      if (key) { pick().value = key; }
      if (opts.title) { field("title").value = opts.title; }
      fullLink();
      d.showModal();
    }
    var t = field("title");
    if (t) { t.focus(); }
    return true;
  };
  document.addEventListener("click", function (ev) {
    var a = ev.target.closest ? ev.target.closest("a[data-quick-create]") : null;
    if (!a || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) { return; }
    var m = /^\/p\/([^/]+)\/new/.exec(a.getAttribute("href") || "");
    if (window.vqQuickCreate({ project: m ? decodeURIComponent(m[1]) : "" })) {
      ev.preventDefault();
    }
  });
  document.addEventListener("click", function (ev) {
    var d = dlg();
    if (d && d.open && ev.target === d) {
      var r = d.getBoundingClientRect();
      if (ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom) {
        d.close();
      }
    }
    if (d && d.open && ev.target.closest && ev.target.closest("[data-create-close]")) {
      d.close();
    }
    var btn = ev.target.closest ? ev.target.closest("[data-create-more]") : null;
    if (btn) {
      setMore(!more(), true);
    }
  });
  document.addEventListener("change", function (ev) {
    if (ev.target.matches && ev.target.matches("#vq-create-form [name=project]")) {
      fullLink();
      // The fields belong to the project: fetched again for the new one,
      // collapsed or not, keeping what was typed.
      if (loaded()) { fetchFields(true); }
    }
  });
  document.addEventListener("input", function (ev) {
    if (ev.target.matches && ev.target.matches("#vq-create-form [name=title]")) { fullLink(); }
  });
  // A refusal comes back as 422 and replaces the form; it is swapped in,
  // and the first refused field takes focus.
  document.body.addEventListener("htmx:beforeSwap", function (ev) {
    var cfg = ev.detail && ev.detail.requestConfig;
    if (cfg && cfg.verb === "post" && cfg.path === "/tickets/new" && ev.detail.xhr.status === 422) {
      ev.detail.shouldSwap = true;
      ev.detail.isError = false;
    }
  });
  document.addEventListener("htmx:afterSettle", function (ev) {
    var cfg = ev.detail && ev.detail.requestConfig;
    if (cfg && cfg.verb === "post" && cfg.path === "/tickets/new") {
      var bad = document.querySelector("#vq-create-form [aria-invalid=true]");
      if (bad && bad.matches("textarea[data-editor]")) {
        window.vqFocusBox(bad);
      } else if (bad) {
        bad.focus();
      }
      fullLink();
    }
  });
  document.body.addEventListener("vq:created", function (ev) {
    var d = ev.detail || {};
    var s = pick();
    if (s) { remember(s.value); }
    var c = dlg();
    if (c && c.open) { c.close(); }
    reset();
    if (d.message && window.vqToast) {
      window.vqToast(d.message, true, d.href, "Open");
    }
  });
})();

// The command palette (VAQ-177, AB-R1 and AB-R3): Cmd or Ctrl+K and / open
// #vq-palette; the sidebar's search box opens it carrying its text. The
// rows come from GET /palette as the text changes (80 ms after the last
// key, an earlier request aborted). Arrow keys move aria-activedescendant,
// Enter runs the row, Escape closes and focus goes back. A row is a link, or
// a button that opens a field menu (the bulk bar's with a selection, else the
// ticket page's), quick create or Save view; nothing here writes.
(function () {
  var dlg = document.getElementById("vq-palette");
  var input = document.getElementById("vq-palette-input");
  var list = document.getElementById("vq-palette-list");
  if (!dlg || !input || !list) {
    return;
  }
  var timer = 0;
  var ctl = null;
  var opener = null;
  var active = -1;
  var waiting = false; // Enter pressed before the rows arrived
  var closedAt = 0; // the browser puts focus back on the box as it closes: that is not a reason to open
  function rows() { return Array.prototype.slice.call(list.querySelectorAll('[role="option"]')); }
  function mark(i) {
    var r = rows();
    if (!r.length) {
      active = -1;
      input.removeAttribute("aria-activedescendant");
      return;
    }
    active = (i + r.length) % r.length;
    r.forEach(function (el, n) { el.setAttribute("aria-selected", n === active ? "true" : "false"); });
    input.setAttribute("aria-activedescendant", r[active].id);
    r[active].scrollIntoView({ block: "nearest" });
  }
  function params() {
    var q = new URLSearchParams();
    q.set("q", input.value);
    var p = document.querySelector("[data-project]");
    if (p) { q.set("project", p.getAttribute("data-project")); }
    var t = document.querySelector("#ticket-head[data-ticket]");
    if (t) { q.set("ticket", t.getAttribute("data-ticket")); }
    if (document.getElementById("list")) {
      q.set("list", "1");
      var n = window.vqBulkCount ? window.vqBulkCount() : 0;
      if (n > 0) { q.set("selected", String(n)); }
    }
    return q.toString();
  }
  function load() {
    timer = 0;
    if (ctl) { ctl.abort(); }
    ctl = new AbortController();
    var mine = ctl;
    fetch("/palette?" + params(), { signal: mine.signal }).then(function (res) {
      return !window.vqSignedOut(res) && res.ok ? res.text() : Promise.reject(new Error("palette " + res.status));
    }).then(function (html) {
      if (ctl !== mine) { return; }
      ctl = null;
      list.innerHTML = html;
      mark(0);
      if (waiting) {
        waiting = false;
        run();
      }
    }).catch(function () {
      // Aborted or offline: the rows stay as they were, and an Enter that
      // waited for these rows is dropped, so a later load runs nothing.
      if (ctl === mine) {
        ctl = null;
        waiting = false;
      }
    });
  }
  function open(text) {
    if (dlg.open) {
      input.focus();
      return true;
    }
    if (document.querySelector("dialog[open]")) {
      return false;
    }
    // A menu left open behind the palette would take its first Escape.
    document.querySelectorAll("details[data-menu][open]").forEach(function (d) { d.open = false; });
    var a = document.activeElement;
    opener = a && a !== document.body ? a : null;
    input.value = text || "";
    list.innerHTML = "";
    dlg.showModal();
    input.focus();
    load();
    return true;
  }
  window.vqPalette = { open: open };
  function run() {
    var r = rows()[active];
    var el = r ? r.querySelector("a, button") : null;
    if (!el) { return; }
    if (el.tagName === "A") {
      window.location.href = el.getAttribute("href");
      return;
    }
    el.click();
  }
  function shut() {
    closedAt = Date.now();
    dlg.close();
  }
  dlg.addEventListener("click", function (ev) {
    if (ev.target.closest && ev.target.closest("[data-palette-close]")) { shut(); }
  });
  function finish(fn) {
    shut(); // the close handler puts focus back first
    // After this click has reached the document, whose handlers close a
    // menu clicked outside of: the one fn opens would shut at once.
    setTimeout(fn, 0);
  }
  input.addEventListener("input", function () {
    clearTimeout(timer);
    timer = setTimeout(load, 80);
  });
  input.addEventListener("keydown", function (ev) {
    if (ev.key === "ArrowDown") {
      ev.preventDefault();
      mark(active + 1);
    } else if (ev.key === "Enter") {
      ev.preventDefault();
      if (timer || ctl) {
        // The rows for what was just typed haven't come: run the first when they do.
        if (timer) { clearTimeout(timer); load(); }
        waiting = true;
      } else {
        run();
      }
    } else if (ev.key === "ArrowUp") {
      ev.preventDefault();
      mark(active - 1);
    }
  });
  list.addEventListener("click", function (ev) {
    var b = ev.target.closest ? ev.target.closest("button") : null;
    if (!b) { return; }
    var key = b.getAttribute("data-palette-field");
    var pe = document.querySelector("[data-project]");
    var project = pe ? pe.getAttribute("data-project") : "";
    if (key) {
      finish(function () { if (!(window.vqOpenBulk && window.vqOpenBulk(key))) { window.vqOpenField(key); } });
    } else if (b.hasAttribute("data-palette-create")) {
      // With no project to create in there is no dialog: the forms, as c goes.
      finish(function () {
        if (!window.vqQuickCreate || !window.vqQuickCreate({ project: project })) {
          window.location.href = project ? "/p/" + project + "/new" : "/projects/new";
        }
      });
    } else if (b.hasAttribute("data-palette-save-view")) {
      finish(function () {
        var d = document.querySelector('details[data-menu="save-view"]');
        if (d) {
          d.open = true;
          var f = d.querySelector("[data-menu-focus]");
          if (f) { f.focus(); }
        }
      });
    }
  });
  list.addEventListener("pointermove", function (ev) {
    var li = ev.target.closest ? ev.target.closest('[role="option"]') : null;
    var i = li ? rows().indexOf(li) : -1;
    if (i >= 0 && i !== active) { mark(i); }
  });
  dlg.addEventListener("click", function (ev) {
    if (ev.target === dlg) {
      var r = dlg.getBoundingClientRect();
      if (ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom) {
        shut();
      }
    }
  });
  dlg.addEventListener("cancel", function () { closedAt = Date.now(); });
  dlg.addEventListener("close", function () {
    clearTimeout(timer);
    timer = 0;
    waiting = false;
    if (ctl) { ctl.abort(); ctl = null; }
    if (opener && opener.isConnected) {
      opener.focus({ preventScroll: true });
    }
    opener = null;
  });
  // The sidebar's search box opens the palette, carrying its text; without
  // JavaScript it is the search form.
  function fromBox(ev) {
    var box = ev.target.closest ? ev.target.closest("[data-palette-open]") : null;
    if (!box || dlg.open || Date.now() - closedAt < 300) {
      return;
    }
    var text = box.value;
    box.value = "";
    open(text);
    opener = box;
  }
  // The box opens a dialog once JavaScript runs; the page as served (and
  // without JavaScript) is a plain search form.
  document.querySelectorAll("[data-palette-open]").forEach(function (box) {
    box.setAttribute("aria-haspopup", "dialog");
  });
  document.addEventListener("focusin", fromBox);
  document.addEventListener("click", fromBox);
  document.addEventListener("input", fromBox);
})();

// Open on phone (VAQ-300, hosted mode only): the top bar's button opens the
// dialog and loads its body, the code and the public address, for the page
// as it is now (its path and query, which a filter may have changed since
// it was served). The close button, Escape and a click on the backdrop
// close it.
(function () {
  var dlg = document.getElementById("vq-phone");
  var body = document.getElementById("vq-phone-body");
  if (!dlg || !body) {
    return;
  }
  var ctl = null;
  function open() {
    if (dlg.open) { return; }
    if (ctl) { ctl.abort(); }
    ctl = new AbortController();
    var mine = ctl;
    body.innerHTML = "";
    dlg.showModal();
    var path = window.location.pathname + window.location.search;
    fetch("/phone?path=" + encodeURIComponent(path), { signal: mine.signal }).then(function (res) {
      return !window.vqSignedOut(res) && res.ok ? res.text() : Promise.reject(new Error("phone " + res.status));
    }).then(function (html) {
      if (ctl !== mine) { return; }
      ctl = null;
      body.innerHTML = html;
    }).catch(function () {
      if (ctl === mine) {
        ctl = null;
        if (dlg.open) { body.textContent = "The code couldn't be loaded. Try again."; }
      }
    });
  }
  document.addEventListener("click", function (ev) {
    if (ev.target.closest && ev.target.closest("[data-phone-open]")) { open(); }
  });
  dlg.addEventListener("click", function (ev) {
    if (ev.target.closest && ev.target.closest("[data-phone-close]")) {
      dlg.close();
      return;
    }
    if (ev.target === dlg) {
      var r = dlg.getBoundingClientRect();
      if (ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom) {
        dlg.close();
      }
    }
  });
  dlg.addEventListener("close", function () {
    if (ctl) { ctl.abort(); ctl = null; }
  });
})();
