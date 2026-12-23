"use strict";
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => [...r.querySelectorAll(s)];
const esc = s => String(s ?? "").replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
const clone = o => JSON.parse(JSON.stringify(o));

/* ---------- bridge to the Go side ---------- */
const web = !window.hpSend; // Linux: the interface runs in a browser
let token = "";
if (web) {
  token = location.hash.slice(1);
  try { token ? localStorage.setItem("hp", token) : (token = localStorage.getItem("hp") || ""); } catch {}
  history.replaceState(null, "", location.pathname);
}
const pending = new Map();
let seq = 0;
window.__hpReply = (id, ok, data) => {
  const p = pending.get(id);
  if (!p) return;
  pending.delete(id);
  ok ? p[0](data) : p[1](new Error(data));
};
function rpc(method, args = {}) {
  if (window.hpSend) {
    return new Promise((res, rej) => { pending.set(++seq, [res, rej]); window.hpSend(seq, method, JSON.stringify(args)); });
  }
  return fetch("/rpc?m=" + method, { method: "POST", headers: { "X-HeroProxy": token }, body: JSON.stringify(args) })
    .then(r => { if (r.status === 403) throw new Error("Open the address HeroProxy printed when it started"); return r.json(); }).then(r => { if (r.error) throw new Error(r.error); return r.data; });
}
// leave plays an element's exit animation, then removes it.
function leave(el, ms) { el.classList.add("closing"); setTimeout(() => el.remove(), ms); }
function toast(text, type = "") {
  const d = document.createElement("div");
  d.className = type; d.textContent = text;
  $("#toast").append(d);
  setTimeout(() => leave(d, 200), type === "error" ? 7000 : 3500);
}
const call = (m, a) => rpc(m, a).catch(e => { toast(e.message, "error"); throw e; });

/* ---------- icons ---------- */
const icon = p => `<svg viewBox="0 0 24 24">${p}</svg>`;
const I = {
  server: icon('<rect x="4" y="3" width="16" height="7" rx="2"/><rect x="4" y="14" width="16" height="7" rx="2"/><path d="M8 6.5h.01M8 17.5h.01"/>'),
  rules: icon('<path d="M9 6h11M9 12h11M9 18h11M4 6h.01M4 12h.01M4 18h.01"/>'),
  dns: icon('<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c3 3 3 15 0 18M12 3c-3 3-3 15 0 18"/>'),
  open: icon('<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>'),
  save: icon('<path d="M5 3h11l3 3v13a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2zM8 3v5h7V3M8 21v-7h8v7"/>'),
  import: icon('<path d="M12 3v12m0 0 4-4m-4 4-4-4M5 21h14"/>'),
  list: icon('<path d="M4 7h16M4 12h16M4 17h10"/>'),
  chart: icon('<path d="M4 19V5M4 19h16M7 15l4-5 3 3 5-7"/>'),
  stats: icon('<path d="M5 20v-8M12 20V4M19 20v-5"/>'),
  log: icon('<path d="M6 3h9l4 4v14H6zM9 12h7M9 16h7"/>'),
  file: icon('<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>'),
  user: icon('<circle cx="12" cy="12" r="9"/><path d="M12 8v8M8 12h8"/>'),
  view: icon('<path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="2.5"/>'),
  help: icon('<circle cx="12" cy="12" r="9"/><path d="M9.5 9a2.5 2.5 0 1 1 3.5 2.3c-.7.3-1 .9-1 1.7M12 17h.01"/>'),
  look: icon('<path d="M12 3a9 9 0 0 0 0 18c1.5 0 2-1 1.5-2.2-.4-1.1.2-2.3 1.5-2.3h2.5A3.5 3.5 0 0 0 21 13c0-5.5-4-10-9-10z"/><circle cx="7.5" cy="11" r="1"/><circle cx="11" cy="7.5" r="1"/><circle cx="15.5" cy="8.5" r="1"/>'),
  check: icon('<path d="m5 12 4 4 10-10"/>'),
  dot: '<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="4" fill="currentColor" stroke="none"/></svg>',
};

/* ---------- state ---------- */
let S = { conns: [], settings: { theme: "auto", toolbar: true, statusBar: true }, profiles: [], history: [], running: false };
let P = null, rev = -1, lastSeq = 0, selected = 0, unlockShown = false;

async function loadProfile(force) { if (!P || force) P = await call("getProfile"); }
async function saveProfile(p) { await call("saveProfile", { profile: p }); P = p; }
async function edit(fn) { await loadProfile(); const p = clone(P); if (fn(p) === false) return; await saveProfile(p); refresh(); }
async function setting(patch) { await call("settings", { settings: { ...S.settings, ...patch } }); Object.assign(S.settings, patch); applySettings(); }

/* ---------- formatting ---------- */
function size(n) {
  if (n < 1024) return n + " B";
  const u = ["KB", "MB", "GB", "TB"]; let i = -1;
  do { n /= 1024; i++; } while (n >= 1024 && i < 3);
  return n.toFixed(n < 100 ? 1 : 0) + " " + u[i];
}
const rate = n => size(n) + "/s";
const dur = s => (s >= 3600 ? Math.floor(s / 3600) + ":" : "") + String(Math.floor(s / 60) % 60).padStart(2, "0") + ":" + String(s % 60).padStart(2, "0");
const hue = s => { let h = 0; for (const c of s) h = (h * 31 + c.charCodeAt(0)) % 360; return h; };

/* ---------- menus ---------- */
const SEP = "-";
const item = (label, run, extra = {}) => ({ label, run, ...extra });
const menus = {
  File: () => [
    item("New Profile", newProfile, { key: "Ctrl+N" }),
    item("Load Profile", null, { sub: () => [...S.profiles.map(n => item(n, () => switchProfile(n), { radio: n === S.current })), SEP, item("Open profile folder", () => call("openFolder"))] }),
    item("Save Profile As…", saveAs, { key: "Ctrl+S" }),
    SEP,
    item("Manage Profiles…", manageProfiles, { key: "Ctrl+M" }),
    item("Import Profile…", () => importProfile(), { key: "Ctrl+O" }),
    item("Export Profile…", exportProfile),
    SEP,
    item("Autostart", () => call("setAutostart", { on: !S.autostart }).then(refresh), { check: S.autostart }),
    item("Check for Product Updates Automatically", () => setting({ autoCheck: !S.settings.autoCheck }), { check: S.settings.autoCheck }),
    item("Profile Auto Update…", autoUpdateDialog),
    SEP,
    item("Close HeroProxy Window", () => call("window", { mode: "close" })),
    item("Exit", () => call("window", { mode: "exit" })),
  ],
  Profile: () => [
    item("Proxy Servers…", proxiesDialog, { icon: I.server }),
    item("Proxification Rules…", rulesDialog, { icon: I.rules }),
    item("Name Resolution…", dnsDialog, { icon: I.dns }),
    SEP,
    item("Advanced", null, { sub: advancedMenu }),
  ],
  Log: () => [
    item("Verbose Log", () => setting({ verbose: !S.settings.verbose }), { check: S.settings.verbose }),
    item("Save Log to File", () => setting({ logFile: !S.settings.logFile }), { check: S.settings.logFile }),
    item("Open Log Folder", () => call("openFolder")),
    SEP,
    item("Clear Log", () => call("clearLog").then(() => { $("#log").textContent = ""; })),
  ],
  View: () => [
    item("Status Bar", () => setting({ statusBar: !S.settings.statusBar }), { check: S.settings.statusBar }),
    item("Always on Top", () => setting({ onTop: !S.settings.onTop }), { check: S.settings.onTop }),
    SEP,
    item("Connections", () => showTab("conns")),
    item("Log", () => showTab("log")),
    item("Traffic Graph", () => showTab("traffic")),
    item("Statistics", () => showTab("stats")),
    SEP,
    item("Theme", null, { sub: () => THEMES.map(([v, l]) => item(l, () => setting({ theme: v }), { radio: S.settings.theme === v })) }),
    item("Appearance…", appearanceDialog),
    item("Close Button Hides to Tray", () => setting({ closeToTray: !S.settings.closeToTray }), { check: S.settings.closeToTray }),
    item("Start Proxifying on Launch", () => setting({ startEngine: !S.settings.startEngine }), { check: S.settings.startEngine }),
  ],
  Help: () => [
    item("Check for Updates", checkUpdates),
    item("About HeroProxy", about),
  ],
};
function advancedMenu() {
  const o = P.options;
  const udp = (mode, label) => item(label, () => edit(p => { p.options.udpMode = mode; }), { radio: o.udpMode === mode });
  const tog = (k, label) => item(label, () => edit(p => { p.options[k] = !p.options[k]; }), { check: o[k] });
  return [
    item("Passwords Encryption…", encryptionDialog),
    item("Services and Other Users…", () => optionsDialog("Services and Other Users", [["services", "Handle connections of Windows services", "Processes running in session 0 are matched against your rules."], ["otherUsers", "Handle connections of other users", "Includes programs started under a different Windows account."]])),
    item("HTTP Proxy Servers…", () => optionsDialog("HTTP Proxy Servers", [["httpProxies", "Enable HTTP proxy servers", "Plain HTTP proxies can only carry web traffic on port 80. For everything else use SOCKS or HTTPS (CONNECT)."]])),
    SEP,
    item("DNS and IP Leak Prevention Mode", () => edit(p => { p.options.leakPrevention = !p.options.leakPrevention; }), { check: o.leakPrevention }),
    tog("antiWebRTC", "WebRTC Leak Protection"),
    SEP,
    item("Handle Direct Connections", () => edit(p => { p.options.handleDirect = !p.options.handleDirect; }), { check: o.handleDirect }),
    SEP,
    udp("mode_bypass", "Bypass UDP Traffic"),
    udp("mode_block_quic", "Block Traffic to UDP Port 443 (QUIC) if Matched the Rule"),
    udp("mode_block_all", "Block Traffic to All UDP Ports if Matched the Rule"),
    SEP,
    tog("blockNonA", "Block Non A/AAAA Queries if DNS through Proxy"),
    SEP,
    tog("connLoop", "Infinite Connection Loop Detection"),
    tog("nameLoop", "Infinite Name Resolution Loop Detection"),
  ];
}

