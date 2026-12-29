/**
 * Pure helpers for the PC dashboard (no DOM).
 */

const MS_PER_MIN = 60_000;
const MS_PER_HOUR = 3_600_000;
const MS_PER_DAY = 86_400_000;

/**
 * Whole seconds until expiresAt (ISO string), floored; 0 if already expired.
 * @param {string} expiresAtIso
 * @param {number} nowMs
 */
export function countdownSeconds(expiresAtIso, nowMs) {
  const end = Date.parse(expiresAtIso);
  if (Number.isNaN(end)) {
    return 0;
  }
  const sec = Math.floor((end - nowMs) / 1000);
  return sec > 0 ? sec : 0;
}

/**
 * PIN expiry label, e.g. "4:05" or "Expired".
 * @param {string} expiresAtIso
 * @param {number} nowMs
 */
export function formatPinCountdown(expiresAtIso, nowMs) {
  const sec = countdownSeconds(expiresAtIso, nowMs);
  if (sec <= 0) {
    return "Expired";
  }
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  return `${m}:${String(s).padStart(2, "0")}`;
}

/**
 * Relative last-seen text for a paired phone.
 * @param {string} lastSeenIso
 * @param {number} nowMs
 */
export function formatLastSeen(lastSeenIso, nowMs) {
  const then = Date.parse(lastSeenIso);
  if (Number.isNaN(then)) {
    return "Unknown";
  }
  const diff = nowMs - then;
  if (diff < 0) {
    return "Just now";
  }
  if (diff < 45_000) {
    return "Just now";
  }
  if (diff < MS_PER_MIN) {
    return "Less than a minute ago";
  }
  const mins = Math.floor(diff / MS_PER_MIN);
  if (mins < 60) {
    return mins === 1 ? "1 minute ago" : `${mins} minutes ago`;
  }
  const hours = Math.floor(diff / MS_PER_HOUR);
  if (hours < 24) {
    return hours === 1 ? "1 hour ago" : `${hours} hours ago`;
  }
  const days = Math.floor(diff / MS_PER_DAY);
  if (days < 14) {
    return days === 1 ? "1 day ago" : `${days} days ago`;
  }
  return new Date(then).toLocaleDateString();
}

/**
 * Plain-language player status for the dashboard.
 * @param {string} player
 * @param {string} title
 */
export function playerStatusMessage(player, title) {
  const t = typeof title === "string" ? title.trim() : "";
  switch (player) {
    case "offline":
      return "Stremio is closed.";
    case "restartNeeded":
      return "Stremio was opened from its own icon, so it cannot be controlled. Restart it here to fix that.";
    case "idle":
      return "Idle";
    case "playing":
      return t ? `Playing: ${t}` : "Playing";
    case "paused":
      return t ? `Paused: ${t}` : "Paused";
    default:
      return player ? String(player) : "Unknown";
  }
}

/**
 * What the buttons under the player status do. An empty label hides the open button.
 * @param {string} player
 */
export function playerActions(player) {
  return {
    openLabel: { offline: "Open Stremio", restartNeeded: "Restart Stremio" }[player] ?? "",
    restart: player === "restartNeeded",
    canClose: player !== "offline",
    // Without remote control there is no way to know whether something plays.
    mayInterrupt: player === "playing" || player === "paused" || player === "restartNeeded",
  };
}

/**
 * Snapshot fields used to avoid redrawing the QR block.
 * @param {{ pin?: string, link?: string, qrPng?: string, expiresAt?: string } | null | undefined} offer
 */
export function offerFingerprint(offer) {
  if (!offer || typeof offer !== "object") {
    return "";
  }
  const qr =
    typeof offer.qrPng === "string"
      ? offer.qrPng
      : offer.qrPng instanceof Uint8Array
        ? ""
        : "";
  return JSON.stringify({
    pin: offer.pin ?? "",
    link: offer.link ?? "",
    qrPng: qr,
    expiresAt: offer.expiresAt ?? "",
  });
}

/**
 * Address, connection type and hardware address of a device, as far as they are known.
 * @param {string} [ip]
 * @param {string} [mac]
 */
export function networkLine(ip, mac) {
  if (!ip) {
    return "Address known after the next connection";
  }
  const [a, b] = ip.split(".").map(Number);
  let network = "Local network";
  if (a === 127) {
    network = "This PC";
  } else if (a === 100 && b >= 64 && b < 128) {
    network = "Tailscale";
  }
  return [ip, network, mac && `MAC ${mac}`].filter(Boolean).join(" · ");
}

/**
 * Addresses behind the port numbers. The Stremio one only answers while Stremio is controllable.
 * @param {{ player: string, dashboardPort: number, debugPort: number, offer?: { link?: string } }} status
 */
export function portLinks(status) {
  const controllable = !["offline", "restartNeeded"].includes(status.player);
  return {
    // Without the "#pair=" part: that code works once and belongs to a new phone.
    phone: (status.offer?.link ?? "").split("#")[0],
    dashboard: `http://127.0.0.1:${status.dashboardPort}/`,
    debug: controllable ? `http://127.0.0.1:${status.debugPort}/json` : "",
  };
}

/**
 * Display rows for the device list (order: most recently seen first).
 * @param {Array<{ id: string, name: string, lastSeen: string, ip?: string, mac?: string }>} devices
 * @param {number} nowMs
 */
export function buildDeviceList(devices, nowMs) {
  if (!Array.isArray(devices) || devices.length === 0) {
    return [];
  }
  const rows = devices.map((d) => ({
    id: d.id,
    name: d.name,
    lastSeenIso: d.lastSeen,
    lastSeenText: formatLastSeen(d.lastSeen, nowMs),
    networkLine: networkLine(d.ip, d.mac),
    lastSeenLine: `Last seen ${formatLastSeen(d.lastSeen, nowMs)}`,
  }));
  rows.sort((a, b) => {
    const ta = Date.parse(a.lastSeenIso);
    const tb = Date.parse(b.lastSeenIso);
    return (Number.isNaN(tb) ? 0 : tb) - (Number.isNaN(ta) ? 0 : ta);
  });
  return rows;
}

/**
 * Data URL for the QR PNG (API sends base64 in JSON).
 * @param {string} qrPngBase64
 */
export function qrDataUrl(qrPngBase64) {
  if (typeof qrPngBase64 !== "string" || !qrPngBase64) {
    return "";
  }
  return `data:image/png;base64,${qrPngBase64}`;
}