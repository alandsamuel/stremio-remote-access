import assert from "node:assert/strict";
import { describe, it } from "node:test";

import {
  buildDeviceList,
  countdownSeconds,
  formatLastSeen,
  formatPinCountdown,
  offerFingerprint,
  playerStatusMessage,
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
      "Stremio is closed. Start Stremio Remote again to open it.",
    );
    assert.equal(
      playerStatusMessage("restartNeeded", ""),
      "Stremio was opened without remote control. Exit it from its tray icon, then start Stremio Remote again, or restart it from the phone.",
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