const windowsOnly = ["Close HeroProxy Window", "Open profile folder", "Open Log Folder", "Always on Top", "Close Button Hides to Tray", "Services and Other Users…"];
function closeMenus() { $("#popup").textContent = ""; $$("#menubar button").forEach(b => b.classList.remove("open")); }
function showMenu(items, x, y, depth = 0) {
  $$("#popup .menu").slice(depth).forEach(m => m.remove());
  const m = document.createElement("div");
  m.className = "menu";
  for (const it of items) {
    if (web && windowsOnly.includes(it.label)) continue;
    if (it === SEP) { m.insertAdjacentHTML("beforeend", '<div class="msep"></div>'); continue; }
    const d = document.createElement("div");
    d.className = "mi" + (it.disabled ? " disabled" : "");
    const mark = it.check ? I.check : it.radio ? I.dot : it.icon || "";
    d.innerHTML = `<span class="mk">${mark}</span><span>${esc(it.label)}</span>` + (it.sub ? '<span class="sub">›</span>' : it.key ? `<span class="key">${it.key}</span>` : "");
    d.onmouseenter = () => {
      $$(".mi", m).forEach(e => e.classList.remove("open"));
      $$("#popup .menu").slice(depth + 1).forEach(e => e.remove());
      if (it.sub) { d.classList.add("open"); const r = d.getBoundingClientRect(); showMenu(it.sub(), r.right + 2, r.top - 6, depth + 1); }
    };
    d.onclick = () => { if (it.sub) return; closeMenus(); it.run(); };
    m.append(d);
  }
  $("#popup").append(m);
  const r = m.getBoundingClientRect();
  m.style.left = Math.max(4, Math.min(x, innerWidth - r.width - 4)) + "px";
  m.style.top = Math.max(4, Math.min(y, innerHeight - r.height - 4)) + "px";
}
async function openMenu(btn) {
  if (btn.dataset.menu === "Profile") await loadProfile();
  closeMenus();
  btn.classList.add("open");
  const r = btn.getBoundingClientRect();
  showMenu(menus[btn.dataset.menu](), r.right + 6, r.top - 6);
}
const menuIcons = { File: I.file, Profile: I.user, Log: I.log, View: I.view, Help: I.help };
for (const name of Object.keys(menus)) {
  const b = document.createElement("button");
  b.dataset.menu = name;
  b.title = name;
  b.innerHTML = `${menuIcons[name]}<span>${name}</span><span class="chev">›</span>`;
  b.onclick = () => b.classList.contains("open") ? closeMenus() : openMenu(b);
  b.onmouseenter = () => { if ($("#menubar .open") && !b.classList.contains("open")) openMenu(b); };
  $("#menubar").append(b);
}
document.addEventListener("mousedown", e => { if (!e.target.closest("#popup,#menubar")) closeMenus(); });

/* Asked for by hand, so always answer in a dialog that cannot be missed. */
let checking = false;
async function checkUpdates() {
  if (checking) return;
  checking = true;
  const wait = dialog("Updates", `<div class="busy"><span class="spin"></span>Checking GitHub…</div>`, [["Close"]]);
  let problem = "";
  try { await rpc("checkUpdate"); } catch (e) { problem = e.message; }
  checking = false;
  await refresh();
  if (!wait.isConnected || wait.classList.contains("closing")) return; // closed while waiting
  wait.close();
  const u = S.update || {}, build = esc((u.current || "").slice(0, 7) || "unknown");
  if (problem) dialog("Updates", `<div class="err">${esc(problem)}</div><div class="muted">Check that your proxy is running, then try again.</div>`, [["Try again", () => { setTimeout(checkUpdates); }], ["Close", null, "primary"]]);
  else if (u.available) dialog("Update available", `<div>${esc(u.note)}</div><div class="muted">Installed build: ${build}</div>`, [["Later"], ["Update now", () => { call("applyUpdate").then(refresh); }, "primary"]]);
  else dialog("Updates", `<div>You have the latest version.</div><div class="muted">Build ${build}</div>`, [["OK", null, "primary"]]);
}

/* ---------- appearance ---------- */
const THEMES = [["auto", "System"], ["light", "Light"], ["dark", "Dark"], ["midnight", "Midnight"], ["nord", "Nord"], ["dracula", "Dracula"], ["forest", "Forest"], ["sand", "Sand"]];
const ACCENTS = ["#4a5cf0", "#7c3aed", "#db2777", "#dc2626", "#ea580c", "#059669", "#0891b2"];
const COLUMNS = [["target", "Target"], ["route", "Route"], ["status", "Status"], ["sent", "Sent"], ["recv", "Received"]];
const WIDTHS = [21, 26, 22, 11, 10, 10]; // shares of the six connection columns
const LOOK = { accent: "", font: 13, rows: 36, compact: false, motion: true, hide: [] };
let look = { ...LOOK }, lookApplied = null, columns = "";
const narrow = matchMedia("(max-width: 980px)");

// Black or white, whichever reads better on the colour.
function onColor(hex) {
  const [r, g, b] = [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16) / 255).map(v => v <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4);
  return .2126 * r + .7152 * g + .0722 * b > .3 ? "#10131a" : "#ffffff";
}
function applyLook() {
  const raw = S.settings.look || "";
  if (raw !== lookApplied) {
    lookApplied = raw;
    look = { ...LOOK };
    try { Object.assign(look, JSON.parse(raw || "{}")); } catch {}
    const root = document.documentElement, st = root.style;
    if (/^#[0-9a-f]{6}$/i.test(look.accent)) {
      st.setProperty("--accent", look.accent);
      st.setProperty("--accent-soft", `color-mix(in srgb, ${look.accent} 17%, var(--bg))`);
      st.setProperty("--on-accent", onColor(look.accent));
    } else for (const v of ["--accent", "--accent-soft", "--on-accent"]) st.removeProperty(v);
    st.setProperty("--row", look.rows + "px");
    document.body.style.fontSize = look.font + "px";
    root.classList.toggle("compact", !!look.compact);
    root.classList.toggle("still", !look.motion);
    ROW = look.rows;
    columns = "";
  }
  layoutColumns();
}
/* Hidden columns are removed from the layout and the rest share the width. */
function layoutColumns() {
  const off = new Set(look.hide);
  if (narrow.matches) off.add("sent").add("recv");
  const on = [true, ...COLUMNS.map(([k]) => !off.has(k))];
  const key = on.join();
  if (key === columns) return;
  columns = key;
  const total = WIDTHS.reduce((n, w, i) => n + (on[i] ? w : 0), 0);
  $("#ctable colgroup").innerHTML = WIDTHS.map((w, i) => on[i] ? `<col style="width:${w / total * 100}%">` : "").join("");
  const count = on.filter(Boolean).length;
  for (const tr of [...$$("#chead tr"), ...pool.map(r => r.tr)]) [...tr.children].forEach((cell, i) => cell.classList.toggle("off", !on[i]));
  for (const tr of [padTop, padBottom]) if (tr) tr.firstChild.colSpan = count;
  shownColumns = on;
}
let shownColumns = null;
narrow.addEventListener("change", layoutColumns);
async function setLook(patch) {
  await setting({ look: JSON.stringify({ ...look, ...patch }) });
  drawConns();
  if (tab === "traffic") drawTraffic();
}
function appearanceDialog() {
  const d = dialog("Appearance", `<div id="look"></div>`, [["Reset to default", async () => { await setting({ theme: "auto" }); await setLook(LOOK); draw(); return false; }], ["Done", null, "primary"]]);
  const draw = () => {
    const box = $("#look", d);
    const seg = (key, options) => `<div class="seg">${options.map(([v, l]) => `<button data-set="${key}" data-value="${v}" class="${String(look[key]) === String(v) ? "on" : ""}">${l}</button>`).join("")}</div>`;
    box.innerHTML = `
      <div class="opt"><b>Theme</b><div class="themes">${THEMES.map(([v, l]) => `<button data-theme-name="${v}" class="${S.settings.theme === v ? "on" : ""}"><span class="mini" data-look="${v}"><i></i><i></i></span>${l}</button>`).join("")}</div></div>
      <div class="opt"><b>Accent color</b><div class="swatches"><button class="btn ${look.accent ? "" : "primary"}" data-accent="" style="width:auto;height:28px;border-radius:14px">Theme's own</button>${ACCENTS.map(a => `<button data-accent="${a}" class="${look.accent === a ? "on" : ""}" style="background:${a}" aria-label="${a}"></button>`).join("")}<input type="color" value="${look.accent || ACCENTS[0]}" title="Pick any color"></div></div>
      <div class="opt"><b>Text size</b>${seg("font", [[12, "Small"], [13, "Normal"], [14, "Large"], [15, "Larger"]])}</div>
      <div class="opt"><b>Row height</b>${seg("rows", [[28, "Compact"], [36, "Normal"], [44, "Roomy"]])}</div>
      <div class="opt"><b>Connection columns</b><div class="checks">${COLUMNS.map(([k, l]) => `<label class="check"><input type="checkbox" data-column="${k}" ${look.hide.includes(k) ? "" : "checked"}>${l}</label>`).join("")}</div></div>
      <div class="opt checks"><label class="check"><input type="checkbox" data-flag="compact" ${look.compact ? "checked" : ""}>Icons-only sidebar</label><label class="check"><input type="checkbox" data-flag="motion" ${look.motion ? "checked" : ""}>Animations</label></div>`;
  };
  const then = p => p.then(draw);
  $("#look", d).onclick = e => {
    const b = e.target.closest("button"); if (!b) return;
    const x = b.dataset;
    if (x.themeName) then(setting({ theme: x.themeName }));
    else if (x.accent !== undefined) then(setLook({ accent: x.accent }));
    else if (x.set) then(setLook({ [x.set]: Number(x.value) }));
  };
  $("#look", d).onchange = e => {
    const x = e.target.dataset;
    if (e.target.type === "color") then(setLook({ accent: e.target.value }));
    else if (x.column) then(setLook({ hide: e.target.checked ? look.hide.filter(k => k !== x.column) : [...look.hide, x.column] }));
    else if (x.flag) then(setLook({ [x.flag]: e.target.checked }));
  };
  draw();
}

