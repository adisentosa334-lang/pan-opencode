"use strict";

const $ = (id) => document.getElementById(id);
const state = {
  key: localStorage.getItem("panopencode_key") || "",
  cfg: null,
  status: null,
  pollTimer: null,
  logTimer: null,
};

function showLogin(message) {
  $("app").hidden = true;
  $("login").hidden = false;
  const err = $("loginError");
  if (message) {
    err.textContent = message;
    err.hidden = false;
  } else {
    err.hidden = true;
  }
  $("loginKey").focus();
}

function showApp() {
  $("login").hidden = true;
  $("app").hidden = false;
}

function setFeedback(el, text, kind) {
  el.textContent = text;
  el.className = "feedback" + (kind ? " " + kind : "");
}

function showGlobalError(message) {
  $("globalErrorText").textContent = message;
  $("globalError").hidden = false;
}

function hideGlobalError() {
  $("globalError").hidden = true;
}

async function api(path, options) {
  const opts = Object.assign({}, options || {});
  opts.headers = Object.assign({}, opts.headers || {});
  if (state.key) opts.headers["Authorization"] = "Bearer " + state.key;
  if (opts.body && !opts.headers["Content-Type"]) {
    opts.headers["Content-Type"] = "application/json";
  }
  const res = await fetch(path, opts);
  if (res.status === 401) {
    showLogin("API key salah atau sudah berubah.");
    throw new Error("unauthorized");
  }
  const text = await res.text();
  let data = null;
  if (text) {
    try { data = JSON.parse(text); } catch (_) { data = null; }
  }
  if (!res.ok) {
    const msg = data && data.error && data.error.message ? data.error.message : ("HTTP " + res.status);
    throw new Error(msg);
  }
  return data;
}

function fmtUptime(sec) {
  if (!sec && sec !== 0) return "-";
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (h > 0) return h + "j " + m + "m";
  if (m > 0) return m + "m " + s + "s";
  return s + "s";
}

function renderStatus(st) {
  state.status = st;
  $("statusLoading").hidden = true;
  $("statusBody").hidden = false;
  const eg = st.egress || {};
  const ip = st.ip || {};
  $("fEffective").textContent = eg.effective || "-";
  $("fMode").textContent = eg.mode || "-";
  $("fIP").textContent = ip.ip || "-";
  const led = st.ledger || {};
  $("fBlock").textContent = led.currentBlock || "-";
  $("fLedger").textContent = led.enabled ? (led.spent + " / " + led.blocks + " terpakai") : "-";
  $("fReset").textContent = led.resetUtc || "-";
  $("fColo").textContent = ip.colo || "-";
  const url = (st.tunnel && st.tunnel.publicUrl) || "";
  $("fTunnel").textContent = url || "-";
  $("publicUrlShow").value = url;
  const ipErr = $("ipError");
  if (ip.error) {
    ipErr.textContent = "Cek IP gagal: " + ip.error;
    ipErr.hidden = false;
  } else {
    ipErr.hidden = true;
  }
  const dot = $("sideDot");
  dot.className = "dot " + (ip.ip && !ip.error ? "ok" : "warn");
  dot.title = ip.ip && !ip.error ? "Egress menjawab" : "Egress bermasalah";
  renderWarp(st.warp || {});
  renderTor(st.tor || {});
}

function renderWarp(w) {
  const el = $("warpState");
  if (!w.available) {
    el.textContent = "Daemon tidak tersedia";
    el.className = "error-text";
  } else if (w.connected) {
    el.textContent = "Connected";
    el.className = "ok-text";
  } else {
    el.textContent = "Disconnected";
    el.className = "";
  }
  $("warpCli").textContent = w.cli || "-";
  $("warpRaw").textContent = w.status || w.error || "-";
}

function renderTor(t) {
  $("torAddrShow").textContent = t.addr || "-";
  const s = t.socks || {};
  const c = t.control || {};
  const fmt = (m, a, b) => a + ": " + (m[a] ? "aktif" : "mati") + ", " + b + ": " + (m[b] ? "aktif" : "mati");
  $("torSocks").textContent = fmt(s, "9050", "9150");
  $("torControl").textContent = fmt(c, "9051", "9151");
}

