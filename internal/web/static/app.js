// Everything works without this file; it only makes things nicer.
"use strict";
document.documentElement.classList.add("js");

for (const f of document.querySelectorAll("form[data-confirm]"))
  f.addEventListener("submit", e => { if (!confirm(f.dataset.confirm)) e.preventDefault(); });

for (const f of document.querySelectorAll("form[data-autosubmit]"))
  for (const s of f.querySelectorAll("select")) s.addEventListener("change", () => f.requestSubmit());

for (const i of document.querySelectorAll("[data-select]")) i.addEventListener("focus", () => i.select());

document.addEventListener("click", e => {
  for (const d of document.querySelectorAll("details.pop[open]")) if (!d.contains(e.target)) d.open = false;
});

// Check off groceries without reloading the page.
for (const f of document.querySelectorAll("form[data-check]"))
  f.addEventListener("submit", async e => {
    e.preventDefault();
    const field = f.elements.checked, on = field.value === "true";
    const show = v => {
      f.closest("li").classList.toggle("done", v);
      f.querySelector("button").setAttribute("aria-checked", v);
      field.value = String(!v);
    };
    const body = new URLSearchParams(new FormData(f));
    show(on);
    try {
      const res = await fetch(f.action, { method: "POST", body });
      if (!res.ok || !new URL(res.url).pathname.startsWith("/groceries")) throw new Error(res.status);
    } catch {
      show(!on);
      alert("That wasn't saved. Check your connection and try again.");
    }
  });

const recipe = document.querySelector("[data-cook]");
if (recipe) {
  // Tick off steps while cooking.
  for (const s of recipe.querySelectorAll(".step"))
    s.addEventListener("click", e => { if (!e.target.closest("button") && !String(getSelection())) s.classList.toggle("done"); });

  // Turn times in the directions into timers. For a range, use the shorter.
  const re = /\b(\d+(?:\.\d+)?)(?:\s*(?:-|–|to)\s*\d+(?:\.\d+)?)?[\s-]*(hours?|hrs?|minutes?|mins?|seconds?|secs?)\b/gi;
  for (const s of recipe.querySelectorAll(".step")) {
    const text = s.textContent, parts = [];
    let at = 0;
    for (const m of text.matchAll(re)) {
      const unit = m[2][0].toLowerCase();
      const secs = Number(m[1]) * (unit === "h" ? 3600 : unit === "m" ? 60 : 1);
      if (!secs) continue;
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