/* ---------- program icons ---------- */
const appIcons = new Map(), appPaths = new Map(); // path → data URL, name → path
function iconFor(path) {
  if (!path) return "";
  if (!appIcons.has(path)) {
    appIcons.set(path, "");
    rpc("icon", { path }).then(u => { if (u) { appIcons.set(path, u); redrawRows(); if (tab === "stats") drawStats(); } }).catch(() => appIcons.delete(path));
  }
  return appIcons.get(path);
}
const badgeHTML = (name, src) => src ? `<img src="${esc(src)}" alt="">` : esc(name[0] || "");
const badgeColor = (name, src) => src ? "" : `hsl(${hue(name)} 50% 52%)`;

/* ---------- dialogs ---------- */
function dialog(title, body, buttons, wide) {
  const m = document.createElement("div");
  m.className = "modal";
  m.innerHTML = `<div class="dialog${wide ? " wide" : ""}" role="dialog" aria-modal="true"><h2>${esc(title)}</h2><div class="dbody">${body}</div><div class="dfoot"></div></div>`;
  m.close = () => leave(m, 140);
  for (const [label, run, cls] of buttons) {
    const b = document.createElement("button");
    b.className = "btn " + (cls || ""); b.textContent = label;
    b.onclick = async () => { if (!run || (await run(m)) !== false) m.close(); };
    $(".dfoot", m).append(b);
  }
  $("#overlay").append(m);
  const f = $(".dbody input:not([type=checkbox]):not([type=radio]), .dbody textarea", m);
  if (f) f.focus();
  return m;
}
const confirmBox = (title, text, yes) => new Promise(res => dialog(title, `<div>${esc(text)}</div>`, [["Cancel", () => res(false)], [yes, () => res(true), "primary"]]));
const prompt2 = (title, label, value = "", type = "text") => new Promise(res => {
  const m = dialog(title, `<div class="form"><label>${esc(label)}</label><input id="pv" type="${type}" value="${esc(value)}"></div>`,
    [["Cancel", () => res(null)], ["OK", d => { res($("#pv", d).value.trim()); }, "primary"]]);
  $("#pv", m).onkeydown = e => { if (e.key === "Enter") $(".primary", m).click(); };
});
const checkRow = (id, label, on, help) => `<label class="check"><input type="checkbox" id="${id}" ${on ? "checked" : ""}><span>${esc(label)}${help ? `<br><span class="muted">${esc(help)}</span>` : ""}</span></label>`;

async function optionsDialog(title, fields) {
  await loadProfile();
  dialog(title, fields.map(([k, l, h]) => checkRow("o_" + k, l, P.options[k], h)).join(""), [
    ["Cancel"], ["OK", d => edit(p => { for (const [k] of fields) p.options[k] = $("#o_" + k, d).checked; }), "primary"]]);
}

const proxyName = x => x.label || x.address + ":" + x.port;
const nextID = p => Math.max(99, ...p.proxies.map(x => x.id), ...p.chains.map(x => x.id)) + 1;
function actionOptions(p, r) {
  const cur = r.action + (r.action === "Proxy" || r.action === "Chain" ? ":" + r.ref : "");
  const list = [["Direct", "Direct"], ["Block", "Block"],
    ...p.proxies.map(x => ["Proxy:" + x.id, `Proxy ${x.type} ${proxyName(x)}`]),
    ...p.chains.map(x => ["Chain:" + x.id, "Chain " + x.name])];
  if (!list.some(([v]) => v === cur)) list.push([cur, "(missing server)"]);
  return list.map(([v, l]) => `<option value="${v}" ${v === cur ? "selected" : ""}>${esc(l)}</option>`).join("");
}
function setAction(r, v) { const [a, id] = v.split(":"); r.action = a; r.ref = Number(id || 0); }

/* A selectable table inside a dialog. */
function picker(el, heads, rows, sel, onSel, onDbl) {
  el.innerHTML = `<table class="grid"><thead><tr>${heads.map(h => `<th>${h}</th>`).join("")}</tr></thead><tbody>${rows.map((r, i) => `<tr data-i="${i}" class="${i === sel ? "sel" : ""}">${r.map(c => `<td>${c}</td>`).join("")}</tr>`).join("")}</tbody></table>`;
  $$("tbody tr", el).forEach(tr => {
    tr.onclick = e => { if (e.target.closest("input,select")) return; $$("tbody tr", el).forEach(x => x.classList.remove("sel")); tr.classList.add("sel"); onSel(+tr.dataset.i); };
    tr.ondblclick = e => { if (!e.target.closest("input,select") && onDbl) onDbl(+tr.dataset.i); };
  });
}

/* Looks for proxy programs listening on this computer. */
function findDialog(p, add) {
  const d = dialog("Local proxies", `<div id="found"></div>`, [["Close", null, "primary"]]);
  const box = $("#found", d);
  let list = [];
  const has = f => p.proxies.some(x => x.port === f.port && (x.address === f.address || x.address === "localhost"));
  const show = () => {
    box.innerHTML = list.length ? list.map((f, i) => `<div class="found"><div><b>${esc(f.address)}:${f.port}</b><span class="muted">${esc(f.type)}${f.app ? " · " + esc(f.app) : ""}${f.auth ? " · needs a login" : ""}</span></div><button class="btn" data-i="${i}" ${has(f) ? "disabled" : ""}>${has(f) ? "Added" : "Add"}</button></div>`).join("")
      : '<p class="muted">No proxy was found. Start your proxy program (for example an Xray or V2Ray client), then try again.</p>';
  };
  box.onclick = e => {
    const b = e.target.closest("[data-i]"); if (!b) return;
    const f = list[+b.dataset.i];
    const proxy = { type: f.type, address: f.address, port: f.port, auth: false, username: "", password: "", flags: "48", label: f.app ? f.app.replace(/\.exe$/i, "") : "" };
    // A login has to be typed, so the editor opens instead.
    if (f.auth) return proxyEditor({ ...proxy, auth: true }, async x => { await add(x); show(); });
    add(proxy).then(show);
    show();
  };
  box.innerHTML = '<div class="busy"><i class="spin"></i>Looking…</div>';
  call("findProxies").then(r => { list = r || []; show(); }, () => show());
}

async function proxiesDialog() {
  await loadProfile();
  const p = clone(P);
  let si = p.proxies.length ? 0 : -1, ci = p.chains.length ? 0 : -1;
  const m = dialog("Proxy Servers", `
    <div class="box" id="plist"></div>
    <div class="row"><button class="btn" id="padd">Add…</button><button class="btn" id="pedit">Edit…</button><button class="btn danger" id="pdel">Remove</button><button class="btn" id="pchk">Check…</button><span class="spacer"></span><button class="btn" id="pfind">Find local proxies…</button></div>
    <b>Proxy chains</b>
    <div class="box" id="chlist"></div>
    <div class="row"><button class="btn" id="cadd">Create…</button><button class="btn" id="cedit">Edit…</button><button class="btn danger" id="cdel">Remove</button></div>`,
    [["Cancel"], ["OK", async () => { await saveProfile(p); refresh(); }, "primary"]], true);
  const draw = () => {
    picker($("#plist", m), ["Name", "Address", "Port", "Protocol", "Login"], p.proxies.map(x => [esc(x.label || "—"), esc(x.address), x.port, esc(x.type), x.auth ? esc(x.username) : "—"]), si, i => { si = i; }, () => $("#pedit", m).click());
    picker($("#chlist", m), ["Name", "Type", "Proxies"], p.chains.map(c => [esc(c.name), esc(c.type.replace("_", " ")), esc(c.items.filter(i => i.enabled).map(i => { const x = p.proxies.find(q => q.id === i.id); return x ? proxyName(x) : "?"; }).join(c.type === "simple" ? " → " : ", "))]), ci, i => { ci = i; }, () => $("#cedit", m).click());
  };
  const added = async x => {
    x.id = nextID(p); p.proxies.push(x); si = p.proxies.length - 1; draw();
    const def = p.rules[p.rules.length - 1];
    if (p.proxies.length === 1 && def.action === "Direct" && await confirmBox("Default rule", "Send all traffic through this proxy by default?", "Use by default")) { def.action = "Proxy"; def.ref = x.id; }
  };
  $("#padd", m).onclick = () => proxyEditor(null, added);
  $("#pfind", m).onclick = () => findDialog(p, added);
  $("#pedit", m).onclick = () => { if (p.proxies[si]) proxyEditor(p.proxies[si], x => { p.proxies[si] = x; draw(); }); };
  $("#pchk", m).onclick = () => { if (p.proxies[si]) checkDialog(p.proxies[si]); };
  $("#pdel", m).onclick = async () => {
    const x = p.proxies[si];
    if (!x || !await confirmBox("Remove proxy", `Remove ${proxyName(x)}? Rules that use it will become Direct.`, "Remove")) return;
    p.proxies.splice(si, 1);
    p.rules.forEach(r => { if (r.action === "Proxy" && r.ref === x.id) setAction(r, "Direct"); });
    p.chains.forEach(c => { c.items = c.items.filter(i => i.id !== x.id); });
    si = Math.min(si, p.proxies.length - 1); draw();
  };
  $("#cadd", m).onclick = () => { if (!p.proxies.length) return toast("Add a proxy server first"); chainEditor(p, null, c => { c.id = nextID(p); p.chains.push(c); ci = p.chains.length - 1; draw(); }); };
  $("#cedit", m).onclick = () => { if (p.chains[ci]) chainEditor(p, p.chains[ci], c => { p.chains[ci] = c; draw(); }); };
  $("#cdel", m).onclick = () => {
    const c = p.chains[ci];
    if (!c) return;
    p.chains.splice(ci, 1);
    p.rules.forEach(r => { if (r.action === "Chain" && r.ref === c.id) setAction(r, "Direct"); });
    ci = Math.min(ci, p.chains.length - 1); draw();
  };
  draw();
}

