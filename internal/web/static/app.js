// Everything works without this file; it only makes things nicer.
"use strict";
document.documentElement.classList.add("js");

// On the document, to include forms added later, and capturing, to run before
// the forms' own handlers.
document.addEventListener("submit", e => {
  const ask = e.target.dataset.confirm;
  if (ask && !confirm(ask)) e.preventDefault();
}, true);

for (const f of document.querySelectorAll("form[data-busy]"))
  f.addEventListener("submit", e => {
    if (e.defaultPrevented) return;
    const b = f.querySelector("button");
    b.disabled = true;
    b.textContent = f.dataset.busy;
  });

for (const f of document.querySelectorAll("form[data-autosubmit]"))
  for (const s of f.querySelectorAll("select")) s.addEventListener("change", () => f.requestSubmit());

for (const i of document.querySelectorAll("[data-select]")) i.addEventListener("focus", () => i.select());

for (const b of document.querySelectorAll("button[data-copy]")) {
  const label = b.textContent;
  b.hidden = false;
  b.addEventListener("click", async () => {
    const from = document.getElementById(b.dataset.copy);
    let ok = true;
    try {
      await navigator.clipboard.writeText(from.value); // only over https or on localhost
    } catch {
      from.select();
      ok = document.execCommand("copy");
    }
    b.textContent = ok ? "Copied" : "Press and hold the code to copy it";
    setTimeout(() => { b.textContent = label; }, 2500);
  });
}

document.addEventListener("click", e => {
  for (const d of document.querySelectorAll("details.pop[open]")) if (!d.contains(e.target)) d.open = false;
});

// Change between light and dark without reloading, which would lose a half
// written recipe.
const themes = document.querySelector("form[data-theme-form]");
const showTheme = v => {
  if (v) document.documentElement.dataset.theme = v;
  else delete document.documentElement.dataset.theme;
  for (const b of themes.querySelectorAll("button")) b.setAttribute("aria-pressed", b.value === v);
};
themes.addEventListener("submit", async e => {
  e.preventDefault();
  const theme = e.submitter?.value ?? "";
  showTheme(theme);
  sessionStorage.setItem("theme", theme);
  themes.parentElement.open = false;
  themes.parentElement.querySelector("summary").focus();
  try {
    const res = await fetch(themes.action, { method: "POST", body: new URLSearchParams({ theme }), redirect: "manual" });
    if (res.type !== "opaqueredirect") throw new Error(res.status);
  } catch {
    alert("Your choice of colors wasn't saved. Check your connection and try again.");
  }
});
// Going back can bring up a page as it was before the change.
addEventListener("pageshow", e => {
  const theme = sessionStorage.getItem("theme");
  if (e.persisted && theme !== null) showTheme(theme);
});

// Moving a card reloads the page: come back to the same spot in it.
const keepPlace = () => sessionStorage.setItem("place", JSON.stringify([location.pathname + location.search, scrollY]));
for (const f of document.querySelectorAll(".flash form")) f.addEventListener("submit", keepPlace);
const place = JSON.parse(sessionStorage.getItem("place") ?? "null");
sessionStorage.removeItem("place");
if (place?.[0] === location.pathname + location.search) scrollTo(0, place[1]);

