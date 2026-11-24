import { createRoot } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Status } from "./api/types";
import { serverNow } from "./clock";
import { busyIntervalMs, ensureStatus, idleIntervalMs, latestStatus, refreshStatus, resetStatus, statusError, useStatus } from "./status";

const idle = { version: "1", scans: [], enrichment: { running: false, done: 0, total: 0 } };
const scanning = { ...idle, scans: [{ libraryId: 1, phase: "probing", done: 1, total: 2 }] };

let reply: unknown;
let polls: number;
let visibility: DocumentVisibilityState;
const roots: (() => void)[] = [];

function subscribe() {
  let status!: () => Status | undefined;
  createRoot((dispose) => {
    status = useStatus();
    roots.push(dispose);
  });
  return status;
}

function setVisibility(v: DocumentVisibilityState) {
  visibility = v;
  document.dispatchEvent(new Event("visibilitychange"));
}

// Lets pending fetches settle without moving the clock.
const flush = () => vi.advanceTimersByTimeAsync(0);

beforeEach(() => {
  vi.useFakeTimers();
  reply = idle;
  polls = 0;
  visibility = "visible";
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => visibility });
  vi.stubGlobal("fetch", async () => {
    polls++;
    return new Response(JSON.stringify(reply), { status: 200 });
  });
});

afterEach(() => {
  roots.splice(0).forEach((d) => d());
  resetStatus();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("useStatus", () => {
  it("shares one poller between subscribers and polls every 15 s when idle", async () => {
    const a = subscribe();
    const b = subscribe();
    await flush();
    expect(polls).toBe(1);
    expect(a()).toEqual(idle);
    expect(b()).toBe(a());
    await vi.advanceTimersByTimeAsync(idleIntervalMs - 1);
    expect(polls).toBe(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(polls).toBe(2);
  });

  it("polls every 2 s while a scan runs and slows down after it", async () => {
    reply = scanning;
    subscribe();
    await flush();
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls).toBe(2);
    reply = idle;
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls).toBe(3);
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls).toBe(3);
    await vi.advanceTimersByTimeAsync(idleIntervalMs - busyIntervalMs);
    expect(polls).toBe(4);
  });

  it("polls every 2 s while the age ratings are fetched again", async () => {
    reply = { ...idle, ratingRefetch: { running: true, done: 1, total: 4 } };
    subscribe();
    await flush();
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls).toBe(2);
    reply = { ...idle, ratingRefetch: { running: false, done: 4, total: 4 } };
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls).toBe(3);
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls).toBe(3);
  });

  it("polls every 2 s while titles and descriptions are fetched again", async () => {
    reply = { ...idle, metadataRefetch: { running: true, done: 1, total: 4 } };
    subscribe();
    await flush();
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls).toBe(2);
    reply = { ...idle, metadataRefetch: { running: false, done: 4, total: 4 } };
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls).toBe(3);
    await vi.advanceTimersByTimeAsync(busyIntervalMs);
    expect(polls).toBe(3);
  });

  it("pauses while the tab is hidden and polls on return", async () => {
    subscribe();
    await flush();
    setVisibility("hidden");
    await vi.advanceTimersByTimeAsync(idleIntervalMs * 3);
    expect(polls).toBe(1);
    setVisibility("visible");
    await flush();
    expect(polls).toBe(2);
  });

  it("stops when the last subscriber is gone", async () => {
    subscribe();
    subscribe();
    await flush();
    roots.splice(0, 1)[0]();
    await vi.advanceTimersByTimeAsync(idleIntervalMs);
    expect(polls).toBe(2);
    roots.splice(0, 1)[0]();
    await vi.advanceTimersByTimeAsync(idleIntervalMs * 3);
    expect(polls).toBe(2);
  });

  it("reports a failed poll until the next one succeeds", async () => {
    vi.stubGlobal("fetch", async () => {
      polls++;
      if (polls === 1) throw new TypeError("offline");
      return new Response(JSON.stringify(reply), { status: 200 });
    });
    const s = subscribe();
    await flush();
    expect(s()).toBeUndefined();
    expect(statusError()?.code).toBe("network_error");
    await vi.advanceTimersByTimeAsync(idleIntervalMs);
    expect(s()).toEqual(idle);
    expect(statusError()).toBeUndefined();
  });

  it("forgets the status on reset (sign-out)", async () => {
    const s = subscribe();
    await flush();
    expect(s()).toBeDefined();
    resetStatus();
    expect(s()).toBeUndefined();
  });

  it("discards a poll that answers after sign-out", async () => {
    let answer!: (r: Response) => void;
    vi.stubGlobal("fetch", () => {
      polls++;
      return new Promise<Response>((r) => (answer = r));
    });
    const s = subscribe();
    await flush();
    expect(polls).toBe(1);
    resetStatus();
    answer(new Response(JSON.stringify(idle), { status: 200 }));
    await flush();
    expect(s()).toBeUndefined();
    expect(statusError()).toBeUndefined();
  });

  it("discards a failed poll that answers after sign-out", async () => {
    let fail!: (e: Error) => void;
    vi.stubGlobal("fetch", () => {
      polls++;
      return new Promise<Response>((_, reject) => (fail = reject));
    });
    subscribe();
    await flush();
    resetStatus();
    fail(new TypeError("offline"));
    await flush();
    expect(statusError()).toBeUndefined();
  });

  it("joins a request that is on its way instead of asking twice", async () => {
    void ensureStatus();
    subscribe();
    await flush();
    expect(polls).toBe(1);
    expect(latestStatus()).toEqual(idle);
    // …and goes on polling on the usual schedule.
    await vi.advanceTimersByTimeAsync(idleIntervalMs);
    expect(polls).toBe(2);
  });

  it("refreshStatus asks again after a request on its way (that may predate a change)", async () => {
    subscribe();
    void refreshStatus();
    await flush();
    expect(polls).toBe(2);
  });

  it("ensureStatus asks once without a subscriber, and not at all once a status is known", async () => {
    await ensureStatus();
    expect(polls).toBe(1);
    await ensureStatus();
    expect(polls).toBe(1);
    await vi.advanceTimersByTimeAsync(idleIntervalMs);
    expect(polls).toBe(1);
  });

  it("does not join a request from before a sign-out", async () => {
    let answer!: (r: Response) => void;
    vi.stubGlobal("fetch", () => {
      polls++;
      return new Promise<Response>((r) => (answer = r));
    });
    subscribe();
    await flush();
    resetStatus();
    void ensureStatus();
    await flush();
    expect(polls).toBe(2);
    answer(new Response(JSON.stringify(idle), { status: 200 }));
    await flush();
    expect(latestStatus()).toEqual(idle);
  });

  it("goes on polling after a reset while a screen still uses the status", async () => {
    let answer!: (r: Response) => void;
    vi.stubGlobal("fetch", () => {
      polls++;
      return new Promise<Response>((r) => (answer = r));
    });
    subscribe();
    await flush();
    resetStatus();
    answer(new Response(JSON.stringify(idle), { status: 200 }));
    await flush();
    expect(polls).toBe(1);
    await vi.advanceTimersByTimeAsync(idleIntervalMs);
    expect(polls).toBe(2);
  });

  it("takes the server's clock from now", async () => {
    vi.setSystemTime(Date.parse("2026-11-24T12:00:00Z"));
    reply = { ...idle, now: "2026-11-24T11:00:00Z" };
    subscribe();
    await flush();
    expect(serverNow()).toBe(Date.parse("2026-11-24T11:00:00Z"));
  });
});