function readProxy(d, base) {
  const x = { ...base, address: $("#xa", d).value.trim(), port: Number($("#xp", d).value), type: $("#xt", d).value, label: $("#xl", d).value.trim(), auth: $("#xauth", d).checked, username: $("#xu", d).value, password: $("#xw", d).value };
  const bad = !x.address || /[\s\/]/.test(x.address) || !(x.port >= 1 && x.port <= 65535);
  if (bad) toast("Enter a server address and a port from 1 to 65535", "error");
  return bad ? null : x;
}
function proxyEditor(cur, done) {
  const x = cur ? clone(cur) : { type: "SOCKS5", address: "", port: 1080, auth: false, username: "", password: "", label: "", flags: "48", id: 0 };
  const m = dialog(cur ? "Edit Proxy Server" : "Add Proxy Server", `
    <div class="form">
      <label>Address</label><input id="xa" type="text" value="${esc(x.address)}" placeholder="127.0.0.1 or proxy.example.com" spellcheck="false">
      <label>Port</label><input id="xp" type="number" min="1" max="65535" value="${x.port}">
      <label>Protocol</label><select id="xt">${[["SOCKS5", "SOCKS version 5"], ["SOCKS4", "SOCKS version 4"], ["SOCKS4A", "SOCKS version 4a"], ["HTTPS", "HTTPS (CONNECT)"], ["HTTP", "HTTP (port 80 only)"]].map(([v, l]) => `<option value="${v}" ${v === x.type ? "selected" : ""}>${l}</option>`).join("")}</select>
      <label>Label</label><input id="xl" type="text" value="${esc(x.label)}" placeholder="Optional name">
      <label>Login</label><label class="check"><input type="checkbox" id="xauth" ${x.auth ? "checked" : ""}>Use authentication</label>
      <label>Username</label><input id="xu" type="text" value="${esc(x.username)}" autocomplete="off">
      <label>Password</label><input id="xw" type="password" value="${esc(x.password)}" autocomplete="new-password">
    </div>`,
    [["Check…", d => { const v = readProxy(d, x); if (v) checkDialog(v); return false; }], ["Cancel"], ["OK", d => { const v = readProxy(d, x); if (!v) return false; done(v); }, "primary"]]);
  const sync = () => { $("#xu", m).disabled = $("#xw", m).disabled = !$("#xauth", m).checked; };
  $("#xauth", m).onchange = sync; sync();
}

function checkDialog(px) {
  const m = dialog("Proxy Checker", `<div>Testing <b>${esc(proxyName(px))}</b></div>
    <div class="form"><label>Test host</label><input id="kh" type="text" value="www.google.com"><label>Test port</label><input id="kp" type="number" value="80"></div><div id="kr" class="muted"></div>`,
    [["Close"], ["Run test", async d => {
      const r = $("#kr", d); r.className = "muted"; r.textContent = "Connecting…";
      try { r.textContent = await rpc("check", { proxy: px, host: $("#kh", d).value.trim(), port: Number($("#kp", d).value) }); r.className = "ok"; }
      catch (e) { r.textContent = "Failed: " + e.message; r.className = "err"; }
      return false;
    }, "primary"]]);
  $(".primary", m).click();
}

function chainEditor(p, cur, done) {
  const c = cur ? clone(cur) : { type: "simple", name: "Chain " + (p.chains.length + 1), items: [], id: 0 };
  const order = [...c.items.map(i => ({ ...i })), ...p.proxies.filter(x => !c.items.some(i => i.id === x.id)).map(x => ({ id: x.id, enabled: false }))];
  let sel = 0;
  const m = dialog(cur ? "Edit Proxy Chain" : "Create Proxy Chain", `
    <div class="form"><label>Name</label><input id="cn" type="text" value="${esc(c.name)}">
    <label>Type</label><select id="ct">${[["simple", "Simple chain (through each in order)"], ["redundancy", "Redundancy (first one that works)"], ["load_balancing", "Load balancing (take turns)"]].map(([v, l]) => `<option value="${v}" ${v === c.type ? "selected" : ""}>${l}</option>`).join("")}</select></div>
    <div class="box" id="cl"></div>
    <div class="row"><button class="btn" id="cu">Move up</button><button class="btn" id="cd">Move down</button></div>`,
    [["Cancel"], ["OK", d => {
      const name = $("#cn", d).value.trim(), items = order.filter(i => i.enabled);
      if (!name || !items.length) { toast("Give the chain a name and tick at least one proxy", "error"); return false; }
      done({ ...c, name, type: $("#ct", d).value, items });
    }, "primary"]]);
  const draw = () => {
    picker($("#cl", m), ["Use", "Proxy"], order.map((i, n) => { const x = p.proxies.find(q => q.id === i.id); return [`<input type="checkbox" data-n="${n}" ${i.enabled ? "checked" : ""}>`, x ? esc(x.type + " " + proxyName(x)) : "?"]; }), sel, i => { sel = i; });
    $$("#cl input", m).forEach(b => { b.onchange = () => { order[b.dataset.n].enabled = b.checked; }; });
  };
  const move = d => { const j = sel + d; if (j < 0 || j >= order.length) return; [order[sel], order[j]] = [order[j], order[sel]]; sel = j; draw(); };
  $("#cu", m).onclick = () => move(-1); $("#cd", m).onclick = () => move(1);
  draw();
}

const isDefault = (p, i) => i === p.rules.length - 1;
async function rulesDialog() {
  await loadProfile();
  const p = clone(P);
  let sel = 0;
  const m = dialog("Proxification Rules", `
    <div class="muted">Rules are checked from top to bottom. The first match wins.</div>
    <div class="box" id="rl" style="max-height:380px;min-height:200px"></div>
    <div class="row"><button class="btn" id="ra">Add…</button><button class="btn" id="rc">Clone</button><button class="btn" id="re">Edit…</button><button class="btn danger" id="rd">Remove</button><span class="spacer"></span><button class="btn" id="ru">▲ Up</button><button class="btn" id="rn">▼ Down</button></div>`,
    [["Cancel"], ["OK", async () => { await saveProfile(p); refresh(); }, "primary"]], true);
  const draw = () => {
    picker($("#rl", m), ["On", "Rule name", "Applications", "Target hosts", "Ports", "Action"], p.rules.map((r, i) => [
      `<input type="checkbox" data-n="${i}" ${r.enabled ? "checked" : ""} ${isDefault(p, i) ? "disabled" : ""}>`, esc(r.name), `<span title="${esc(r.apps)}">${esc(r.apps || "Any")}</span>`, `<span title="${esc(r.targets)}">${esc(r.targets || "Any")}</span>`, esc(r.ports || "Any"), `<select data-n="${i}">${actionOptions(p, r)}</select>`]), sel, i => { sel = i; }, i => { sel = i; $("#re", m).click(); });
    const cols = $("table", m); cols.insertAdjacentHTML("afterbegin", '<colgroup><col style="width:44px"><col style="width:18%"><col style="width:24%"><col style="width:22%"><col style="width:10%"><col></colgroup>');
    $$("#rl input", m).forEach(b => { b.onchange = () => { p.rules[b.dataset.n].enabled = b.checked; }; });
    $$("#rl select", m).forEach(s => { s.style.width = "100%"; s.onchange = () => setAction(p.rules[s.dataset.n], s.value); });
  };
  const insert = r => { const at = p.rules.length - 1; p.rules.splice(at, 0, r); sel = at; draw(); };
  $("#ra", m).onclick = () => ruleEditor(p, null, insert);
  $("#rc", m).onclick = () => { if (!isDefault(p, sel)) insert({ ...clone(p.rules[sel]), name: p.rules[sel].name + " copy" }); };
  $("#re", m).onclick = () => ruleEditor(p, p.rules[sel], r => { p.rules[sel] = r; draw(); }, isDefault(p, sel));
  $("#rd", m).onclick = () => { if (!isDefault(p, sel)) { p.rules.splice(sel, 1); draw(); } };
  const move = d => { const j = sel + d; if (j < 0 || isDefault(p, sel) || j >= p.rules.length - 1) return; [p.rules[sel], p.rules[j]] = [p.rules[j], p.rules[sel]]; sel = j; draw(); };
  $("#ru", m).onclick = () => move(-1); $("#rn", m).onclick = () => move(1);
  draw();
}

function ruleEditor(p, cur, done, def) {
  const r = cur ? clone(cur) : { enabled: true, name: "New rule", apps: "", targets: "", ports: "", action: p.proxies.length ? "Proxy" : "Direct", ref: p.proxies[0]?.id || 0 };
  const dis = def ? "disabled" : "";
  const m = dialog(cur ? "Edit Proxification Rule" : "Add Proxification Rule", `
    <div class="form"><label>Name</label><input id="rnm" type="text" value="${esc(r.name)}" ${dis}><label>Enabled</label><input id="ren" type="checkbox" style="justify-self:start" ${r.enabled ? "checked" : ""} ${dis}></div>
    <label>Applications <span class="muted">— example: chrome.exe; "my app.exe"; *game*.exe (empty means any)</span></label>
    <textarea id="rap" spellcheck="false" ${dis}>${esc(r.apps)}</textarea>
    ${def ? "" : '<div class="row"><button class="btn" id="rbr" ${web ? "hidden" : ""}>Browse…</button><select id="rrun" style="flex:1"><option value="">Add a running application…</option></select></div>'}
    <label>Target hosts <span class="muted">— example: *.example.com; 192.168.*.*; 10.0.0.1-10.0.0.9; 10.0.0.0/8</span></label>
    <textarea id="rtg" spellcheck="false" ${dis}>${esc(r.targets)}</textarea>
    <div class="form"><label>Target ports</label><input id="rpt" type="text" value="${esc(r.ports)}" placeholder="80; 443; 8000-9000" ${dis}><label>Action</label><select id="rac">${actionOptions(p, r)}</select></div>`,
    [["Cancel"], ["OK", d => {
      const out = { ...r, name: $("#rnm", d).value.trim() || "Rule", enabled: $("#ren", d).checked, apps: $("#rap", d).value.trim(), targets: $("#rtg", d).value.trim(), ports: $("#rpt", d).value.trim() };
      if (!/^[\d\s;,\-]*$/.test(out.ports)) { toast("Target ports may only contain numbers, ranges and separators", "error"); return false; }
      if (!def && out.name.toLowerCase() === "default") { toast("The name Default is reserved", "error"); return false; }
      setAction(out, $("#rac", d).value); done(out);
    }, "primary"]]);
  $("#rpt", m).oninput = e => e.target.classList.toggle("invalid", !/^[\d\s;,\-]*$/.test(e.target.value));
  if (def) return;
  const add = n => { if (!n) return; const t = $("#rap", m); const q = /[\s;,]/.test(n) ? `"${n}"` : n; t.value = t.value.trim() ? t.value.trim().replace(/;$/, "") + "; " + q : q; };
  $("#rbr", m).onclick = () => call("browseApp").then(add);
  call("apps").then(list => { $("#rrun", m).insertAdjacentHTML("beforeend", (list || []).map(a => `<option>${esc(a)}</option>`).join("")); });
  $("#rrun", m).onchange = e => { add(e.target.value); e.target.value = ""; };
}