// Drag a recipe card onto a box's tab to move it there, or to copy it if the
// recipe is in a box you can only read. Dropping your own recipe on someone
// else's box gives it to them.
const drop = document.getElementById("drop");
if (drop) {
  const tabs = [...document.querySelectorAll(".tab[data-drop], .tab[data-owner]")];
  let card = null;
  // What dropping a card on a tab would do, if anything.
  const verb = (c, t) => {
    if (t.dataset.owner) return c.dataset.verb === "move" ? "give" : null;
    return t.dataset.drop !== c.dataset.box ? c.dataset.verb : null;
  };
  const end = () => {
    card?.classList.remove("lifted");
    card = null;
    document.body.classList.remove("dragging");
    for (const t of tabs) t.classList.remove("target", "over");
  };
  // On the results, whose cards change while someone types a search.
  const results = document.getElementById("results");
  results.addEventListener("dragstart", e => {
    const c = e.target.closest?.(".card[draggable]");
    if (!c) return;
    card = c;
    e.dataTransfer.effectAllowed = c.dataset.verb;
    e.dataTransfer.setData("text/plain", c.querySelector("h2").textContent);
    // Wait: changing the page during dragstart cancels the drag in Chrome.
    setTimeout(() => {
      if (card !== c) return;
      const targets = tabs.filter(t => verb(c, t));
      if (!targets.length) return;
      c.classList.add("lifted");
      document.body.classList.add("dragging");
      for (const t of targets) {
        t.dataset.hint = { move: "Move here", copy: "Copy here", give: "Give to " + t.dataset.owner }[verb(c, t)];
        t.classList.add("target");
      }
    });
  });
  results.addEventListener("dragend", end);
  for (const t of tabs) {
    const takes = () => card && verb(card, t);
    t.addEventListener("dragover", e => {
      if (!takes()) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = card.dataset.verb;
      t.classList.add("over");
    });
    t.addEventListener("dragleave", e => { if (!t.contains(e.relatedTarget)) t.classList.remove("over"); });
    t.addEventListener("drop", e => {
      if (!takes()) return;
      e.preventDefault();
      const what = verb(card, t), title = card.querySelector("h2").textContent;
      drop.action = `/recipes/${card.dataset.id}/${what}`;
      drop.elements.box.value = t.dataset.drop ?? t.dataset.give;
      end();
      if (what === "give" && !confirm(`Give “${title}” to ${t.dataset.owner}? You'll still be able to read and copy it, but only the people who can change that box can edit it or give it back.`)) return;
      keepPlace();
      drop.submit();
    });
  }
}

// Search while typing. The address follows, so that reloading, or coming back
// from a recipe, shows the same results.
const live = document.querySelector("form[data-live]");
if (live) {
  let timer, request;
  const stop = () => { clearTimeout(timer); request?.abort(); };
  const search = async () => {
    const fields = [...new FormData(live)].filter(([, v]) => v.trim());
    const url = "/" + (fields.length ? "?" + new URLSearchParams(fields) : "");
    const { signal } = request = new AbortController();
    try {
      const res = await fetch(url, { signal });
      if (!res.ok) throw new Error(res.status);
      const page = new DOMParser().parseFromString(await res.text(), "text/html");
      if (signal.aborted) return;
      if (!page.getElementById("results")) { location.href = url; return; } // signed out
      if (document.querySelector(".card.lifted")) { timer = setTimeout(search, 500); return; }
      for (const id of ["results", "view"]) document.getElementById(id).replaceChildren(...page.getElementById(id).childNodes);
      history.replaceState(history.state, "", url);
    } catch {} // offline, or typed on: the Search button still works
  };
  live.elements.q.addEventListener("input", () => { stop(); timer = setTimeout(search, 200); });
  live.addEventListener("submit", stop);
}

// Drag a box's tab along the row to change the order, which is saved for this
// person only. Letting go anywhere else puts the tab back.
const row = document.querySelector(".tabs");
if (row) {
  const boxTabs = () => [...row.querySelectorAll(".tab[data-drop], .tab[data-give]")];
  const add = row.querySelector(".tab.add");
  let tab = null, before = [], dropped = false;
  const arrange = order => { for (const t of order) row.insertBefore(t, add); };
  for (const t of boxTabs()) {
    t.addEventListener("dragstart", e => {
      tab = t; before = boxTabs(); dropped = false;
      e.dataTransfer.effectAllowed = "move";
      setTimeout(() => { if (tab === t) t.classList.add("lifted"); }); // as for cards
    });
    t.addEventListener("dragend", () => {
      t.classList.remove("lifted");
      tab = null;
      if (!dropped) arrange(before);
    });
  }
  row.addEventListener("dragover", e => {
    if (!tab) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    // It goes before the first other tab whose middle is right of the pointer.
    const next = boxTabs().find(t => {
      const r = t.getBoundingClientRect();
      return t !== tab && e.clientX < r.left + r.width / 2;
    }) ?? add;
    if (tab.nextElementSibling !== next) row.insertBefore(tab, next);
  });
  row.addEventListener("drop", async e => {
    if (!tab) return;
    e.preventDefault();
    dropped = true;
    const old = before, now = boxTabs();
    if (now.every((t, i) => t === old[i])) return;
    const body = new URLSearchParams(now.map(t => ["box", t.dataset.drop ?? t.dataset.give]));
    try {
      const res = await fetch("/box-order", { method: "POST", body });
      if (res.status !== 204) throw new Error(res.status);
    } catch {
      arrange(old);
      alert("The new order wasn't saved. Check your connection and try again.");
    }
  });
}

