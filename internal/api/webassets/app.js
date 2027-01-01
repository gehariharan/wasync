// Watsagent's page script. Every screen works without it, as plain links and
// forms; with it, the same pages load in the background and only what differs
// changes, so nothing flashes, jumps or loses its place.
//
//   follow a link or send a form   visit(), submit()
//   change only what differs       morph()
//   notice news by itself          tick(), against data-live and data-poll
//   the message bar                compose()
//
// It decides nothing: the server checks every form as if it came from a plain
// page, and anything that needs the system's confirmation still asks for it.
"use strict";

(function () {
  var doc = document;
  var body = doc.body;
  var main = doc.querySelector("main");
  if (!main || !window.fetch || !window.DOMParser || !body.animate) {
    return;
  }
  var IDLE = "Watsagent-Idle";
  var calm = matchMedia("(prefers-reduced-motion: reduce)");
  var touch = matchMedia("(pointer: coarse)");
  var EASE = "cubic-bezier(.22,.9,.3,1)";
  var remote = body.hasAttribute("data-remote");
  // What the page was made with: a page made with newer files loads whole.
  var made = files(doc);

  function $(sel, from) { return (from || doc).querySelector(sel); }
  function $$(sel, from) { return Array.prototype.slice.call((from || doc).querySelectorAll(sel)); }
  function files(d) {
    return $$("script[src],link[rel=stylesheet]", d).map(function (el) {
      return el.getAttribute("src") || el.getAttribute("href");
    }).join(" ");
  }
  function make(tag, cls, text) {
    var el = doc.createElement(tag);
    if (cls) { el.className = cls; }
    if (text) { el.textContent = text; }
    return el;
  }
  function play(el, frames, ms, more) {
    if (calm.matches || doc.hidden) { return null; }
    return el.animate(frames, Object.assign({ duration: ms, easing: EASE }, more));
  }

  /* ---- passing notices ---- */

  function toast(text, kind) {
    var box = $(".toasts");
    if (!box || !text) { return null; }
    $$(".toast", box).forEach(function (t) { t.remove(); });
    var el = make("p", "toast" + (kind ? " " + kind : ""));
    el.setAttribute("role", "status");
    if (kind === "wait") { el.appendChild(make("span", "spin")); }
    el.appendChild(doc.createTextNode(text));
    box.appendChild(el);
    return el;
  }
  doc.addEventListener("animationend", function (e) {
    if (e.animationName === "toast-out") { e.target.remove(); }
  });

  /* ---- changing only what differs ---- */

  function keyOf(el) {
    return el.nodeType === 1 ? el.getAttribute("data-key") || el.id || "" : "";
  }
  function same(a, b) {
    return a.nodeType === b.nodeType && a.nodeName === b.nodeName && keyOf(a) === keyOf(b);
  }
  function attributes(from, to) {
    var i, a;
    for (i = to.attributes.length - 1; i >= 0; i--) {
      a = to.attributes[i];
      if (from.getAttribute(a.name) !== a.value) {
        from.setAttribute(a.name, a.value);
        if (a.name === "value" && from !== doc.activeElement) { from.value = a.value; }
        if (a.name === "checked") { from.checked = true; }
      }
    }
    for (i = from.attributes.length - 1; i >= 0; i--) {
      a = from.attributes[i];
      if (to.hasAttribute(a.name) || a.name === "open" || a.name === "style") { continue; }
      from.removeAttribute(a.name);
      if (a.name === "checked") { from.checked = false; }
    }
  }
  // Things that belong to the page as it is open, not to what the server
  // drew: a message on its way, the button that jumps down.
  function local(el) { return el.nodeType === 1 && (el.hasAttribute("data-local") || el.hasAttribute("data-leaving")); }

  function morph(from, to, log) {
    attributes(from, to);
    if (from.nodeName === "TEXTAREA" || from.nodeName === "svg" && from.outerHTML === to.outerHTML) { return; }
    var old = {}, k, next, at = from.firstChild, node = to.firstChild;
    Array.prototype.forEach.call(from.childNodes, function (c) {
      if ((k = keyOf(c)) && !local(c)) { old[k] = c; }
    });
    while (node) {
      next = node.nextSibling;
      while (at && local(at)) { at = at.nextSibling; }
      k = keyOf(node);
      if (k && old[k] && old[k].nodeName === node.nodeName) {
        if (old[k] !== at) {
          from.insertBefore(old[k], at);
        } else {
          at = at.nextSibling;
        }
        change(old[k], node, log);
        delete old[k];
      } else if (!k && at && same(at, node)) {
        k = at;
        at = at.nextSibling;
        change(k, node, log);
      } else {
        k = doc.importNode(node, true);
        from.insertBefore(k, at);
        if (k.nodeType === 1) { log.added.push(k); }
      }
      node = next;
    }
    while (at) {
      next = at.nextSibling;
      if (!local(at)) { leave(at); }
      at = next;
    }
    Object.keys(old).forEach(function (key) {
      if (old[key].parentNode === from) { leave(old[key]); }
    });
  }
  function change(a, b, log) {
    if (a.nodeType === 1) {
      morph(a, b, log);
    } else if (a.nodeValue !== b.nodeValue) {
      a.nodeValue = b.nodeValue;
    }
  }
  // leave removes something; what a person was looking at folds away first.
  function leave(el) {
    var h = el.nodeType === 1 && el.matches(".ask, .need, .row[data-key], .chat, .pick-row, .side-new") && !calm.matches && !doc.hidden && el.offsetHeight;
    if (!h) { el.remove(); return; }
    var gap = getComputedStyle(el).marginBottom;
    el.setAttribute("data-leaving", "");
    el.style.overflow = "hidden";
    el.style.pointerEvents = "none";
    var a = el.animate([
      { height: h + "px", minHeight: 0, opacity: 1, marginBottom: gap },
      { height: h + "px", minHeight: 0, opacity: 0, marginBottom: gap, offset: 0.4 },
      { height: 0, minHeight: 0, opacity: 0, marginBottom: 0, paddingTop: 0, paddingBottom: 0 },
    ], { duration: 280, easing: EASE });
    a.onfinish = a.oncancel = function () { el.remove(); };
  }

  /* ---- movement between two drawings ---- */

  function box(el) { return el.getBoundingClientRect(); }
  function chosen(group) {
    return $("[aria-current],[aria-pressed=true]", group);
  }
  // before notes where things are; what it returns moves them from there.
  function before() {
    var slides = $$("[data-slide]").map(function (g) {
      var on = chosen(g);
      return on && { group: g, on: on, r: box(on), s: g.scrollTop };
    }).filter(Boolean);
    var rows = $$("[data-list] > [data-key]").map(function (el) { return { el: el, y: box(el).top }; });
    var log = $(".log"), msgs = $(".msgs"), anchor = null;
    if (log && log.scrollTop < -4) {
      var top = box(log).top;
      anchor = $$(".msg", log).filter(function (m) { return box(m).bottom > top; })[0] || null;
      anchor = anchor && { el: anchor, y: box(anchor).top };
    }
    var tall = msgs && msgs.offsetHeight;
    return function (added) {
      slides.forEach(function (s) { slide(s); });
      rows.forEach(function (r) {
        var d = r.el.isConnected && !r.el.hasAttribute("data-leaving") ? r.y - box(r.el).top : 0;
        if (d) { play(r.el, [{ transform: "translateY(" + d + "px)" }, { transform: "none" }], 320); }
      });
      if (!log || !log.isConnected) { return; }
      if (anchor && anchor.el.isConnected) {
        log.scrollTop += box(anchor.el).top - anchor.y;
        if (added.some(function (el) { return el.matches(".msg:not(.me)") && isLast(el); })) { jumpButton(true); }
      } else if (added.some(isLast) && msgs.isConnected) {
        push(msgs, msgs.offsetHeight - tall);
      }
    };
  }
  // isLast: the newest message the chat holds; one still shown as not sent
  // stays below it.
  function isLast(el) { return el.matches(".msg") && el === $$(".msg:not([data-local])").pop(); }
  // push lets the conversation rise by what was added under it.
  function push(msgs, by) {
    if (by > 0) { play(msgs, [{ transform: "translateY(" + Math.min(by, 320) + "px)" }, { transform: "none" }], 320); }
  }
  // slide moves the plate behind the chosen item from the one chosen before.
  function slide(s) {
    var on = s.group.isConnected && chosen(s.group);
    if (!on || on === s.on && box(on).left === s.r.left && box(on).top === s.r.top) { return; }
    var r = box(on), dx = s.r.left - r.left, dy = s.r.top - r.top + s.s - s.group.scrollTop;
    if (!r.width || Math.abs(dy) > innerHeight) { return; }
    play(on, [
      { transform: "translate(" + dx + "px," + dy + "px) scale(" + s.r.width / r.width + "," + s.r.height / r.height + ")", transformOrigin: "0 0" },
      { transform: "none", transformOrigin: "0 0" },
    ], 260, { pseudoElement: "::before" });
  }
  // choose marks an item as chosen at once, before the server answers.
  function choose(item) {
    var group = item.closest("[data-slide]"), was = group && chosen(group);
    if (!group || was === item || !item.matches("a,button")) { return; }
    if (item.matches(".need,.side-brand,.side-state,.btn")) { return; }
    var s = was && { group: group, on: was, r: box(was), s: group.scrollTop };
    if (item.hasAttribute("aria-pressed")) {
      $$("[aria-pressed]", group).forEach(function (b) { b.setAttribute("aria-pressed", b === item); });
    } else {
      $$("[aria-current]", group).forEach(function (b) { b.removeAttribute("aria-current"); });
      item.setAttribute("aria-current", group.matches(".side") ? "page" : "true");
    }
    if (s) { slide(s); }
  }

  /* ---- showing a page ---- */

  var drafts = {}; // what was typed in each chat and not sent, while the window is open
  var fresh = {};  // chats with something new since they were last open here

  function openChat() {
    var t = $(".thread");
    return t && t.getAttribute("data-key");
  }
  // chatsPage is the Chats screen as the person left it. The plain address
  // opens whichever chat is newest, which news in another chat would change
  // under them. A phone still gets the list.
  var lastChat = null;
  function chatsPage(at) {
    var u = new URL(at || "/ui/chats", location.href);
    if (u.pathname === "/ui/chats" && !u.searchParams.has("c") && lastChat) {
      u.searchParams.set("c", lastChat);
      u.searchParams.set("list", "1");
    }
    return u.href;
  }

  // show draws page over what is open. It returns false when the page has to be
  // loaded whole: another kind of page, or one made by a newer Watsagent.
  function show(page, opts) {
    var nextMain = $("main", page), nextBody = page.body;
    if (!nextMain || files(page) !== made || nextBody.className.split(" ")[0] !== body.className.split(" ")[0]) { return false; }
    var was = openChat(), field = $(".compose textarea");
    if (was && field) { drafts[was] = field.value; }
    var settle = before(), log = { added: [] };
    var sameView = nextMain.getAttribute("data-view") === main.getAttribute("data-view");
    var menu = $("details.menu[open]");
    if (menu && opts.act) { menu.open = false; }

    // A switch shows by itself that it worked; everything else says so.
    if (!sameView || $(".notice", page)) { $$(".toasts > .toast:not(.wait)").forEach(function (t) { t.remove(); }); }
    if (!opts.quiet) { $$(".toasts > .toast", page).forEach(function (t) { toast(t.textContent.trim()); }); }
    var box = $(".toasts", page);
    if (box) { box.replaceChildren(); }
    doc.title = page.title;
    var theme = page.documentElement.getAttribute("data-theme");
    if (theme) { doc.documentElement.setAttribute("data-theme", theme); } else { doc.documentElement.removeAttribute("data-theme"); }
    attributes(body, nextBody);

    // Everything around the screen, then the screen itself.
    var side = $(".side"), nextSide = $(".side", page), steps = $(".steps-h"), nextSteps = $(".steps-h", page);
    if (side && nextSide) { morph(side, nextSide, log); }
    if (steps && nextSteps) { steps.replaceWith(doc.importNode(nextSteps, true)); }
    var col = $(".col"), nextCol = $(".col", page);
    if (col && nextCol) {
      $$(":scope > .notice", col).forEach(function (n) { n.remove(); });
      $$(":scope > .notice", nextCol).reverse().forEach(function (n) { col.insertBefore(doc.importNode(n, true), col.firstChild); });
    }
    if (sameView) {
      morph(main, nextMain, log);
    } else {
      attributes(main, nextMain);
      main.replaceChildren.apply(main, Array.prototype.map.call(nextMain.childNodes, function (n) { return doc.importNode(n, true); }));
      main.scrollTop = 0;
      $$(":scope > *", main).forEach(function (el) { el.classList.add("in"); });
    }

    var now = openChat();
    if (now !== was) {
      var thread = $(".thread");
      if (thread) { thread.classList.add("in"); }
      delete fresh[now];
      field = $(".compose textarea");
      if (field && drafts[now]) { field.value = drafts[now]; }
    }
    tidy();
    settle(log.added);
    ready(now !== was);
    return true;
  }

  // ready looks after what the page needs once it is drawn.
  var newest = {};
  function ready(opened) {
    main = $("main");
    var on = openChat();
    if (on && on !== "new" && on !== "none") { lastChat = on; }
    $$(".chat[data-last]").forEach(function (el) {
      var id = el.getAttribute("data-key"), last = el.getAttribute("data-last");
      if (newest[id] !== undefined && newest[id] !== last && !el.hasAttribute("data-mine") && (id !== openChat() || doc.hidden)) { fresh[id] = true; }
      newest[id] = last;
      el.classList.toggle("fresh", !!fresh[id]);
    });
    grow();
    jumpButton();
    nearby();
    if (opened && !touch.matches) {
      var f = $("[data-new] [name=to]") || $(".compose textarea");
      if (f && !(doc.activeElement && doc.activeElement.matches("input[type=search]"))) { f.focus({ preventScroll: true }); }
    }
  }

  /* ---- following links ---- */

  var going = 0;       // counts visits, so a slow old answer never covers a newer one
  var early = null;    // a page asked for when the button went down
  var busy = 0;        // forms on their way

  function load(url, opts) {
    var headers = { Accept: "text/html" };
    if (opts && opts.idle) { headers[IDLE] = "1"; }
    return fetch(url, { headers: headers, credentials: "same-origin" });
  }
  function clean(url) {
    var u = new URL(url, location.href);
    u.searchParams.delete("n");
    return u.pathname + u.search + u.hash;
  }
  function inApp(url) {
    return url.origin === location.origin && /^\/ui(\/|$)/.test(url.pathname) && !/^\/ui\/(media|avatar|api|update)\b/.test(url.pathname);
  }

  function visit(url, opts) {
    opts = opts || {};
    var mine = ++going;
    var wait = early && early.url === url && Date.now() - early.at < 8000 ? early.res : load(url);
    early = null;
    var slow = setTimeout(function () { main.setAttribute("aria-busy", "true"); }, 400);
    return wait.then(function (res) { return finish(res, mine, opts, url); })
      .catch(function () { if (mine === going) { location.assign(url); } })
      .then(function () { clearTimeout(slow); main.removeAttribute("aria-busy"); });
  }
  function finish(res, mine, opts, url) {
    var type = res.headers.get("Content-Type") || "";
    if (type.indexOf("text/html") < 0) { throw new Error("not a page"); }
    return res.text().then(function (text) {
      if (mine !== going) { return; }
      var to = clean(res.redirected ? res.url : url || res.url);
      var page = new DOMParser().parseFromString(text, "text/html");
      if (!show(page, opts)) { location.assign(res.redirected ? res.url : to); return; }
      if (opts.replace || to === location.pathname + location.search) {
        history.replaceState(null, "", to);
      } else if (!opts.back) {
        history.pushState(null, "", to);
      }
      var hash = to.split("#")[1], target = hash && doc.getElementById(decodeURIComponent(hash));
      if (target && !opts.act) { target.scrollIntoView({ block: "center" }); }
    });
  }

  addEventListener("popstate", function () { visit(location.href, { back: true }); });

  // goal is where a link leads. Chats in the sidebar leads back to the chat
  // that was open.
  function goal(a) { return a.closest(".side") ? chatsPage(a.href) : a.href; }

  doc.addEventListener("pointerdown", function (e) {
    var a = e.target.closest && e.target.closest("a[href]");
    if (e.button || !a || a.target || !inApp(new URL(a.href)) || a.getAttribute("href").charAt(0) === "#") { return; }
    var to = goal(a);
    if (!early || early.url !== to) {
      early = { url: to, at: Date.now(), res: load(to) };
      early.res.catch(function () {});
    }
  });

  doc.addEventListener("click", function (e) {
    if (e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) { return; }
    var a = e.target.closest("a[href]");
    if (!a) { return; }
    if (a.matches(".quote")) { e.preventDefault(); jumpTo(a.getAttribute("href").slice(1)); return; }
    var url = new URL(a.href);
    if (a.target || a.hasAttribute("download") || !inApp(url) || a.getAttribute("href").charAt(0) === "#") { return; }
    e.preventDefault();
    choose(a);
    if (a.matches(".chat")) { a.classList.remove("fresh"); delete fresh[a.getAttribute("data-key")]; }
    visit(goal(a), { replace: a.hasAttribute("data-auto") });
  });

  /* ---- sending forms ---- */

  // target is where a form goes. form.action would be a button of that name.
  function target(form) { return new URL(form.getAttribute("action") || location.href, location.href); }

  var line = Promise.resolve(); // switches are saved one after another, in order

  doc.addEventListener("submit", function (e) {
    var form = e.target, by = e.submitter;
    if (e.defaultPrevented || !inApp(target(form))) { return; }
    if (form.matches("[data-send]")) { e.preventDefault(); send(form); return; }
    if (form.getAttribute("method") !== "post") {
      e.preventDefault();
      visit(query(form), { replace: form.matches("[data-search]") });
      return;
    }
    // From another device a confirmation is a page of its own, with its passkey.
    if (remote && by && by.hasAttribute("data-wait")) { return; }
    if (form.matches("#passkey") || /^\/ui\/(passkey|signin)/.test(target(form).pathname)) { return; }
    e.preventDefault();
    if (by && by.getAttribute("aria-busy") === "true") { return; }
    var data = new FormData(form);
    if (by && by.name) { data.append(by.name, by.value); }
    var url = target(form).href.split("#")[0], quick = by && by.matches("[role=switch]");
    var files = form.getAttribute("enctype") === "multipart/form-data";
    var job = function () { return post(url, files ? data : new URLSearchParams(data), form, by); };
    busy++;
    waiting(by, true);
    if (quick) { line = line.then(job, job); } else { job(); }
  });

  function post(url, data, form, by) {
    var mine = going;
    return fetch(url, { method: "POST", body: data, headers: { Accept: "text/html" }, credentials: "same-origin" })
      .then(function (res) {
        busy--;
        waiting(by, false);
        if (res.status === 401 || res.status === 403) { location.reload(); return; }
        if (!res.ok) { return res.text().then(function (t) { toast(t.slice(0, 160) || "That did not work.", "bad"); }); }
        if (busy > 0 || mine !== going) { return; } // a later answer shows the whole of it
        return finish(res, going, { act: true, quiet: by && by.matches("[role=switch],[aria-pressed]"), replace: samePlace(res.url) }, res.url);
      })
      .catch(function () {
        busy = Math.max(0, busy - 1);
        waiting(by, false);
        toast("Watsagent did not answer. Is it still running?", "bad");
      });
  }
  function samePlace(url) { return new URL(url).pathname === location.pathname; }

  // waiting shows on the button itself that it was pressed.
  function waiting(by, on) {
    if (!by) { return; }
    var say = by.getAttribute("data-wait");
    if (by.matches("[role=switch]")) {
      if (on) {
        var was = by.getAttribute("aria-checked") === "true";
        if (say) { by.setAttribute("aria-busy", "true"); } else { by.setAttribute("aria-checked", !was); }
        if (by.name === "sync" || by.name === "stop") { by.name = by.name === "sync" ? "stop" : "sync"; }
        if (say) { by.waitToast = toast(say, "wait"); }
      } else {
        by.removeAttribute("aria-busy");
        if (by.waitToast) { by.waitToast.remove(); by.waitToast = null; }
      }
      return;
    }
    if (by.hasAttribute("aria-pressed")) { if (on) { choose(by); } return; }
    if (on) {
      by.setAttribute("aria-busy", "true");
      if (say) { by.said = by.textContent; by.textContent = say; }
    } else {
      by.removeAttribute("aria-busy");
      if (by.said) { by.textContent = by.said; by.said = ""; }
    }
  }

  /* ---- searching as you type ---- */

  function query(form) {
    var u = target(form);
    u.search = "";
    new FormData(form).forEach(function (v, k) { if (v) { u.searchParams.set(k, v); } });
    return u.href;
  }
  var typing = 0;
  doc.addEventListener("input", function (e) {
    var el = e.target;
    if (el.matches("[data-search] input[type=search]")) {
      clearTimeout(typing);
      typing = setTimeout(function () { visit(query(el.form), { replace: true }); }, 110);
    } else if (el.matches("[data-new] [name=to]")) {
      clearTimeout(typing);
      typing = setTimeout(function () { find(el); }, 90);
    } else if (el.matches(".compose textarea")) {
      grow();
    }
  });

  // find offers the chats that match what is typed in To.
  function find(to) {
    var out = $("[data-found]"), text = to.value.trim();
    if (!out) { return; }
    out.hint = out.hint || out.firstElementChild;
    if (!text) { out.replaceChildren(out.hint); return; }
    fetch("/ui/api/chats?limit=8&q=" + encodeURIComponent(text), { credentials: "same-origin" })
      .then(function (r) { return r.json(); })
      .then(function (list) {
        if (to.value.trim() !== text) { return; }
        var rows = (list.chats || []).map(function (c) {
          var a = make("a", "chat"), face = make("span", "av"), img = make("img"), words = make("span");
          a.href = "/ui/chats?c=" + encodeURIComponent(c.id);
          img.src = c.picture;
          img.alt = "";
          face.appendChild(img);
          words.appendChild(make("span", "nm", c.name));
          a.append(face, words);
          return a;
        });
        out.replaceChildren.apply(out, rows.length ? rows : [out.hint]);
      })
      .catch(function () {});
  }

  /* ---- the message bar ---- */

  var sizes = window.CSS && CSS.supports("field-sizing", "content");
  function grow() {
    var f = $(".compose textarea");
    if (!f || sizes) { return; }
    f.style.height = "0";
    f.style.height = Math.min(f.scrollHeight, 176) + "px";
  }

  // send shows the message at once, as it will look, then sends it.
  function send(form) {
    var field = $("textarea", form), text = field.value.trim();
    if (!text) { field.focus(); return; }
    var chat = form.elements.namedItem("chat").value;
    field.value = "";
    drafts[chat] = "";
    grow();
    var msgs = $(".msgs"), log = $(".log"), empty = $(".empty", msgs);
    if (empty) { empty.remove(); }
    var el = make("div", "msg me first last sending"), bub = make("div", "bub");
    el.setAttribute("data-local", "");
    bub.appendChild(make("span", "text", text));
    el.append(bub, make("span", "stamp keep", "Sending"));
    var tall = msgs.offsetHeight;
    msgs.appendChild(el);
    log.scrollTop = 0;
    push(msgs, msgs.offsetHeight - tall);
    play(bub, [{ transform: "scale(.92)", opacity: 0, transformOrigin: "100% 100%" }, { transform: "none", opacity: 0.7, transformOrigin: "100% 100%" }], 260);
    deliver(form, chat, text, el);
  }
  function deliver(form, chat, text, el) {
    var data = new URLSearchParams();
    data.set("csrf", form.elements.namedItem("csrf").value);
    data.set("chat", chat);
    data.set("text", text);
    fetch(target(form), { method: "POST", body: data, headers: { Accept: "application/json" }, credentials: "same-origin" })
      .then(function (res) {
        if (res.status === 401 || res.status === 403) { return { notice: "You are signed out. Copy this message, then reload." }; }
        return res.json();
      })
      .catch(function () { return { notice: "Watsagent did not answer, so this was not sent." }; })
      .then(function (out) {
        el.classList.remove("sending");
        if (out.ok) {
          var t = new Date();
          $(".stamp", el).textContent = ("0" + t.getHours()).slice(-2) + ":" + ("0" + t.getMinutes()).slice(-2);
          el.setAttribute("data-sent", out.id || "");
          tidy();
          return refresh();
        }
        $(".stamp", el).remove();
        var row = make("span", "fail", out.unsure ? "Not confirmed. Check WhatsApp before sending it again." : out.notice || "Not sent.");
        row.setAttribute("role", "alert");
        if (!out.unsure) {
          var again = make("button", "", "Try again");
          again.type = "button";
          again.onclick = function () {
            row.remove();
            el.classList.add("sending");
            el.appendChild(make("span", "stamp keep", "Sending"));
            deliver(form, chat, text, el);
          };
          row.appendChild(again);
        }
        el.appendChild(row);
      });
  }
  // tidy lets the chat's own copy of a message take the place of the one shown
  // while it was on its way.
  function tidy() {
    $$(".msg[data-sent]").forEach(function (el) {
      var id = el.getAttribute("data-sent"), real = id && doc.getElementById("m-" + id);
      if (real) { real.getAnimations().forEach(function (a) { a.cancel(); }); el.remove(); }
    });
  }

  doc.addEventListener("keydown", function (e) {
    var el = e.target, mod = e.metaKey || e.ctrlKey;
    if (e.key === "Enter" && !e.shiftKey && !e.isComposing && e.keyCode !== 229) {
      if (el.matches(".compose textarea") && !touch.matches) { e.preventDefault(); el.form.requestSubmit(); return; }
      if (el.matches("[data-new] [name=to]")) {
        e.preventDefault();
        var first = $("[data-found] a.chat");
        if (first && !/^\+?[\d\s()-]{7,}$/.test(el.value.trim())) { first.click(); } else { $(".compose textarea").focus(); }
        return;
      }
    }
    if (mod && !e.shiftKey && !e.altKey && (e.key === "k" || e.key === "f" && $("[data-search]")) || e.key === "/" && !mod && !el.matches("input,textarea,select")) {
      var s = $("[data-search] input[type=search]");
      e.preventDefault();
      if (s) { s.focus(); s.select(); } else if ($(".side a[href='/ui/chats']")) { visit(chatsPage()).then(function () { s = $("[data-search] input[type=search]"); if (s) { s.focus(); } }); }
      return;
    }
    if (mod && !e.shiftKey && !e.altKey && e.key === "n" && $(".side a[href='/ui/chats']")) { e.preventDefault(); visit("/ui/chats/new"); return; }
    if (e.key === "Escape") {
      var menu = $("details.menu[open]");
      if (menu) { menu.open = false; $("summary", menu).focus(); return; }
      if (el.matches("input[type=search]")) { if (el.value) { el.value = ""; el.dispatchEvent(new Event("input", { bubbles: true })); } else { el.blur(); } return; }
      if ($("[data-new]")) { visit(chatsPage()); }
      return;
    }
    if ((e.key === "ArrowDown" || e.key === "ArrowUp") && el.matches(".chat,[data-search] input,[data-new] [name=to]")) {
      var rows = $$(el.matches("[name=to]") || el.closest("[data-found]") ? "[data-found] .chat" : ".chats .chat, .pick-row"), i = rows.indexOf(el);
      i += e.key === "ArrowDown" ? 1 : -1;
      if (rows[i]) { e.preventDefault(); rows[i].focus(); }
    }
  });

  // A click anywhere else closes an open menu.
  doc.addEventListener("click", function (e) {
    $$("details.menu[open]").forEach(function (m) {
      if (!e.target.closest(".sheet") && (!m.contains(e.target) || e.offsetX < 0 || e.offsetY < 0 || e.offsetX > e.target.offsetWidth || e.offsetY > e.target.offsetHeight)) { e.preventDefault(); m.open = false; }
    });
  });

  /* ---- moving through a conversation ---- */

  function jumpTo(id) {
    var el = doc.getElementById(decodeURIComponent(id));
    if (!el) { toast("That message is further back."); return; }
    el.scrollIntoView({ block: "center", behavior: calm.matches ? "auto" : "smooth" });
    el.classList.add("flash");
    setTimeout(function () { el.classList.remove("flash"); }, 1500);
  }
  function jumpButton(news) {
    var log = $(".log"), bar = $(".compose"), b = $(".jump");
    var far = log && bar && log.scrollTop < -240;
    if (!far) { if (b) { b.remove(); } return; }
    if (!b) {
      b = make("button", "jump");
      b.type = "button";
      b.setAttribute("data-local", "");
      b.setAttribute("aria-label", "Go to the newest message");
      b.appendChild(arrow());
      b.onclick = function () { $(".log").scrollTo({ top: 0, behavior: calm.matches ? "auto" : "smooth" }); };
      bar.appendChild(b);
    }
    if (news && !b.said) { b.said = true; b.appendChild(doc.createTextNode("New messages")); }
  }
  function arrow() {
    var ns = "http://www.w3.org/2000/svg", svg = doc.createElementNS(ns, "svg"), p = doc.createElementNS(ns, "path");
    svg.setAttribute("viewBox", "0 0 24 24");
    p.setAttribute("d", "M12 5v13.5M6 12.5l6 6 6-6");
    [["fill", "none"], ["stroke", "currentColor"], ["stroke-width", "2"], ["stroke-linecap", "round"], ["stroke-linejoin", "round"]].forEach(function (a) { p.setAttribute(a[0], a[1]); });
    svg.appendChild(p);
    return svg;
  }
  // nearby loads more of a list or a conversation just before its end is reached.
  function nearby() {
    var a = $("[data-auto]"), view = a && a.closest(".log,.pick-list");
    if (!view || !view.offsetHeight || a.asked) { return; }
    var r = box(a), v = box(view);
    if (r.bottom > v.top - 600 && r.top < v.bottom + 600) { a.asked = true; visit(a.href, { replace: true }); }
  }
  doc.addEventListener("scroll", function (e) {
    if (!e.target.matches || !e.target.matches(".log,.pick-list")) { return; }
    jumpButton();
    nearby();
  }, { capture: true, passive: true });

  /* ---- following along ---- */

  var here = false;      // the person did something since the last look
  var looking = false;
  var lost = 0;
  var last = Date.now();
  ["pointerdown", "pointermove", "keydown", "wheel", "touchstart"].forEach(function (n) {
    doc.addEventListener(n, function () { here = true; }, { capture: true, passive: true });
  });

  // refresh draws the open page again. A busy page is left alone: the answer
  // to what the person did draws it anyway.
  function refresh(idle) {
    if (busy) { return Promise.resolve(); }
    var mine = going;
    last = Date.now();
    return load(chatsPage(location.href), { idle: idle }).then(function (res) {
      if (res.status === 401) { signedOut(); return; }
      return res.text().then(function (text) {
        if (mine !== going || busy || doc.hidden && !text) { return; }
        var page = new DOMParser().parseFromString(text, "text/html");
        if (!show(page, {})) { location.reload(); return; }
        if (res.redirected) { history.replaceState(null, "", clean(res.url)); }
      });
    });
  }
  function signedOut() {
    var f = $(".compose textarea");
    if (f && f.value.trim()) { toast("You are signed out. Copy your message, then reload.", "wait"); return; }
    location.reload();
  }
  function tick() {
    if (doc.hidden || looking || busy || !body.hasAttribute("data-live")) { return; }
    var idle = !here, every = +body.getAttribute("data-poll") * 1000;
    here = false;
    looking = true;
    var due = every && Date.now() - last >= every || $("[data-pending]");
    var headers = {};
    if (idle) { headers[IDLE] = "1"; }
    (due ? refresh(idle) : fetch("/ui/api/live", { headers: headers, credentials: "same-origin" }).then(function (res) {
      if (res.status === 401) { signedOut(); return; }
      return res.json().then(function (now) {
        if (lost > 2 || now.live !== body.getAttribute("data-live")) { return refresh(idle); }
      });
    })).then(function () { lost = 0; }, function () {
      var s = $(".side-state");
      if (++lost === 3 && s) { s.lastChild.nodeValue = "Not running"; $(".dot", s).className = "dot bad"; }
    }).then(function () { looking = false; });
  }
  setInterval(tick, 1800);
  doc.addEventListener("visibilitychange", tick);

  /* ---- begin ---- */

  if (/[?&]n=/.test(location.search)) { history.replaceState(null, "", clean(location.href)); }
  ready(true);
})();