async function dnsDialog() {
  await loadProfile();
  const o = P.options;
  const m = dialog("Name Resolution", `
    ${checkRow("da", "Detect DNS settings automatically", o.autoDNS, "Hostnames go to the proxy when the Default rule uses a proxy.")}
    ${checkRow("dv", "Resolve hostnames through proxy", o.dnsViaProxy)}
    <div class="indent">${checkRow("dt", "Try local DNS first", o.tryLocalFirst)}</div>
    <label>Exclusion list <span class="muted">(these names are always resolved locally)</span></label>
    <textarea id="dx" spellcheck="false">${esc(o.exclusions)}</textarea>`,
    [["Cancel"], ["OK", d => edit(p => Object.assign(p.options, { autoDNS: $("#da", d).checked, dnsViaProxy: $("#dv", d).checked, tryLocalFirst: $("#dt", d).checked, exclusions: $("#dx", d).value.trim() })), "primary"]]);
  const sync = () => { $("#dv", m).disabled = $("#da", m).checked; $("#dt", m).disabled = $("#da", m).checked || !$("#dv", m).checked; };
  $("#da", m).onchange = $("#dv", m).onchange = sync; sync();
}

async function encryptionDialog() {
  await loadProfile();
  const cur = P.options.encryption;
  const radio = (v, l, h) => `<label class="check"><input type="radio" name="enc" value="${v}" ${cur === v ? "checked" : ""}><span>${l}<br><span class="muted">${h}</span></span></label>`;
  dialog("Passwords Encryption", `
    ${radio("disabled", "Do not encrypt", "Proxy passwords are stored as plain text in the profile.")}
    ${web ? "" : radio("heroproxy-user", "Current Windows user", "Only this account on this computer can read them.")}
    ${radio("heroproxy-master", "Master password", "AES-256. You are asked for it when HeroProxy starts.")}
    <div class="form indent"><label>Password</label><input id="m1" type="password"><label>Repeat</label><input id="m2" type="password"></div>`,
    [["Cancel"], ["OK", async d => {
      const mode = $("input[name=enc]:checked", d).value, a = $("#m1", d).value;
      if (mode === "heroproxy-master" && (!a || a !== $("#m2", d).value)) { toast("The two passwords must match", "error"); return false; }
      await call("setEncryption", { mode, master: a }); await loadProfile(true);
    }, "primary"]]);
}

async function newProfile() {
  const n = await prompt2("New Profile", "Profile name", "New profile");
  if (n) await call("new", { name: n }).then(refresh);
}
async function saveAs() {
  const n = await prompt2("Save Profile As", "Profile name", S.current);
  if (!n) return;
  if (n !== S.current && S.profiles.includes(n) && !await confirmBox("Replace profile", `"${n}" already exists. Replace it?`, "Replace")) return;
  await call("saveAs", { name: n }); toast("Profile saved"); refresh();
}
async function switchProfile(name, master = "") {
  try { await rpc("load", { name, master }); refresh(); }
  catch (e) {
    if (!/master password/i.test(e.message)) return toast(e.message, "error");
    const pw = await prompt2(`Unlock "${name}"`, "Master password", "", "password");
    if (pw) switchProfile(name, pw);
  }
}
const pickFile = () => new Promise(res => {
  const i = document.createElement("input");
  i.type = "file"; i.accept = ".ppx";
  i.onchange = async () => { const f = i.files[0]; if (!f) return res(null); const b = new Uint8Array(await f.arrayBuffer()); const enc = b[0] === 0xff ? "utf-16le" : b[0] === 0xfe ? "utf-16be" : "utf-8"; res({ name: f.name, data: new TextDecoder(enc).decode(b) }); };
  i.click();
});
async function importProfile(path = "", master = "", file = null) {
  if (web && !file) file = await pickFile();
  if (web && !file) return;
  const r = file ? await call("importData", { ...file, master }) : await call("import", { path, master });
  if (r.needMaster) {
    const pw = await prompt2("Protected profile", "Master password", "", "password");
    if (pw) importProfile(r.needMaster, pw, file);
    return;
  }
  if (!r.name) return;
  await refresh(); await loadProfile(true);
  const summary = `Imported “${r.name}”: ${P.proxies.length} proxy server(s), ${P.chains.length} chain(s), ${P.rules.length} rule(s).`;
  dialog("Profile imported", `<div>${esc(summary)}</div>${(r.warnings || []).map(w => `<div class="err">${esc(w)}</div>`).join("")}`, [["OK", null, "primary"]]);
}
async function exportProfile() {
  if (!web) return call("export").then(p => { if (p) toast("Exported to " + p); });
  const f = await call("exportData");
  const a = document.createElement("a");
  a.href = URL.createObjectURL(new Blob([f.data], { type: "application/xml" }));
  a.download = f.name; a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 5000);
}
function manageProfiles() {
  let sel = Math.max(0, S.profiles.indexOf(S.current));
  const m = dialog("Manage Profiles", `<div class="box" id="ml"></div>
    <div class="row"><button class="btn" id="mlo">Load</button><button class="btn" id="mrn">Rename…</button><button class="btn" id="mdu">Duplicate</button><button class="btn danger" id="mde">Delete</button></div>`, [["Close", null, "primary"]]);
  const draw = () => picker($("#ml", m), ["Profile", ""], S.profiles.map(n => [esc(n), n === S.current ? "active" : ""]), sel, i => { sel = i; }, i => switchProfile(S.profiles[i]).then(draw));
  const act = async fn => { const n = S.profiles[sel]; if (!n) return; await fn(n); await refresh(); sel = Math.min(sel, S.profiles.length - 1); draw(); };
  $("#mlo", m).onclick = () => act(n => switchProfile(n));
  $("#mrn", m).onclick = () => act(async n => { const to = await prompt2("Rename profile", "New name", n); if (to && to !== n) await call("rename", { name: n, to }); });
  $("#mdu", m).onclick = () => act(n => call("duplicate", { name: n }));
  $("#mde", m).onclick = () => act(async n => { if (await confirmBox("Delete profile", `Delete "${n}" permanently?`, "Delete")) await call("delete", { name: n }); });
  draw();
}

async function autoUpdateDialog() {
  await loadProfile();
  const o = P.options;
  const read = p => { p.options.updateURL = $("#uu").value.trim(); p.options.updateHours = Math.max(0, Number($("#uh").value) || 0); };
  dialog("Profile Auto Update", `
    <div class="muted">Downloads rules and servers from a .ppx file on a web server. Proxy logins saved here are kept. Use an https address you control, because whoever serves this file decides where your traffic goes.</div>
    <div class="form"><label>Address</label><input id="uu" type="text" value="${esc(o.updateURL)}" placeholder="https://example.com/profile.ppx">
    <label>Every (hours)</label><input id="uh" type="number" min="0" value="${o.updateHours || 0}"></div><div class="muted">0 hours turns automatic updates off.</div>`,
    [["Update now", async () => { await edit(read); await call("updateProfile"); toast("Profile updated"); refresh(); return false; }], ["Cancel"], ["OK", () => edit(read), "primary"]]);
}

function about() {
  dialog("About HeroProxy", `<div><b style="font-size:20px">HeroProxy ${esc(S.version)}</b></div>
    <div>A per-application proxy manager for Windows and Linux that reads Proxifier profiles.</div>
    <div class="muted">Build ${esc((S.update?.current || "").slice(0, 7) || "unknown")}</div>
    <div class="muted">Traffic capture uses WinDivert by basil00 (LGPLv3 / GPLv2) on Windows and nftables on Linux. HeroProxy is not affiliated with Proxifier or Initex.</div>`, [["OK", null, "primary"]]);
}

/* ---------- sidebar and top bar ---------- */
const VIEWS = [["conns", "Connections", I.list], ["traffic", "Traffic", I.chart], ["stats", "Statistics", I.stats], ["log", "Log", I.log]];
function navButton(parent, label, svg, run) {
  const b = document.createElement("button");
  b.innerHTML = `${svg}<span>${label}</span>`;
  b.title = label;
  b.onclick = run;
  $(parent).append(b);
  return b;
}
function drawSidebar() {
  for (const [id, label, svg] of VIEWS) navButton("#views", label, svg, () => showTab(id)).dataset.tab = id;
  navButton("#config", "Proxy servers", I.server, proxiesDialog);
  navButton("#config", "Rules", I.rules, rulesDialog);
  navButton("#config", "Name resolution", I.dns, dnsDialog);
  navButton("#config", "Import profile", I.import, () => importProfile());
  navButton("#config", "Appearance", I.look, appearanceDialog);
  $("#t_pf").onchange = e => switchProfile(e.target.value);
  $("#t_on").onclick = async () => {
    const b = $("#t_on");
    b.disabled = true; b.lastElementChild.textContent = S.running ? "Stopping…" : "Starting…";
    try { await call(S.running ? "stop" : "start"); }
    finally { b.disabled = false; await refresh(); }
  };
}

/* The card in the sidebar: offer, progress, or what went wrong. */
function drawUpdate() {
  const u = S.update || {}, el = $("#update");
  el.hidden = !(u.available || u.stage || u.error);
  if (el.hidden) return;
  html(el, u.stage ? `<b>Updating</b><div class="busy"><span class="spin"></span>${esc(u.stage)}</div>`
    : u.error ? `<b class="err">Update failed</b><div title="${esc(u.error)}">${esc(u.error)}</div><button class="btn primary">Try again</button>`
    : `<b>Update available</b><div title="${esc(u.note)}">${esc(u.note)}</div><button class="btn primary">Update now</button>`);
  const b = $("button", el);
  if (b) b.onclick = () => { b.disabled = true; call("applyUpdate").then(refresh); };
}