// Drag a planned meal to another day.
const moveMeal = document.getElementById("move-meal");
if (moveMeal) {
  let meal = null;
  for (const m of document.querySelectorAll("[data-meal]")) {
    m.addEventListener("dragstart", e => {
      meal = m;
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", m.querySelector("a, span").textContent);
      setTimeout(() => { if (meal === m) m.classList.add("lifted"); }); // as for cards
    });
    m.addEventListener("dragend", () => {
      meal = null;
      m.classList.remove("lifted");
      document.querySelector("[data-date].over")?.classList.remove("over");
    });
  }
  for (const d of document.querySelectorAll("[data-date]")) {
    const takes = () => meal && !d.contains(meal);
    d.addEventListener("dragover", e => {
      if (!takes()) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "move";
      d.classList.add("over");
    });
    d.addEventListener("dragleave", e => { if (!d.contains(e.relatedTarget)) d.classList.remove("over"); });
    d.addEventListener("drop", e => {
      if (!takes()) return;
      e.preventDefault();
      moveMeal.action = `/plan/${meal.dataset.meal}/move`;
      moveMeal.elements.date.value = d.dataset.date;
      keepPlace();
      moveMeal.submit();
    });
  }
}

const list = document.getElementById("list");
if (list) {
  let changes = 0, saving = 0;
  // Show what other people did to the list, unless something here changed
  // meanwhile: then the answer may be out of date.
  const refresh = async () => {
    const at = changes;
    if (saving) return;
    try {
      const res = await fetch("/groceries");
      if (!res.ok) return;
      const fresh = new DOMParser().parseFromString(await res.text(), "text/html").getElementById("list");
      if (at !== changes) return;
      // Signed out, or the sharing began or ended: the rest of the page is wrong too.
      if (fresh?.hasAttribute("data-shared") !== list.hasAttribute("data-shared")) { location.reload(); return; }
      if (fresh.innerHTML === list.innerHTML) return;
      const focused = list.contains(document.activeElement) && document.activeElement.form?.getAttribute("action");
      list.replaceChildren(...fresh.childNodes);
      if (focused) list.querySelector(`form[action="${focused}"] button`)?.focus();
    } catch {} // offline: try again later
  };
  if (list.hasAttribute("data-shared")) {
    setInterval(() => { if (!document.hidden) refresh(); }, 20000);
    document.addEventListener("visibilitychange", () => { if (!document.hidden) refresh(); });
  }

  // Check off groceries without reloading the page.
  list.addEventListener("submit", async e => {
    const f = e.target;
    if (!f.matches("form[data-check]")) return;
    e.preventDefault();
    const field = f.elements.checked, on = field.value === "true";
    const show = v => {
      f.closest("li").classList.toggle("done", v);
      f.querySelector("button").setAttribute("aria-checked", v);
      field.value = String(!v);
    };
    const body = new URLSearchParams(new FormData(f));
    changes++; saving++;
    show(on);
    let gone = false;
    try {
      const res = await fetch(f.action, { method: "POST", body });
      gone = res.status === 404; // someone else cleared it
      if (!gone && (!res.ok || !new URL(res.url).pathname.startsWith("/groceries"))) throw new Error(res.status);
    } catch {
      show(!on);
      alert("That wasn't saved. Check your connection and try again.");
    }
    saving--;
    if (gone) refresh();
  });
}