async function refreshStatus() {
  try {
    const st = await api("/api/status");
    hideGlobalError();
    renderStatus(st);
  } catch (e) {
    if (e.message === "unauthorized") return;
    showGlobalError("Status gagal dimuat: " + e.message);
  }
}

function readEgressFields() {
  const modeEl = document.querySelector('input[name="egressMode"]:checked');
  return {
    egressMode: modeEl ? modeEl.value : "auto",
    proxyUrl: $("proxyUrl").value.trim(),
    torAddr: $("torAddr").value.trim(),
    proxyPool: $("proxyPool").value,
    ipv4Only: $("ipv4Only").checked,
  };
}

function updateFieldVisibility() {
  const modeEl = document.querySelector('input[name="egressMode"]:checked');
  const mode = modeEl ? modeEl.value : "auto";
  $("proxyField").hidden = mode !== "proxy";
  $("torField").hidden = mode !== "tor";
  $("poolField").hidden = mode !== "pool";
}

function fillConfig(cfg) {
  state.cfg = cfg;
  const radio = document.querySelector('input[name="egressMode"][value="' + cfg.egressMode + '"]');
  if (radio) radio.checked = true;
  $("proxyUrl").value = cfg.proxyUrl || "";
  $("torAddr").value = cfg.torAddr || "";
  $("proxyPool").value = cfg.proxyPool || "";
  $("ipv4Only").checked = !!cfg.ipv4Only;
  $("ocKey").value = cfg.opencodeKey || "";
  $("maxRetries").value = cfg.maxRetries;
  $("rotateCmd").value = cfg.rotateCmd || "";
  $("publicUrlInput").value = cfg.publicUrl || "";
  updateFieldVisibility();
}

async function loadConfig() {
  const cfg = await api("/api/config");
  fillConfig(cfg);
}

async function saveConfig(next, msgEl) {
  setFeedback(msgEl, "Menyimpan...", "");
  try {
    const res = await api("/api/config", { method: "PUT", body: JSON.stringify(next) });
    fillConfig(res.config);
    setFeedback(msgEl, "Tersimpan. Egress efektif: " + res.effective, "ok");
    await refreshStatus();
  } catch (e) {
    if (e.message !== "unauthorized") setFeedback(msgEl, "Gagal: " + e.message, "err");
  }
}

function buildConfigFromEgress() {
  return Object.assign({}, state.cfg || {}, readEgressFields());
}

function buildConfigFromSettings() {
  const retries = parseInt($("maxRetries").value, 10);
  return Object.assign({}, state.cfg || {}, {
    maxRetries: isNaN(retries) ? 0 : retries,
    rotateCmd: $("rotateCmd").value.trim(),
    publicUrl: $("publicUrlInput").value.trim(),
  });
}

async function loadKey() {
  const data = await api("/api/key");
  $("apiKeyShow").value = data.apiKey || "";
}

async function loadLogs() {
  try {
    const data = await api("/api/logs");
    const lines = data.lines || [];
    if (lines.length === 0) {
      $("logsEmpty").hidden = false;
      $("logsBody").textContent = "";
    } else {
      $("logsEmpty").hidden = true;
      $("logsBody").textContent = lines.join("\n");
      $("logsBody").scrollTop = $("logsBody").scrollHeight;
    }
  } catch (e) {
    if (e.message !== "unauthorized") showGlobalError("Log gagal dimuat: " + e.message);
  }
}

async function copyText(text, msgEl) {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
  } catch (_) {
    const ta = document.createElement("textarea");
    ta.value = text;
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand("copy"); } catch (__) {}
    document.body.removeChild(ta);
  }
  setFeedback(msgEl, "Tersalin", "ok");
  setTimeout(() => {
    if (msgEl.textContent === "Tersalin") setFeedback(msgEl, "", "");
  }, 2000);
}

function setActiveNav(section) {
  document.querySelectorAll(".nav-link").forEach((a) => {
    if (a.dataset.section === section) a.setAttribute("aria-current", "true");
    else a.removeAttribute("aria-current");
  });
}