/* ---------- main views ---------- */
/* The connection table is virtual: only the rows on screen exist in the page,
   and a cell is written only when its text changes. */
let ROW = 36;
const pool = [];
let view = [], padTop, padBottom, overTable = false, frame = 0;

function makeRow() {
  const tr = document.createElement("tr");
  tr.innerHTML = '<td><div class="app"><span class="badge"></span><span><span></span></span></div></td><td></td><td><span></span> <span class="muted"></span></td><td></td><td class="num"></td><td class="num"></td>';
  const td = tr.children, app = td[0].firstChild;
  return { tr, td, badge: app.firstChild, name: app.lastChild.children[0], rule: td[2].children[0], via: td[2].children[1], seen: {} };
}
function set(r, key, value, apply) {
  if (r.seen[key] !== value) { r.seen[key] = value; apply(value); }
}
/* New connections slide in once. Rows are reused while scrolling, so this goes
   by connection id and not by element. */
const fresh = new Set(), reduced = matchMedia("(prefers-reduced-motion: reduce)");
const calm = { get matches() { return reduced.matches || !look.motion; } };
let newest = -1;
function noteNew(conns) {
  const added = conns.filter(c => c.id > newest);
  if (newest >= 0 && added.length <= 20 && !calm.matches) added.forEach(c => fresh.add(c.id));
  for (const c of added) newest = Math.max(newest, c.id);
}
function arrive(tr) {
  for (const td of tr.children) td.animate([{ opacity: 0, transform: "translateX(-10px)", backgroundColor: "var(--accent-soft)" }, { opacity: 1, transform: "none", backgroundColor: "var(--accent-soft)", offset: .35 }, { opacity: 1, backgroundColor: "transparent" }], { duration: 700, easing: "ease-out" });
}
function fill(r, c) {
  const st = c.status === "open" || c.status === "direct" ? "● " + dur(c.secs) : c.status === "closed" ? "closed " + dur(c.secs) : c.status === "error" ? c.error : c.status;
  const none = c.status === "blocked" || (c.status === "direct" && !c.sent && !c.recv);
  set(r, "id", c.id, v => { r.tr.dataset.id = v; });
  set(r, "cls", (c.status === "closed" ? "closed " : "") + (c.id === selected ? "sel" : ""), v => { r.tr.className = v; });
  const src = iconFor(c.path);
  if (c.path) appPaths.set(c.app, c.path);
  set(r, "app", c.app, v => { r.name.textContent = v; });
  set(r, "badge", c.app + "\n" + src, () => { r.badge.innerHTML = badgeHTML(c.app, src); r.badge.style.background = badgeColor(c.app, src); r.badge.classList.toggle("img", !!src); });
  set(r, "path", `${c.path || c.app} (${c.pid})`, v => { r.td[0].title = v; });
  set(r, "target", c.target, v => { r.td[1].textContent = v; });
  set(r, "ip", c.target + " — " + c.ip, v => { r.td[1].title = v; });
  set(r, "status", c.status, v => { r.td[3].className = "st-" + v; });
  set(r, "st", st, v => { r.td[3].textContent = v; });
  set(r, "err", c.error, v => { r.td[3].title = v; });
  set(r, "rule", c.rule, v => { r.rule.textContent = v; });
  set(r, "via", c.via, v => { r.via.textContent = "→ " + v; });
  set(r, "full", c.rule + " → " + c.via, v => { r.td[2].title = v; });
  set(r, "sent", none ? "—" : size(c.sent), v => { r.td[4].textContent = v; });
  set(r, "recv", none ? "—" : size(c.recv), v => { r.td[5].textContent = v; });
}
function renderRows() {
  const body = $("#ctable tbody"), sc = $("#cscroll");
  if (!padTop) {
    padTop = document.createElement("tr"); padBottom = document.createElement("tr");
    for (const p of [padTop, padBottom]) { p.className = "pad"; p.innerHTML = `<td colspan="${shownColumns ? shownColumns.filter(Boolean).length : 6}"></td>`; }
    body.append(padTop, padBottom);
  }
  const first = Math.max(0, Math.min(Math.floor(sc.scrollTop / ROW) - 4, view.length - 1));
  const count = Math.max(0, Math.min(view.length - first, Math.ceil(sc.clientHeight / ROW) + 8));
  while (pool.length < count) {
    const r = makeRow();
    if (shownColumns) [...r.tr.children].forEach((cell, i) => cell.classList.toggle("off", !shownColumns[i]));
    pool.push(r);
  }
  padTop.firstChild.style.height = first * ROW + "px";
  padBottom.firstChild.style.height = (view.length - first - count) * ROW + "px";
  pool.forEach((r, i) => {
    if (i >= count) return r.tr.remove();
    fill(r, view[first + i]);
    if (!r.tr.isConnected) body.insertBefore(r.tr, padBottom);
    if (fresh.delete(view[first + i].id)) arrive(r.tr);
  });
}
/* ---------- filtering and sorting the connection list ---------- */
let F = { state: "all", direct: true, proxied: true, blocked: true, apps: [], rules: [], sort: "", dir: 1 }, filtersLoaded = false;
const kind = c => c.status === "blocked" ? "blocked" : c.via === "Direct" ? "direct" : "proxied";
const live = c => c.status === "open" || c.status === "connecting" || c.status === "direct";
const shown = c => F[kind(c)] && !F.apps.includes(c.app) && !F.rules.includes(c.rule) &&
  (F.state === "all" || (F.state === "active" ? live(c) : c.status === "error"));
function loadFilters() {
  if (filtersLoaded || S.settings.filters === undefined) return;
  filtersLoaded = true;
  try { Object.assign(F, JSON.parse(S.settings.filters || "{}")); } catch {}
}
function setFilters(patch) {
  Object.assign(F, patch);
  $("#cscroll").scrollTop = 0;
  drawConns();
  setting({ filters: JSON.stringify(F) }).catch(() => {});
}
function drawFilters(total, visible) {
  const n = { direct: 0, proxied: 0, blocked: 0 };
  for (const c of S.conns) n[kind(c)]++;
  const seg = [["all", "All"], ["active", "Active"], ["error", "Failed"]].map(([v, l]) => `<button data-state="${v}" class="${F.state === v ? "on" : ""}">${l}</button>`).join("");
  const kinds = [["proxied", "Proxied"], ["direct", "Direct"], ["blocked", "Blocked"]].map(([k, l]) =>
    `<button class="toggle ${F[k] ? "on" : ""}" data-kind="${k}" aria-pressed="${F[k]}" title="${F[k] ? "Hide" : "Show"} ${l.toLowerCase()} connections">${F[k] ? I.check : ""}${l}<em>${n[k]}</em></button>`).join("");
  const hidden = [...F.apps.map(a => ["apps", a]), ...F.rules.map(r => ["rules", r])].map(([list, v]) =>
    `<button class="hid" data-list="${list}" data-value="${esc(v)}" title="Show again">${list === "rules" ? "Rule: " : ""}${esc(v)} ✕</button>`).join("");
  const filtering = hidden || F.state !== "all" || !F.direct || !F.proxied || !F.blocked;
  html($("#filters"), `<div class="seg">${seg}</div>${kinds}${hidden}<span class="spacer"></span>${filtering || visible !== total ? `<span class="muted">${visible} of ${total}</span><button class="link" data-reset>Reset</button>` : ""}`);
}
$("#filters").onclick = e => {
  const b = e.target.closest("button"); if (!b) return;
  const d = b.dataset;
  if (d.state) setFilters({ state: d.state });
  else if (d.kind) setFilters({ [d.kind]: !F[d.kind] });
  else if (d.list) setFilters({ [d.list]: F[d.list].filter(v => v !== d.value) });
  else { $("#filter").value = ""; setFilters({ state: "all", direct: true, proxied: true, blocked: true, apps: [], rules: [] }); }
};
$("#chead").onclick = e => {
  const key = e.target.closest("th")?.dataset.sort; if (!key) return;
  // ascending, descending, then back to the order of arrival
  setFilters(F.sort !== key ? { sort: key, dir: 1 } : F.dir === 1 ? { dir: -1 } : { sort: "", dir: 1 });
};
function drawSort() {
  $$("#chead th").forEach(th => th.dataset.dir = th.dataset.sort === F.sort ? (F.dir > 0 ? "up" : "down") : "");
}
const compare = (a, b) => {
  const x = a[F.sort], y = b[F.sort];
  return (typeof x === "number" ? x - y : String(x).localeCompare(String(y))) * F.dir || a.id - b.id;
};

