import { describe, expect, it } from "vitest";
import type { KeyValueStore } from "@yomiwatch/sdk/storage";
import { dismissInstallHint, installHint, isIos, readInstallState, type InstallEnv } from "./install";

const DAY = 24 * 60 * 60 * 1000;
const now = 1_800_000_000_000;
const iphone: InstallEnv = { phone: true, standalone: false, ios: true, canPrompt: false, now, hiddenUntil: null, done: false };

function memoryStore(): KeyValueStore {
  const data = new Map<string, string>();
  return { get: (k) => data.get(k) ?? null, set: (k, v) => void data.set(k, v), remove: (k) => void data.delete(k) };
}

describe("installHint", () => {
  it("is null on desktop", () => {
    expect(installHint({ ...iphone, phone: false })).toBeNull();
  });
  it("is null when already installed", () => {
    expect(installHint({ ...iphone, standalone: true })).toBeNull();
  });
  it("is ios on iPhone Safari", () => {
    expect(installHint(iphone)).toBe("ios");
  });
  it("is android when the install prompt is available", () => {
    expect(installHint({ ...iphone, ios: false, canPrompt: true })).toBe("android");
  });
  it("is null on Android without the prompt", () => {
    expect(installHint({ ...iphone, ios: false, canPrompt: false })).toBeNull();
  });
  it('is null within 30 days after "Not now" and ios again after', () => {
    const store = memoryStore();
    dismissInstallHint("later", store, now);
    const state = readInstallState(store);
    expect(installHint({ ...iphone, ...state, now: now + 29 * DAY })).toBeNull();
    expect(installHint({ ...iphone, ...state, now: now + 30 * DAY + 1 })).toBe("ios");
  });
  it('is null for good after "Got it"', () => {
    const store = memoryStore();
    dismissInstallHint("done", store, now);
    expect(installHint({ ...iphone, ...readInstallState(store), now: now + 400 * DAY })).toBeNull();
  });
});

describe("readInstallState", () => {
  it("is empty on a fresh device and ignores a corrupt value", () => {
    const store = memoryStore();
    expect(readInstallState(store)).toEqual({ hiddenUntil: null, done: false });
    store.set("installHintUntil", "soon");
    expect(readInstallState(store).hiddenUntil).toBeNull();
  });
});

describe("isIos", () => {
  it("recognises iPhone, iPad and a touch Mac", () => {
    expect(isIos("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)", 5)).toBe(true);
    expect(isIos("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", 5)).toBe(true);
    expect(isIos("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", 0)).toBe(false);
    expect(isIos("Mozilla/5.0 (Linux; Android 14; Pixel 8)", 5)).toBe(false);
  });
});