async function warpAction(action) {
  const btns = document.querySelectorAll(".warp-action");
  btns.forEach((b) => { b.disabled = true; });
  setFeedback($("warpMsg"), "Menjalankan " + action + "...", "");
  try {
    const res = await api("/api/warp/action", { method: "POST", body: JSON.stringify({ action: action }) });
    if (res.status) renderWarp(res.status);
    if (res.ok) setFeedback($("warpMsg"), "Selesai: " + (res.output || action), "ok");
    else setFeedback($("warpMsg"), "Gagal: " + (res.error || res.output || action), "err");
    await refreshStatus();
  } catch (e) {
    if (e.message !== "unauthorized") setFeedback($("warpMsg"), "Gagal: " + e.message, "err");
  } finally {
    btns.forEach((b) => { b.disabled = false; });
  }
}

async function regenerateKey() {
  try {
    const res = await api("/api/key/regenerate", { method: "POST" });
    state.key = res.apiKey;
    localStorage.setItem("panopencode_key", res.apiKey);
    $("apiKeyShow").value = res.apiKey;
    setFeedback($("keyMsg"), "Key baru aktif", "ok");
  } catch (e) {
    if (e.message !== "unauthorized") setFeedback($("keyMsg"), "Gagal: " + e.message, "err");
  }
}

async function loadOpenCode() {
  try {
    const st = await api("/api/opencode/status");
    $("ocCli").textContent = st.cli || "tidak ditemukan";
    $("ocVersion").textContent = st.version || "-";
    $("ocAuthFile").textContent = st.authFile || "tidak ditemukan";
    $("ocConfigKey").textContent = st.configKey || "-";
    $("ocLoginCmd").textContent = st.loginCmd || "-";
    const rows = (st.providers || []).map((p) =>
      p.id + " (" + (p.type || "?") + ") " + (p.hasKey ? p.mask : "no key"));
    $("ocProviders").textContent = rows.length ? rows.join("\n") : (st.authError || "Belum ada kredensial CLI.");
    if (!state.cfg || !state.cfg.opencodeKey) {
      $("ocKey").value = "";
    }
  } catch (e) {
    if (e.message !== "unauthorized") setFeedback($("ocMsg"), "Status OpenCode gagal: " + e.message, "err");
  }
}

async function saveOpenCodeKey() {
  const key = $("ocKey").value.trim();
  setFeedback($("ocMsg"), "Menyimpan...", "");
  try {
    const res = await api("/api/config", {
      method: "PUT",
      body: JSON.stringify(Object.assign({}, state.cfg || {}, { opencodeKey: key })),
    });
    fillConfig(res.config);
    setFeedback($("ocMsg"), "Key tersimpan", "ok");
    await loadOpenCode();
  } catch (e) {
    if (e.message !== "unauthorized") setFeedback($("ocMsg"), "Gagal: " + e.message, "err");
  }
}

async function importOpenCodeKey() {
  setFeedback($("ocMsg"), "Membaca auth.json...", "");
  try {
    const res = await api("/api/opencode/import", { method: "POST" });
    await loadConfig();
    await loadOpenCode();
    setFeedback($("ocMsg"), "Key diimpor dari " + res.provider + ": " + res.maskedKey, "ok");
  } catch (e) {
    if (e.message !== "unauthorized") setFeedback($("ocMsg"), "Gagal: " + e.message, "err");
  }
}

async function testOpenCodeKey() {
  setFeedback($("ocMsg"), "Menguji key...", "");
  try {
    const res = await api("/api/opencode/test", { method: "POST" });
    setFeedback($("ocMsg"), res.message + " (HTTP " + res.status + ")", res.ok ? "ok" : "err");
  } catch (e) {
    if (e.message !== "unauthorized") setFeedback($("ocMsg"), "Gagal: " + e.message, "err");
  }
}

async function boot() {
  if (!state.key) {
    showLogin();
    return;
  }
  showApp();
  hideGlobalError();
  setActiveNav((location.hash || "#overview").slice(1));
  try {
    await Promise.all([loadConfig(), loadKey(), loadLogs()]);
  } catch (e) {
    if (e.message === "unauthorized") return;
    showGlobalError("Gagal memuat data: " + e.message);
  }
  await loadOpenCode();
  await refreshStatus();
  startPolling();
}

function startPolling() {
  clearInterval(state.pollTimer);
  clearInterval(state.logTimer);
  state.pollTimer = setInterval(() => {
    if (!document.hidden && state.key) refreshStatus();
  }, 15000);
  state.logTimer = setInterval(() => {
    if (!document.hidden && state.key) loadLogs();
  }, 15000);
}