function drawConns() {
  const sc = $("#cscroll");
  loadFilters();
  const atEnd = !F.sort && !overTable && sc.scrollTop + sc.clientHeight >= sc.scrollHeight - 4;
  const q = $("#filter").value.toLowerCase();
  let conns = S.conns;
  noteNew(conns);
  // Rows do not disappear while the pointer is over them.
  if (overTable && !q) {
    const live = new Set(conns.map(c => c.id));
    const kept = view.filter(c => !live.has(c.id)).map(c => ({ ...c, status: c.status === "open" || c.status === "direct" ? "closed" : c.status }));
    if (kept.length) conns = [...conns, ...kept].sort((a, b) => a.id - b.id);
  }
  const total = conns.length;
  view = conns.filter(c => shown(c) && (!q || (c.app + " " + c.target + " " + c.rule + " " + c.via).toLowerCase().includes(q)));
  if (F.sort) view.sort(compare);
  drawFilters(total, view.length);
  drawSort();
  renderRows();
  if (atEnd) { sc.scrollTop = view.length * ROW; renderRows(); }
  const e = $("#empty");
  e.style.display = view.length ? "none" : "flex";
  if (!view.length) html(e, S.conns.length ? "<div>Every connection is hidden by the filters</div>" : S.running ? "<div>Waiting for connections…</div>" : "<div><b>Proxifying is off</b></div><div>Press Start at the top right.</div>");
  const cc = $("#ccount");
  cc.hidden = tab !== "conns" || !S.active;
  text(cc, S.active + " active");
}
const written = new WeakMap();
function html(el, v) { if (written.get(el) !== v) { written.set(el, v); el.innerHTML = v; } }
function text(el, v) { if (el.textContent !== v) el.textContent = v; }
const redrawRows = () => { if (!frame) frame = requestAnimationFrame(() => { frame = 0; renderRows(); }); };
$("#cscroll").addEventListener("scroll", redrawRows, { passive: true });
$("#cscroll").onmouseenter = () => { overTable = true; };
$("#cscroll").onmouseleave = () => { overTable = false; };
addEventListener("resize", () => { redrawRows(); if (tab === "traffic") drawGraph(); });
$("#ctable tbody").onclick = e => { const tr = e.target.closest("tr"); if (tr?.dataset.id) { selected = +tr.dataset.id; renderRows(); } };
$("#ctable tbody").oncontextmenu = e => {
  e.preventDefault();
  const tr = e.target.closest("tr"); if (!tr?.dataset.id) return;
  selected = +tr.dataset.id;
  const c = view.find(x => x.id === selected); if (!c) return;
  renderRows(); closeMenus();
  const hide = [SEP,
    item(`Hide ${c.app}`, () => setFilters({ apps: [...new Set([...F.apps, c.app])] })),
    item(`Hide rule “${c.rule}”`, () => setFilters({ rules: [...new Set([...F.rules, c.rule])] })),
    item("Hide Direct Connections", () => setFilters({ direct: false }))];
  const host = c.target.replace(/:\d+$/, "").replace(/[\[\]]/g, "");
  const make = async (name, apps, targets) => {
    await loadProfile();
    const p = clone(P);
    ruleEditor(p, { enabled: true, name, apps, targets, ports: "", action: p.proxies.length ? "Proxy" : "Direct", ref: p.proxies[0]?.id || 0 }, async r => { p.rules.unshift(r); await saveProfile(p); toast("Rule added at the top"); });
  };
  showMenu([
    item("Close Connection", () => call("kill", { id: c.id }), { disabled: c.status !== "open" && c.status !== "connecting" }),
    SEP,
    item("New rule for " + c.app + "…", () => make(c.app.replace(/\.exe$/i, ""), c.app.includes(" ") ? `"${c.app}"` : c.app, "")),
    item("New rule for " + host + "…", () => make(host, "", host)),
    SEP,
    item("Copy Target", () => navigator.clipboard.writeText(c.target).catch(() => toast("Could not copy", "error"))),
    ...hide,
  ], e.clientX, e.clientY);
};
$("#filter").oninput = drawConns;

function addLog(entries) {
  if (!entries.length) return;
  const l = $("#log");
  const atEnd = l.scrollTop + l.clientHeight >= l.scrollHeight - 6;
  lastSeq = entries[entries.length - 1].seq;
  l.insertAdjacentHTML("beforeend", entries.slice(-400).map(e => `<div class="${esc(e.level)}"><time>[${esc(e.time)}]</time>${esc(e.text)}</div>`).join(""));
  while (l.childElementCount > 400) l.firstChild.remove();
  if (atEnd) l.scrollTop = l.scrollHeight;
}

/* ---------- traffic ---------- */
const card = (label, value, note = "") => `<div class="card"><span class="muted">${label}</span><b>${value}</b><small class="muted">${note}</small></div>`;
let sampleAt = 0, sampleSeen = -1, pointer = null, animating = false;

// The next round number above v, in the units the labels use.
function niceMax(v) {
  let unit = 1024;
  while (v > unit * 500) unit *= 1024;
  return unit * ([1, 2, 5, 10, 20, 50, 100, 200, 500].find(m => unit * m >= v) || 1024);
}

function drawTraffic() {
  const H = S.history || [], down = H.map(s => s[1]), up = H.map(s => s[0]);
  const peak = a => Math.max(0, ...a), mean = a => a.length ? Math.round(a.reduce((x, y) => x + y, 0) / a.length) : 0;
  const last = H[H.length - 1] || [0, 0];
  html($("#ttiles"), card("Download", rate(last[1]), "peak " + rate(peak(down))) + card("Upload", rate(last[0]), "peak " + rate(peak(up))) +
    card("Average download", rate(mean(down)), "over 2 minutes") + card("Total", size(S.sent + S.recv), `↓ ${size(S.recv)} · ↑ ${size(S.sent)}`));

  const apps = new Map();
  for (const c of S.conns) {
    if (!c.rrate && !c.srate) continue;
    const a = apps.get(c.app) || { name: c.app, down: 0, up: 0 };
    a.down += c.rrate; a.up += c.srate; apps.set(c.app, a);
  }
  const top = [...apps.values()].sort((a, b) => b.down + b.up - a.down - a.up).slice(0, 5);
  const most = top.length ? top[0].down + top[0].up : 1;
  html($("#talkers"), `<h3>Using the network now</h3>` + (top.length ? top.map(a =>
    `<div class="talker">${appCell(a.name)}<div class="bar"><i style="width:${Math.max(1, (a.down + a.up) / most * 100)}%"></i></div><span class="num">↓ ${rate(a.down)}</span><span class="num muted">↑ ${rate(a.up)}</span></div>`).join("")
    : `<div class="muted">Nothing is being transferred. Direct connections are not measured.</div>`));

  if (S.uptime !== sampleSeen) { sampleSeen = S.uptime; sampleAt = performance.now(); }
  drawGraph();
  animate();
}

/* Scroll the graph between samples instead of jumping once a second. */
function animate() {
  if (animating || calm.matches) return;
  animating = true;
  const step = () => {
    if (tab !== "traffic" || document.hidden || performance.now() - sampleAt > 1100) { animating = false; return; }
    drawGraph();
    requestAnimationFrame(step);
  };
  requestAnimationFrame(step);
}

function drawGraph() {
  const c = $("#graph"), w = c.clientWidth, h = c.clientHeight, d = devicePixelRatio || 1;
  if (!w || !h) return;
  if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) { c.width = Math.round(w * d); c.height = Math.round(h * d); }
  const g = c.getContext("2d"); g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h);
  const style = getComputedStyle(document.documentElement), css = n => style.getPropertyValue(n).trim();
  const H = S.history || [], max = niceMax(Math.max(1024, ...H.flat()));
  const left = 66, right = w - 6, top = 8, bottom = h - 20, step = (right - left) / 118;
  g.font = `11px ${getComputedStyle(document.body).fontFamily}`;
  g.fillStyle = css("--muted"); g.strokeStyle = css("--line"); g.lineWidth = 1;
  g.textAlign = "right"; g.textBaseline = "middle";
  for (let i = 0; i <= 4; i++) {
    const y = Math.round(bottom - (bottom - top) * i / 4) + .5;
    g.beginPath(); g.moveTo(left, y); g.lineTo(right, y); g.stroke();
    g.fillText(i ? rate(max * i / 4) : "0", left - 8, y);
  }
  g.textBaseline = "alphabetic";
  for (const [at, label, align] of [[left, "2 min ago", "left"], [(left + right) / 2, "1 min ago", "center"], [right, "now", "right"]]) { g.textAlign = align; g.fillText(label, at, h - 4); }
  if (!H.length) return;

  const t = calm.matches ? 1 : Math.min(1, (performance.now() - sampleAt) / 1000);
  const x = i => right - (H.length - 1 - i) * step + step * (1 - t), y = v => bottom - (v / max) * (bottom - top);
  g.save(); g.beginPath(); g.rect(left, 0, right - left, bottom + 1); g.clip();
  for (const [idx, color] of [[1, css("--down")], [0, css("--up")]]) {
    g.beginPath();
    H.forEach((s, i) => { // control points at the midpoint keep the curve from overshooting
      if (!i) return g.moveTo(x(0), y(s[idx]));
      const m = (x(i - 1) + x(i)) / 2;
      g.bezierCurveTo(m, y(H[i - 1][idx]), m, y(s[idx]), x(i), y(s[idx]));
    });
    g.strokeStyle = color; g.lineWidth = 2; g.lineJoin = "round"; g.stroke();
    g.lineTo(x(H.length - 1), bottom); g.lineTo(x(0), bottom); g.closePath();
    const fill = g.createLinearGradient(0, top, 0, bottom);
    fill.addColorStop(0, color + "40"); fill.addColorStop(1, color + "00");
    g.fillStyle = fill; g.fill();
  }
  const tip = $("#tip");
  const i = pointer === null || pointer < left || pointer > right ? -1 : Math.round(H.length - 1 - (right + step * (1 - t) - pointer) / step);
  if (i >= 0 && i < H.length) {
    g.strokeStyle = css("--muted"); g.lineWidth = 1;
    g.beginPath(); g.moveTo(x(i), top); g.lineTo(x(i), bottom); g.stroke();
    for (const [idx, color] of [[1, css("--down")], [0, css("--up")]]) {
      g.beginPath(); g.arc(x(i), y(H[i][idx]), 4, 0, 7); g.fillStyle = color; g.fill();
      g.lineWidth = 2; g.strokeStyle = css("--bg"); g.stroke();
    }
    const ago = H.length - 1 - i;
    html(tip, `<span class="muted">${ago ? ago + " s ago" : "now"}</span><div><i class="down"></i>Download <b>${rate(H[i][1])}</b></div><div><i class="up"></i>Upload <b>${rate(H[i][0])}</b></div>`);
    tip.hidden = false;
    tip.style.left = (x(i) + 190 > w ? x(i) - 180 : x(i) + 12) + "px";
  } else tip.hidden = true;
  g.restore();
}
$("#graph").onmousemove = e => { pointer = e.offsetX; drawGraph(); };
$("#graph").onmouseleave = () => { pointer = null; drawGraph(); };