const recipe = document.querySelector("[data-cook]");
if (recipe) {
  const print = recipe.querySelector("[data-print]");
  print.hidden = false;
  // iPads and iPhones ignore print() in an app on the Home Screen, so hand the
  // recipe to Safari there. Only they have navigator.standalone.
  const help = recipe.querySelector("[data-print-help]");
  print.addEventListener("click", async () => {
    if (!navigator.standalone || !help) { window.print(); return; }
    print.disabled = true;
    try {
      const res = await fetch(`/recipes/${recipe.dataset.cook}/print`, { method: "POST" });
      const path = await res.text();
      if (!res.ok || !path.startsWith("/print/")) throw new Error(res.status);
      const link = help.querySelector("a");
      link.href = "x-safari-" + location.origin + path + location.search; // the search holds the scale
      help.hidden = false;
      link.click();
    } catch {
      alert("The recipe couldn't be opened for printing. Check your connection and try again.");
    }
    print.disabled = false;
  });

  // Tick off steps while cooking.
  for (const s of recipe.querySelectorAll(".step"))
    s.addEventListener("click", e => { if (!e.target.closest("button") && !String(getSelection())) s.classList.toggle("done"); });

  // Turn times in the directions into timers. For a range, use the shorter.
  const glyphs = { "½": 1 / 2, "⅓": 1 / 3, "⅔": 2 / 3, "¼": 1 / 4, "¾": 3 / 4 };
  const num = String.raw`(?:\d+\s+(?:(?:and|&)\s+)?\d+\/\d+|\d+\s*(?:(?:and|&)\s*)?[½⅓⅔¼¾]|\d+\/\d+|[½⅓⅔¼¾]|\d+(?:\.\d+)?)`;
  const value = s => (s.match(/\d+\/\d+|\d+(?:\.\d+)?|[½⅓⅔¼¾]/g) ?? []).reduce((sum, p) => {
    const [a, b] = p.split("/");
    return sum + (glyphs[p] ?? (b ? a / b : Number(a)));
  }, 0);
  const re = new RegExp(String.raw`(?<![\w.\/])(${num})(?:\s*(?:-|–|to)\s*${num})?[\s-]*(hours?|hrs?|minutes?|mins?|seconds?|secs?)\b`, "gi");
  for (const s of recipe.querySelectorAll(".step")) {
    const text = s.textContent, parts = [];
    let at = 0;
    for (const m of text.matchAll(re)) {
      const unit = m[2][0].toLowerCase();
      const secs = value(m[1]) * (unit === "h" ? 3600 : unit === "m" ? 60 : 1);
      if (!(secs > 0 && isFinite(secs))) continue;
      const b = document.createElement("button");
      b.type = "button"; b.className = "time"; b.textContent = m[0]; b.title = "Start a timer";
      b.addEventListener("click", () => startTimer(secs, m[0]));
      parts.push(text.slice(at, m.index), b);
      at = m.index + m[0].length;
    }
    if (parts.length) s.replaceChildren(...parts, text.slice(at));
  }

  // Keep the screen on. Browsers only allow this over https or on localhost.
  const awake = recipe.querySelector("[data-awake]");
  if ("wakeLock" in navigator) {
    let lock = null, wanted = false;
    awake.hidden = false;
    const update = async () => {
      try {
        if (wanted && document.visibilityState === "visible") lock = await navigator.wakeLock.request("screen");
        if (!wanted && lock) { await lock.release(); lock = null; }
      } catch { wanted = false; }
      awake.setAttribute("aria-pressed", wanted);
      awake.textContent = wanted ? "Screen stays on" : "Keep screen on";
    };
    awake.addEventListener("click", () => { wanted = !wanted; update(); });
    document.addEventListener("visibilitychange", () => { if (wanted) update(); });
  }
}

let audio;
function beep() {
  for (let i = 0; i < 6; i++) {
    const o = audio.createOscillator(), g = audio.createGain(), t = audio.currentTime + i * 0.5;
    o.frequency.value = 880; g.gain.value = 0.2;
    o.connect(g).connect(audio.destination); o.start(t); o.stop(t + 0.25);
  }
}
function startTimer(secs, label) {
  audio ??= new AudioContext(); // must be created by a click
  const end = Date.now() + secs * 1000, el = document.createElement("div");
  el.className = "timer";
  const left = document.createElement("b"), name = document.createElement("span"), x = document.createElement("button");
  name.textContent = label; x.className = "x"; x.textContent = "×"; x.setAttribute("aria-label", "Stop timer");
  el.append(left, name, x);
  document.querySelector(".timers").append(el);
  const tick = () => {
    const s = Math.max(0, Math.round((end - Date.now()) / 1000)), p = n => String(n).padStart(2, "0");
    left.textContent = (s >= 3600 ? Math.floor(s / 3600) + ":" + p(Math.floor(s / 60) % 60) : Math.floor(s / 60)) + ":" + p(s % 60);
    if (!s) { clearInterval(id); el.classList.add("up"); left.textContent = "Done"; beep(); }
  };
  const id = setInterval(tick, 250);
  tick();
  x.addEventListener("click", () => { clearInterval(id); el.remove(); });
}
