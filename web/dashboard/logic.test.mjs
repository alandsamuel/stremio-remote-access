import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  buildDeviceList,
  countdownSeconds,
  formatLastSeen,
  formatPinCountdown,
  networkLine,
  offerFingerprint,
  playerActions,
  playerStatusMessage,
  portLinks,
} from "./logic.js";

const T0 = Date.parse("2026-01-01T12:00:00.000Z");

describe("countdown", () => {
  it("counts down to expiry", () => {
    const exp = "2026-01-01T12:05:30.000Z";
    assert.equal(countdownSeconds(exp, T0), 330);
    assert.equal(formatPinCountdown(exp, T0), "5:30");
  });

  it("shows Expired at or past expiry", () => {
    const exp = "2026-01-01T12:00:00.000Z";
    assert.equal(countdownSeconds(exp, T0), 0);
    assert.equal(formatPinCountdown(exp, T0), "Expired");
    assert.equal(
      formatPinCountdown(exp, T0 + 1000),
      "Expired",
    );
  });

  it("pads seconds under ten", () => {
    const exp = "2026-01-01T12:00:09.000Z";
    assert.equal(formatPinCountdown(exp, T0), "0:09");
  });
});

describe("formatLastSeen", () => {
  it("just now for recent activity", () => {
    assert.equal(
      formatLastSeen("2026-01-01T11:59:30.000Z", T0),
      "Just now",
    );
  });

  it("minutes ago", () => {
    assert.equal(
      formatLastSeen("2026-01-01T11:58:00.000Z", T0),
      "2 minutes ago",
    );
    assert.equal(
      formatLastSeen("2026-01-01T11:59:00.000Z", T0),
      "1 minute ago",
    );
  });

  it("hours and days ago", () => {
    assert.equal(
      formatLastSeen("2026-01-01T10:00:00.000Z", T0),
      "2 hours ago",
    );
    assert.equal(
      formatLastSeen("2025-12-31T12:00:00.000Z", T0),
      "1 day ago",
    );
  });
});

describe("playerStatusMessage", () => {
  it("maps fixed statuses", () => {
    assert.equal(
      playerStatusMessage("offline", ""),
      "Stremio is closed.",
    );
    assert.equal(
      playerStatusMessage("restartNeeded", ""),
      "Stremio was opened from its own icon, so it cannot be controlled. Restart it here to fix that.",
    );
    assert.equal(playerStatusMessage("idle", "Show"), "Idle");
  });

  it("includes title when playing or paused", () => {
    assert.equal(
      playerStatusMessage("playing", "My Show S01E02"),
      "Playing: My Show S01E02",
    );
    assert.equal(
      playerStatusMessage("paused", "My Show S01E02"),
      "Paused: My Show S01E02",
    );
    assert.equal(playerStatusMessage("playing", ""), "Playing");
  });
});

describe("playerActions", () => {
  it("offers what fits the status", () => {
    assert.deepEqual(playerActions("offline"), { openLabel: "Open Stremio", restart: false, canClose: false, mayInterrupt: false });
    assert.deepEqual(playerActions("restartNeeded"), { openLabel: "Restart Stremio", restart: true, canClose: true, mayInterrupt: true });
    assert.deepEqual(playerActions("idle"), { openLabel: "", restart: false, canClose: true, mayInterrupt: false });
    assert.equal(playerActions("playing").mayInterrupt, true);
  });
});

describe("device list", () => {
  it("empty when no devices", () => {
    assert.deepEqual(buildDeviceList([], T0), []);
    assert.deepEqual(buildDeviceList(undefined, T0), []);
  });

  it("many entries with last-seen text, sorted by recency", () => {
    const devices = [
      {
        id: "a",
        name: "Old Phone",
        lastSeen: "2026-01-01T10:00:00.000Z",
      },
      {
        id: "b",
        name: "New Phone",
        lastSeen: "2026-01-01T11:55:00.000Z",
      },
    ];
    const rows = buildDeviceList(devices, T0);
    assert.equal(rows.length, 2);
    assert.equal(rows[0].id, "b");
    assert.equal(rows[0].name, "New Phone");
    assert.equal(rows[0].lastSeenText, "5 minutes ago");
    assert.equal(rows[0].lastSeenLine, "Last seen 5 minutes ago");
    assert.equal(rows[1].id, "a");
    assert.equal(rows[1].lastSeenText, "2 hours ago");
    assert.equal(rows[1].lastSeenLine, "Last seen 2 hours ago");
  });
});

describe("networkLine", () => {
  it("names the network and shows the MAC only when known", () => {
    assert.equal(networkLine("192.168.1.5", "aa:bb:cc:00:01:05"), "192.168.1.5 · Local network · MAC aa:bb:cc:00:01:05");
    assert.equal(networkLine("100.64.0.2", ""), "100.64.0.2 · Tailscale");
    assert.equal(networkLine("100.128.0.2", ""), "100.128.0.2 · Local network");
    assert.equal(networkLine("127.0.0.1", ""), "127.0.0.1 · This PC");
    assert.match(networkLine("", ""), /next connection/);
  });
});

describe("portLinks", () => {
  const status = { player: "idle", dashboardPort: 8091, debugPort: 9222, offer: { link: "http://192.168.1.2:8090/#pair=sec" } };

  it("links every port and leaves out the pairing code", () => {
    assert.deepEqual(portLinks(status), {
      phone: "http://192.168.1.2:8090/",
      dashboard: "http://127.0.0.1:8091/",
      debug: "http://127.0.0.1:9222/json",
    });
  });

  it("has no Stremio link while its port is closed", () => {
    assert.equal(portLinks({ ...status, player: "offline" }).debug, "");
    assert.equal(portLinks({ ...status, player: "restartNeeded" }).debug, "");
  });
});

describe("offerFingerprint", () => {
  it("tracks pin, link, qr, expiry", () => {
    const a = offerFingerprint({
      pin: "123456",
      link: "http://x/#pair=sec",
      qrPng: "abc",
      expiresAt: "2026-01-01T12:05:00Z",
    });
    const b = offerFingerprint({
      pin: "123456",
      link: "http://x/#pair=sec",
      qrPng: "abc",
      expiresAt: "2026-01-01T12:05:00Z",
    });
    assert.equal(a, b);
    assert.notEqual(
      a,
      offerFingerprint({
        pin: "999999",
        link: "http://x/#pair=sec",
        qrPng: "abc",
        expiresAt: "2026-01-01T12:05:00Z",
      }),
    );
  });
});