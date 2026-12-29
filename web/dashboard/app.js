import {
  buildDeviceList,
  formatPinCountdown,
  offerFingerprint,
  playerActions,
  playerStatusMessage,
  portLinks,
  qrDataUrl,
} from "./logic.js";

const API_HEADER = { "X-Stremio-Remote": "1" };

const el = {
  playerStatus: document.getElementById("player-status"),
  btnOpen: document.getElementById("btn-open"),
  btnClose: document.getElementById("btn-close"),
  qrImage: document.getElementById("qr-image"),
  pinDisplay: document.getElementById("pin-display"),
  pinCountdown: document.getElementById("pin-countdown"),
  pairLink: document.getElementById("pair-link"),
  portPhone: document.getElementById("port-phone"),
  portDashboard: document.getElementById("port-dashboard"),
  portDebug: document.getElementById("port-debug"),
  devicesEmpty: document.getElementById("devices-empty"),
  deviceList: document.getElementById("device-list"),
  bannerError: document.getElementById("banner-error"),
  btnNewCode: document.getElementById("btn-new-code"),
};

let lastOfferFp = "";
let lastDeviceOrderKey = "";
let lastPortsKey = "";
let lastPlayerKey = "";
let currentStatus = null;
let pollTimer = null;
let countdownTimer = null;
let statusPollInFlight = false;
let statusApplyGeneration = 0;

function bumpStatusApplyGeneration() {
  statusApplyGeneration += 1;
}

function showError(message) {
  if (!message) {
    el.bannerError.hidden = true;
    el.bannerError.textContent = "";
    return;
  }
  el.bannerError.hidden = false;
  el.bannerError.textContent = message;
}

async function readApiError(res) {
  try {
    const body = await res.json();
    if (body && typeof body.error === "string") {
      return body.error;
    }
  } catch {
    /* ignore */
  }
  return res.statusText || `HTTP ${res.status}`;
}

function applyPlayer(status) {
  const key = `${status.player}\0${status.title ?? ""}`;
  if (key === lastPlayerKey) {
    return;
  }
  lastPlayerKey = key;
  el.playerStatus.textContent = playerStatusMessage(
    status.player,
    status.title ?? "",
  );
  const actions = playerActions(status.player);
  el.btnOpen.textContent = actions.openLabel;
  el.btnOpen.hidden = !actions.openLabel;
  el.btnClose.hidden = !actions.canClose;
}

/** Opens, restarts or closes Stremio. Opening takes a few seconds. */
async function controlStremio(path, body, question) {
  const { mayInterrupt } = playerActions(currentStatus?.player);
  if (mayInterrupt && !globalThis.confirm(question)) {
    return;
  }
  el.btnOpen.disabled = el.btnClose.disabled = true;
  bumpStatusApplyGeneration();
  el.playerStatus.textContent = path === "/api/close" ? "Closing Stremio…" : "Opening Stremio…";
  let problem = "";
  try {
    const res = await fetch(path, {
      method: "POST",
      headers: API_HEADER,
      body: body && JSON.stringify(body),
    });
    if (!res.ok) {
      problem = await readApiError(res);
    }
  } catch (err) {
    problem = err instanceof Error ? err.message : String(err);
  }
  bumpStatusApplyGeneration();
  lastPlayerKey = "";
  el.btnOpen.disabled = el.btnClose.disabled = false;
  await pollOnce({ priority: true });
  if (problem) {
    showError(problem);
  }
}

function applyPorts(status) {
  const links = portLinks(status);
  const key = JSON.stringify([status.phonePort, status.dashboardPort, status.debugPort, links]);
  if (key === lastPortsKey) {
    return;
  }
  lastPortsKey = key;
  showPort(el.portPhone, status.phonePort, links.phone);
  showPort(el.portDashboard, status.dashboardPort, links.dashboard);
  showPort(el.portDebug, status.debugPort, links.debug);
}

/** Without a link the number stays plain text. */
function showPort(anchor, port, link) {
  anchor.textContent = link || String(port);
  if (link) {
    anchor.href = link;
  } else {
    anchor.removeAttribute("href");
  }
}

function applyOffer(offer) {
  const fp = offerFingerprint(offer);
  if (fp !== lastOfferFp) {
    lastOfferFp = fp;
    el.pinDisplay.textContent = offer.pin ?? "";
    el.pairLink.textContent = offer.link ?? "";
    const url = qrDataUrl(
      typeof offer.qrPng === "string" ? offer.qrPng : "",
    );
    if (url) {
      el.qrImage.src = url;
    }
  }
  updatePinCountdown();
}

function updatePinCountdown() {
  if (!currentStatus?.offer?.expiresAt) {
    if (el.pinCountdown.textContent !== "") {
      el.pinCountdown.textContent = "";
    }
    return;
  }
  const text = `Expires in ${formatPinCountdown(
    currentStatus.offer.expiresAt,
    Date.now(),
  )}`;
  if (el.pinCountdown.textContent !== text) {
    el.pinCountdown.textContent = text;
  }
}

