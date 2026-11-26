import { describe, expect, it } from "vitest";
import type { KeyValueStore } from "@core/storage";
import { guardTarget, noProfilePath } from "./router";

function memoryStore(): KeyValueStore {
  const data = new Map<string, string>();
  return { get: (k) => data.get(k) ?? null, set: (k, v) => void data.set(k, v), remove: (k) => void data.delete(k) };
}

describe("guardTarget", () => {
  it("sends a signed-out visitor to the sign-in page", () => {
    expect(guardTarget("signedOut", "/titel/3", memoryStore())).toBe("/inloggen");
    expect(guardTarget("signedOut", "/account", memoryStore())).toBe("/inloggen");
    expect(guardTarget("signedOut", "/profielen", memoryStore())).toBe("/inloggen");
  });

  it("always shows public pages", () => {
    const store = memoryStore();
    expect(guardTarget("signedOut", "/uitnodiging/abc", store)).toBeUndefined();
    expect(guardTarget("signedOut", "/wachtwoord/abc", store)).toBeUndefined();
    expect(guardTarget("signedOut", "/inloggen", store)).toBeUndefined();
    expect(guardTarget("ready", "/uitnodiging/abc", store)).toBeUndefined();
    expect(guardTarget("chooseProfile", "/wachtwoord/abc", store)).toBeUndefined();
  });

  it("moves a signed-in user off the sign-in page", () => {
    expect(guardTarget("ready", "/inloggen", memoryStore())).toBe("/");
    expect(guardTarget("chooseProfile", "/inloggen", memoryStore())).toBe("/profielen");
    expect(guardTarget("pin", "/inloggen", memoryStore())).toBe("/profielen");
  });

  it("sends a user without a profile to the profile page", () => {
    expect(guardTarget("chooseProfile", "/films", memoryStore())).toBe("/profielen");
    expect(guardTarget("pin", "/", memoryStore())).toBe("/profielen");
    expect(guardTarget("chooseProfile", "/profielen", memoryStore())).toBeUndefined();
    expect(guardTarget("pin", "/profielen", memoryStore())).toBeUndefined();
  });

  it("lets a signed-in user without a profile into the account pages", () => {
    expect(guardTarget("pin", "/account/wachtwoord", memoryStore())).toBeUndefined();
    expect(guardTarget("chooseProfile", "/account", memoryStore())).toBeUndefined();
  });

  it("shows every page when ready", () => {
    expect(guardTarget("ready", "/titel/3", memoryStore())).toBeUndefined();
    expect(guardTarget("ready", "/zoeken?q=a", memoryStore())).toBeUndefined();
  });

  it("leaves the page alone while loading or failed", () => {
    expect(guardTarget("loading", "/titel/3", memoryStore())).toBeUndefined();
    expect(guardTarget("error", "/titel/3", memoryStore())).toBeUndefined();
  });

  it("returns the remembered page once after sign-in", () => {
    const store = memoryStore();
    expect(guardTarget("signedOut", "/titel/3", store)).toBe("/inloggen");
    expect(store.get("afterLogin")).toBe("/titel/3");
    expect(guardTarget("ready", "/inloggen", store)).toBe("/titel/3");
    expect(guardTarget("ready", "/inloggen", store)).toBe("/");
  });

  it("keeps the remembered page through choosing a profile", () => {
    const store = memoryStore();
    expect(guardTarget("signedOut", "/titel/3", store)).toBe("/inloggen");
    expect(guardTarget("chooseProfile", "/inloggen", store)).toBe("/profielen");
    expect(guardTarget("chooseProfile", "/profielen", store)).toBeUndefined();
    expect(guardTarget("pin", "/profielen", store)).toBeUndefined();
    expect(store.get("afterLogin")).toBe("/titel/3");
    expect(guardTarget("ready", "/profielen", store)).toBe("/titel/3");
    expect(guardTarget("ready", "/profielen", store)).toBe("/");
  });

  it("returns a deep link in a fresh tab after choosing a profile", () => {
    const store = memoryStore();
    expect(guardTarget("chooseProfile", "/titel/3", store)).toBe("/profielen");
    expect(guardTarget("chooseProfile", "/profielen", store)).toBeUndefined();
    expect(guardTarget("ready", "/profielen", store)).toBe("/titel/3");
    expect(store.get("afterLogin")).toBeNull();
  });

  it("does not overwrite a remembered page on the way to the profiles", () => {
    const store = memoryStore();
    guardTarget("signedOut", "/titel/3", store);
    expect(guardTarget("chooseProfile", "/", store)).toBe("/profielen");
    expect(guardTarget("ready", "/profielen", store)).toBe("/titel/3");
  });

  it("remembers the query string", () => {
    const store = memoryStore();
    guardTarget("signedOut", "/zoeken?q=a%20b", store);
    expect(guardTarget("ready", "/inloggen", store)).toBe("/zoeken?q=a%20b");
  });

  it("uses the tab's sessionStorage by default", () => {
    sessionStorage.clear();
    expect(guardTarget("signedOut", "/films")).toBe("/inloggen");
    expect(sessionStorage.getItem("yomi.afterLogin")).toBe("/films");
    expect(guardTarget("ready", "/inloggen")).toBe("/films");
    expect(sessionStorage.getItem("yomi.afterLogin")).toBeNull();
  });

  it("after sign-in a remembered /koppelen comes back without a profile", () => {
    const store = memoryStore();
    store.set("afterLogin", "/koppelen?code=K7MQ2F");
    expect(guardTarget("chooseProfile", "/inloggen", store)).toBe("/koppelen?code=K7MQ2F");
    expect(store.get("afterLogin")).toBeNull();
  });

  it("after sign-in a remembered account page comes back without a profile", () => {
    const store = memoryStore();
    store.set("afterLogin", "/account/apparaten");
    expect(guardTarget("pin", "/inloggen", store)).toBe("/account/apparaten");
  });

  it("a remembered page that needs a profile still waits for one", () => {
    const store = memoryStore();
    store.set("afterLogin", "/titel/3");
    expect(guardTarget("chooseProfile", "/inloggen", store)).toBe("/profielen");
    expect(store.get("afterLogin")).toBe("/titel/3");
  });

  it("/koppelen needs sign-in", () => {
    const store = memoryStore();
    expect(guardTarget("signedOut", "/koppelen?code=K7MQ2F", store)).toBe("/inloggen");
    expect(store.get("afterLogin")).toBe("/koppelen?code=K7MQ2F");
  });

  it("/koppelen needs no profile", () => {
    expect(guardTarget("pin", "/koppelen?code=X", memoryStore())).toBeUndefined();
    expect(guardTarget("chooseProfile", "/koppelen", memoryStore())).toBeUndefined();
  });

  it("noProfilePath covers the account pages and /koppelen only", () => {
    expect(noProfilePath("/account")).toBe(true);
    expect(noProfilePath("/account/apparaten")).toBe(true);
    expect(noProfilePath("/koppelen")).toBe(true);
    expect(noProfilePath("/koppelen/x")).toBe(false);
    expect(noProfilePath("/accounts")).toBe(false);
    expect(noProfilePath("/")).toBe(false);
  });
});