/* ---------- statistics ---------- */
function appCell(name) {
  const src = iconFor(appPaths.get(name));
  return `<div class="app"><span class="badge small ${src ? "img" : ""}" style="background:${badgeColor(name, src)}">${badgeHTML(name, src)}</span><span>${esc(name)}</span></div>`;
}
let statsBy = "byApp", statsSort = "traffic";
const routeColors = new Map(); // a proxy keeps its colour when the order changes
function routeColor(name) {
  if (name === "Direct") return "var(--muted)";
  if (name === "Blocked") return "var(--err)";
  if (!routeColors.has(name)) routeColors.set(name, ["var(--accent)", "#e0792b", "#0f9d8a", "#b554b0"][routeColors.size % 4]);
  return routeColors.get(name);
}
/* Usage kept across restarts, by day and by month. */
let span = "7d", usage = null, usageAt = 0, usageBusy = false;
async function loadUsage() {
  if (usageBusy) return;
  usageBusy = true;
  const asked = span;
  try {
    const r = await call("usage", { name: asked });
    if (r && asked === span) { usage = r; usageAt = Date.now(); }
  } finally { usageBusy = false; }
  if (tab === "stats" && statsBy === "history") drawStats();
}
const bucketName = (key, long) => {
  const [y, m, d] = key.split("-").map(Number);
  return new Date(y, m - 1, d || 1).toLocaleDateString("en", d ? { month: "short", day: "numeric", ...(long && { weekday: "short" }) } : { month: "short", ...(long && { year: "numeric" }) });
};
function drawHistory(tabs) {
  if (Date.now() - usageAt > 10000) loadUsage();
  const ranges = `<div class="seg">${[["7d", "7 days"], ["30d", "30 days"], ["12m", "12 months"]].map(([v, l]) => `<button data-span="${v}" class="${span === v ? "on" : ""}">${l}</button>`).join("")}</div>`;
  let body = '<p class="muted">Loading…</p>';
  if (usage) {
    const all = usage.buckets.reduce((n, b) => [n[0] + b.sent, n[1] + b.recv], [0, 0]);
    const top = niceMax(Math.max(1024, ...usage.buckets.map(b => b.sent + b.recv)));
    const every = usage.buckets.length > 12 ? 5 : 1, last = usage.buckets.length - 1;
    const most = Math.max(1, ...usage.apps.map(a => a.sent + a.recv));
    body = `<p class="total"><b>${size(all[0] + all[1])}</b> <span class="muted">↓ ${size(all[1])} · ↑ ${size(all[0])}</span></p>
      <div class="keys"><span><i style="background:var(--down)"></i>Download</span><span><i style="background:var(--up)"></i>Upload</span></div>
      <div class="days"><div class="scale"><span>${size(top)}</span><span>${size(top / 2)}</span><span>0</span></div>
      <div class="columns">${usage.buckets.map((b, i) => `<div class="column" tabindex="0" data-tip="${bucketName(b.key, true)}&#10;↓ ${size(b.recv)}&#10;↑ ${size(b.sent)}"><div class="stack">${b.sent ? `<i class="up" style="height:${b.sent / top * 100}%"></i>` : ""}${b.recv ? `<i class="down" style="height:${b.recv / top * 100}%"></i>` : ""}</div><span>${(last - i) % every ? "" : bucketName(b.key)}</span></div>`).join("")}</div></div>
      <table class="grid"><colgroup><col style="width:30%"><col><col style="width:110px"><col style="width:110px"></colgroup>
      <thead><tr><th>Application</th><th>Share of data</th><th class="num">Sent</th><th class="num">Received</th></tr></thead>
      <tbody>${usage.apps.slice(0, 50).map(a => `<tr><td title="${esc(a.name)}">${appCell(a.name)}</td><td><div class="bar"><i style="width:${Math.max(1, (a.sent + a.recv) / most * 100)}%"></i></div></td><td class="num">${size(a.sent)}</td><td class="num">${size(a.recv)}</td></tr>`).join("")}</tbody></table>
      ${usage.apps.length ? '<div><button class="btn danger" data-clear>Clear history…</button></div>' : '<p class="muted">Nothing recorded yet.</p>'}`;
  }
  html($("#stats"), `${tabs}<div class="ranges">${ranges}</div>${body}`);
}
function drawStats() {
  const tabs = [["byApp", "Applications"], ["byRule", "Rules"], ["byProxy", "Proxies"], ["history", "History"]].map(([v, l]) => `<button data-by="${v}" class="${statsBy === v ? "on" : ""}">${l}</button>`).join("");
  if (statsBy === "history") return drawHistory(`<div class="seg">${tabs}</div>`);
  const all = S.byProxy.reduce((n, t) => n + t.conns, 0);
  const share = [...S.byProxy].filter(t => t.conns).sort((a, b) => b.conns - a.conns);
  const percent = n => all ? Math.round(n / all * 100) : 0;
  const routes = all ? `<h3>Where connections go</h3>
    <div class="share">${share.map(t => `<i style="flex:${t.conns};background:${routeColor(t.name)}" title="${esc(t.name)}: ${t.conns} (${percent(t.conns)}%)"></i>`).join("")}</div>
    <div class="keys">${share.map(t => `<span><i style="background:${routeColor(t.name)}"></i>${esc(t.name)} <b>${percent(t.conns)}%</b> <span class="muted">${t.conns}</span></span>`).join("")}</div>` : "";
  const weight = t => statsSort === "conns" ? t.conns : t.sent + t.recv;
  const list = [...S[statsBy]].sort((a, b) => weight(b) - weight(a) || a.name.localeCompare(b.name)).slice(0, 50);
  const most = Math.max(1, ...list.map(weight));
  const head = (key, label) => `<th class="num sortable" data-order="${key}" data-dir="${statsSort === key ? "down" : ""}">${label}</th>`;
  html($("#stats"), `<div class="cards">${card("Data", size(S.sent + S.recv), `↓ ${size(S.recv)} · ↑ ${size(S.sent)}`)}${card("Connections", S.opened, S.active + " active")}${card("Failed", S.failed, S.opened ? Math.round(S.failed / S.opened * 100) + "% of all" : "")}${card("Blocked", S.blocked, "by rules")}${card("Running for", dur(S.uptime))}</div>
    ${routes}
    <div class="seg">${tabs}</div>
    <table class="grid"><colgroup><col style="width:28%"><col><col style="width:80px"><col style="width:100px"><col style="width:100px"></colgroup>
    <thead><tr><th>${statsBy === "byApp" ? "Application" : statsBy === "byRule" ? "Rule" : "Proxy"}</th><th>Share of ${statsSort === "conns" ? "connections" : "data"}</th>${head("conns", "Conns")}<th class="num">Sent</th>${head("traffic", "Received")}</tr></thead>
    <tbody>${list.map(t => `<tr><td title="${esc(t.name)}">${statsBy === "byApp" ? appCell(t.name) : esc(t.name)}</td><td><div class="bar"><i style="width:${weight(t) ? Math.max(1, weight(t) / most * 100) : 0}%"></i></div></td><td class="num">${t.conns}</td><td class="num">${size(t.sent)}</td><td class="num">${size(t.recv)}</td></tr>`).join("")}</tbody></table>
    ${list.length ? "" : '<p class="muted">Nothing yet.</p>'}`);
}
$("#stats").onclick = async e => {
  const range = e.target.closest("[data-span]");
  if (range) { span = range.dataset.span; usage = null; usageAt = 0; return drawStats(); }
  if (e.target.closest("[data-clear]")) {
    if (await confirmBox("Clear history", "Delete the recorded usage of all days? This cannot be undone.", "Delete")) { await call("clearUsage"); usage = null; usageAt = 0; drawStats(); }
    return;
  }
  const by = e.target.closest("[data-by]"), order = e.target.closest("[data-order]");
  if (by) statsBy = by.dataset.by;
  else if (order) statsSort = order.dataset.order;
  else return;
  drawStats();
};

let tab = "conns";
function showTab(n) {
  tab = n;
  $$("#views button").forEach(b => b.classList.toggle("on", b.dataset.tab === n));
  $$(".pane").forEach(p => p.classList.toggle("on", p.id === n));
  text($("#title"), VIEWS.find(v => v[0] === n)[1]);
  $("#filter").hidden = n !== "conns";
  draw();
  if (n === "log") $("#log").scrollTop = $("#log").scrollHeight;
}

function applySettings() {
  const s = S.settings;
  document.documentElement.dataset.theme = s.theme;
  applyLook();
  $("#status").style.display = s.statusBar ? "" : "none";
}

function draw() {
  if (!S.byApp) return;
  applySettings();
  drawUpdate();
  drawConns();
  if (tab === "traffic") drawTraffic();
  if (tab === "stats") drawStats();
  const [up, down] = S.history.at(-1) || [0, 0];
  html($("#status"), `<span>${S.running ? "Proxifying" : "Stopped"}</span><span>${S.active} active connections</span><span class="spacer"></span><span>↓ ${rate(down)}</span><span>↑ ${rate(up)}</span><span>Total ↓ ${size(S.recv)} ↑ ${size(S.sent)}</span>`);
  const on = $("#t_on");
  on.classList.toggle("on", S.running);
  if (!on.disabled) text(on.lastElementChild, S.running ? "Proxifying" : "Start");
  on.title = S.running ? "Click to stop" : "Click to start";
  const sel = $("#t_pf");
  if (document.activeElement !== sel) { html(sel, S.profiles.map(n => `<option>${esc(n)}</option>`).join("")); sel.value = S.current; }
}

async function refresh() {
  const s = await rpc("state", { after: lastSeq });
  addLog(s.log.filter(e => e.seq > lastSeq));
  S = s;
  if (s.rev !== rev) { rev = s.rev; await loadProfile(true); }
  if (!s.hidden) draw();
  if (s.notice) s.notice.forEach(n => toast(n, "error"));
  if (s.locked && !unlockShown) { unlockShown = true; switchProfile(s.locked); }
}

document.addEventListener("keydown", e => {
  if (e.key === "Escape") {
    if ($("#popup").childElementCount) return closeMenus();
    $$("#overlay .modal:not(.closing)").pop()?.close();
  }
  if (!e.ctrlKey || $("#overlay .modal:not(.closing)")) return;
  const k = { n: newProfile, s: saveAs, m: manageProfiles, o: () => importProfile() }[e.key.toLowerCase()];
  if (k) { e.preventDefault(); closeMenus(); k(); }
});
document.addEventListener("contextmenu", e => { if (!e.target.closest("input,textarea,#log")) e.preventDefault(); });

/* Stop a dropped file from navigating away from the app. */
addEventListener("dragover", e => e.preventDefault());
addEventListener("drop", e => e.preventDefault());

drawSidebar();
showTab("conns");
(async function poll() {
  try { await refresh(); } catch (e) { console.error(e); }
  setTimeout(poll, S.hidden ? 3000 : 1000);
})();
