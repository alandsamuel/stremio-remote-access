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
      return "Stremio is closed. Start Stremio Remote again to open it.";
    case "restartNeeded":
      return "Stremio was opened without remote control. Exit it from its tray icon, then start Stremio Remote again, or restart it from the phone.";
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
 * Display rows for the device list (order: most recently seen first).
 * @param {Array<{ id: string, name: string, lastSeen: string }>} devices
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