function stopPolling() {
  clearInterval(state.pollTimer);
  clearInterval(state.logTimer);
  state.pollTimer = null;
  state.logTimer = null;
}

$("loginForm").addEventListener("submit", (ev) => {
  ev.preventDefault();
  const key = $("loginKey").value.trim();
  if (!key) return;
  state.key = key;
  localStorage.setItem("panopencode_key", key);
  boot();
});

$("logoutBtn").addEventListener("click", () => {
  localStorage.removeItem("panopencode_key");
  state.key = "";
  stopPolling();
  showLogin();
});

$("retryBtn").addEventListener("click", () => { boot(); });

$("testEgressBtn").addEventListener("click", async () => {
  const btn = $("testEgressBtn");
  btn.disabled = true;
  btn.textContent = "Menguji...";
  try {
    const ip = await api("/api/egress/test", { method: "POST" });
    if (state.status) {
      state.status.ip = ip;
      renderStatus(state.status);
    }
  } catch (e) {
    if (e.message !== "unauthorized") showGlobalError("Tes egress gagal: " + e.message);
  } finally {
    btn.disabled = false;
    btn.textContent = "Tes egress";
  }
});

document.querySelectorAll('input[name="egressMode"]').forEach((el) => {
  el.addEventListener("change", updateFieldVisibility);
});

$("egressForm").addEventListener("submit", (ev) => {
  ev.preventDefault();
  saveConfig(buildConfigFromEgress(), $("egressMsg"));
});

$("settingsForm").addEventListener("submit", (ev) => {
  ev.preventDefault();
  saveConfig(buildConfigFromSettings(), $("settingsMsg"));
});

document.querySelectorAll(".warp-action").forEach((btn) => {
  btn.addEventListener("click", () => warpAction(btn.dataset.action));
});

$("warpRefreshBtn").addEventListener("click", async () => {
  try {
    const w = await api("/api/warp/status");
    renderWarp(w);
  } catch (e) {
    if (e.message !== "unauthorized") setFeedback($("warpMsg"), "Gagal: " + e.message, "err");
  }
});

$("torRefreshBtn").addEventListener("click", async () => {
  try {
    const t = await api("/api/tor/status");
    renderTor(t);
  } catch (e) {
    if (e.message !== "unauthorized") setFeedback($("torMsg"), "Gagal: " + e.message, "err");
  }
});

$("torRotateBtn").addEventListener("click", async () => {
  const btn = $("torRotateBtn");
  btn.disabled = true;
  setFeedback($("torMsg"), "Mengirim SIGNAL NEWNYM...", "");
  try {
    const res = await api("/api/tor/rotate", { method: "POST" });
    setFeedback($("torMsg"), res.message || (res.ok ? "Selesai" : "Gagal"), res.ok ? "ok" : "err");
    await refreshStatus();
  } catch (e) {
    if (e.message !== "unauthorized") setFeedback($("torMsg"), "Gagal: " + e.message, "err");
  } finally {
    btn.disabled = false;
  }
});

$("copyKeyBtn").addEventListener("click", () => copyText($("apiKeyShow").value, $("keyMsg")));
$("copyUrlBtn").addEventListener("click", () => {
  const u = $("publicUrlShow").value;
  copyText(u ? u + "/v1" : "", $("urlMsg"));
});

$("regenBtn").addEventListener("click", () => {
  $("confirmDialog").showModal();
});

$("confirmDialog").addEventListener("close", () => {
  if ($("confirmDialog").returnValue === "confirm") regenerateKey();
});

$("logsRefreshBtn").addEventListener("click", loadLogs);

$("ocRefreshBtn").addEventListener("click", loadOpenCode);
$("ocSaveBtn").addEventListener("click", saveOpenCodeKey);
$("ocImportBtn").addEventListener("click", importOpenCodeKey);
$("ocTestBtn").addEventListener("click", testOpenCodeKey);
$("ocCopyCmdBtn").addEventListener("click", () => copyText($("ocLoginCmd").textContent, $("ocMsg")));

document.querySelectorAll(".nav-link").forEach((a) => {
  a.addEventListener("click", () => {
    setActiveNav(a.dataset.section);
    const target = document.getElementById(a.dataset.section);
    if (target) target.scrollIntoView();
  });
});

boot();