function syncDeviceRowElement(li, row) {
  let nameEl = li.querySelector(".device-name");
  let seenEl = li.querySelector(".device-seen");
  let networkEl = li.querySelector(".device-network");
  let btn = li.querySelector(".btn.revoke");

  if (!nameEl) {
    li.className = "device-item";
    li.dataset.deviceId = row.id;

    const meta = document.createElement("div");
    meta.className = "device-meta";

    nameEl = document.createElement("p");
    nameEl.className = "device-name";

    seenEl = document.createElement("p");
    seenEl.className = "device-seen";

    networkEl = document.createElement("p");
    networkEl.className = "device-network";

    meta.append(nameEl, networkEl, seenEl);

    btn = document.createElement("button");
    btn.type = "button";
    btn.className = "btn danger revoke";
    btn.textContent = "Revoke";

    li.appendChild(meta);
    li.appendChild(btn);

    btn.addEventListener("click", () => {
      const id = li.dataset.deviceId;
      const deviceName =
        li.querySelector(".device-name")?.textContent ?? "this device";
      const ok = globalThis.confirm(
        `Revoke access for "${deviceName}"? The phone will need to pair again.`,
      );
      if (ok) {
        revokeDevice(id);
      }
    });
  }

  if (li.dataset.deviceId !== row.id) {
    li.dataset.deviceId = row.id;
  }
  if (nameEl.textContent !== row.name) {
    nameEl.textContent = row.name;
  }
  if (networkEl.textContent !== row.networkLine) {
    networkEl.textContent = row.networkLine;
  }
  if (seenEl.textContent !== row.lastSeenLine) {
    seenEl.textContent = row.lastSeenLine;
  }
}

function applyDevices(devices) {
  const rows = buildDeviceList(devices, Date.now());

  if (rows.length === 0) {
    el.devicesEmpty.hidden = false;
    el.deviceList.hidden = true;
    el.deviceList.replaceChildren();
    lastDeviceOrderKey = "";
    return;
  }

  el.devicesEmpty.hidden = true;
  el.deviceList.hidden = false;

  const existing = new Map();
  for (const li of el.deviceList.children) {
    if (li.dataset.deviceId) {
      existing.set(li.dataset.deviceId, li);
    }
  }

  const ordered = rows.map((row) => {
    let li = existing.get(row.id);
    if (!li) {
      li = document.createElement("li");
    }
    syncDeviceRowElement(li, row);
    return li;
  });

  const orderKey = rows.map((r) => r.id).join("\0");
  if (orderKey !== lastDeviceOrderKey) {
    lastDeviceOrderKey = orderKey;
    el.deviceList.replaceChildren(...ordered);
  }
}

function applyStatus(status) {
  currentStatus = status;
  applyPlayer(status);
  applyPorts(status);
  applyOffer(status.offer);
  applyDevices(status.devices ?? []);
}

async function fetchStatus() {
  const res = await fetch("/api/status");
  if (!res.ok) {
    throw new Error(await readApiError(res));
  }
  return res.json();
}

async function pollOnce({ priority = false } = {}) {
  if (document.visibilityState !== "visible") {
    return;
  }
  if (statusPollInFlight && !priority) {
    return;
  }
  const gen = statusApplyGeneration;
  statusPollInFlight = true;
  try {
    const status = await fetchStatus();
    if (gen !== statusApplyGeneration) {
      return;
    }
    applyStatus(status);
    showError("");
  } catch (err) {
    if (gen !== statusApplyGeneration) {
      return;
    }
    showError(err instanceof Error ? err.message : String(err));
  } finally {
    statusPollInFlight = false;
  }
}

function startPolling() {
  stopPolling();
  if (document.visibilityState !== "visible") {
    return;
  }
  pollOnce();
  pollTimer = setInterval(pollOnce, 2000);
  countdownTimer = setInterval(updatePinCountdown, 1000);
}

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
  if (countdownTimer) {
    clearInterval(countdownTimer);
    countdownTimer = null;
  }
}

async function newOffer() {
  el.btnNewCode.disabled = true;
  try {
    const res = await fetch("/api/offer", {
      method: "POST",
      headers: API_HEADER,
    });
    if (!res.ok) {
      throw new Error(await readApiError(res));
    }
    const offer = await res.json();
    bumpStatusApplyGeneration();
    lastOfferFp = "";
    if (currentStatus) {
      applyStatus({ ...currentStatus, offer });
    } else {
      currentStatus = { offer, devices: [] };
      applyOffer(offer);
    }
    showError("");
  } catch (err) {
    showError(err instanceof Error ? err.message : String(err));
  } finally {
    el.btnNewCode.disabled = false;
  }
}

async function revokeDevice(id) {
  try {
    const res = await fetch(`/api/devices/${encodeURIComponent(id)}`, {
      method: "DELETE",
      headers: API_HEADER,
    });
    if (!res.ok && res.status !== 204) {
      throw new Error(await readApiError(res));
    }
    bumpStatusApplyGeneration();
    showError("");
    await pollOnce({ priority: true });
  } catch (err) {
    showError(err instanceof Error ? err.message : String(err));
  }
}

el.btnOpen.addEventListener("click", () => {
  const { restart } = playerActions(currentStatus?.player);
  controlStremio("/api/open", { restart }, "Restart Stremio? This stops anything playing.");
});

el.btnClose.addEventListener("click", () => {
  controlStremio("/api/close", null, "Close Stremio? This stops anything playing.");
});

el.btnNewCode.addEventListener("click", () => {
  newOffer();
});

document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "visible") {
    startPolling();
  } else {
    stopPolling();
  }
});

startPolling();