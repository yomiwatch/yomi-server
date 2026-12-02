import { describe, expect, it } from "vitest";
import type { KeyValueStore } from "@yomiwatch/sdk/storage";
import { guardTarget, noProfilePath } from "./router";

function memoryStore(): KeyValueStore {
  const data = new Map<string, string>();
  return { get: (k) => data.get(k) ?? null, set: (k, v) => void data.set(k, v), remove: (k) => void data.delete(k) };
}

describe("guardTarget", () => {
  it("sends a signed-out visitor to the sign-in page", () => {
    expect(guardTarget("signedOut", "/title/3", memoryStore())).toBe("/login");
    expect(guardTarget("signedOut", "/account", memoryStore())).toBe("/login");
    expect(guardTarget("signedOut", "/profiles", memoryStore())).toBe("/login");
  });

  it("always shows public pages", () => {
    const store = memoryStore();
    expect(guardTarget("signedOut", "/invite/abc", store)).toBeUndefined();
    expect(guardTarget("signedOut", "/password/abc", store)).toBeUndefined();
    expect(guardTarget("signedOut", "/login", store)).toBeUndefined();
    expect(guardTarget("ready", "/invite/abc", store)).toBeUndefined();
    expect(guardTarget("chooseProfile", "/password/abc", store)).toBeUndefined();
  });

  it("moves a signed-in user off the sign-in page", () => {
    expect(guardTarget("ready", "/login", memoryStore())).toBe("/");
    expect(guardTarget("chooseProfile", "/login", memoryStore())).toBe("/profiles");
    expect(guardTarget("pin", "/login", memoryStore())).toBe("/profiles");
  });

  it("sends a user without a profile to the profile page", () => {
    expect(guardTarget("chooseProfile", "/movies", memoryStore())).toBe("/profiles");
    expect(guardTarget("pin", "/", memoryStore())).toBe("/profiles");
    expect(guardTarget("chooseProfile", "/profiles", memoryStore())).toBeUndefined();
    expect(guardTarget("pin", "/profiles", memoryStore())).toBeUndefined();
  });

  it("lets a signed-in user without a profile into the account pages", () => {
    expect(guardTarget("pin", "/account/password", memoryStore())).toBeUndefined();
    expect(guardTarget("chooseProfile", "/account", memoryStore())).toBeUndefined();
  });

  it("shows every page when ready", () => {
    expect(guardTarget("ready", "/title/3", memoryStore())).toBeUndefined();
    expect(guardTarget("ready", "/search?q=a", memoryStore())).toBeUndefined();
  });

  it("leaves the page alone while loading or failed", () => {
    expect(guardTarget("loading", "/title/3", memoryStore())).toBeUndefined();
    expect(guardTarget("error", "/title/3", memoryStore())).toBeUndefined();
  });

  it("returns the remembered page once after sign-in", () => {
    const store = memoryStore();
    expect(guardTarget("signedOut", "/title/3", store)).toBe("/login");
    expect(store.get("afterLogin")).toBe("/title/3");
    expect(guardTarget("ready", "/login", store)).toBe("/title/3");
    expect(guardTarget("ready", "/login", store)).toBe("/");
  });

  it("keeps the remembered page through choosing a profile", () => {
    const store = memoryStore();
    expect(guardTarget("signedOut", "/title/3", store)).toBe("/login");
    expect(guardTarget("chooseProfile", "/login", store)).toBe("/profiles");
    expect(guardTarget("chooseProfile", "/profiles", store)).toBeUndefined();
    expect(guardTarget("pin", "/profiles", store)).toBeUndefined();
    expect(store.get("afterLogin")).toBe("/title/3");
    expect(guardTarget("ready", "/profiles", store)).toBe("/title/3");
    expect(guardTarget("ready", "/profiles", store)).toBe("/");
  });

  it("returns a deep link in a fresh tab after choosing a profile", () => {
    const store = memoryStore();
    expect(guardTarget("chooseProfile", "/title/3", store)).toBe("/profiles");
    expect(guardTarget("chooseProfile", "/profiles", store)).toBeUndefined();
    expect(guardTarget("ready", "/profiles", store)).toBe("/title/3");
    expect(store.get("afterLogin")).toBeNull();
  });

  it("does not overwrite a remembered page on the way to the profiles", () => {
    const store = memoryStore();
    guardTarget("signedOut", "/title/3", store);
    expect(guardTarget("chooseProfile", "/", store)).toBe("/profiles");
    expect(guardTarget("ready", "/profiles", store)).toBe("/title/3");
  });

  it("remembers the query string", () => {
    const store = memoryStore();
    guardTarget("signedOut", "/search?q=a%20b", store);
    expect(guardTarget("ready", "/login", store)).toBe("/search?q=a%20b");
  });

  it("uses the tab's sessionStorage by default", () => {
    sessionStorage.clear();
    expect(guardTarget("signedOut", "/movies")).toBe("/login");
    expect(sessionStorage.getItem("yomi.afterLogin")).toBe("/movies");
    expect(guardTarget("ready", "/login")).toBe("/movies");
    expect(sessionStorage.getItem("yomi.afterLogin")).toBeNull();
  });

  it("after sign-in a remembered /pair comes back without a profile", () => {
    const store = memoryStore();
    store.set("afterLogin", "/pair?code=K7MQ2F");
    expect(guardTarget("chooseProfile", "/login", store)).toBe("/pair?code=K7MQ2F");
    expect(store.get("afterLogin")).toBeNull();
  });

  it("after sign-in a remembered account page comes back without a profile", () => {
    const store = memoryStore();
    store.set("afterLogin", "/account/devices");
    expect(guardTarget("pin", "/login", store)).toBe("/account/devices");
  });

  it("a remembered page that needs a profile still waits for one", () => {
    const store = memoryStore();
    store.set("afterLogin", "/title/3");
    expect(guardTarget("chooseProfile", "/login", store)).toBe("/profiles");
    expect(store.get("afterLogin")).toBe("/title/3");
  });

  it("/pair needs sign-in", () => {
    const store = memoryStore();
    expect(guardTarget("signedOut", "/pair?code=K7MQ2F", store)).toBe("/login");
    expect(store.get("afterLogin")).toBe("/pair?code=K7MQ2F");
  });

  it("/pair needs no profile", () => {
    expect(guardTarget("pin", "/pair?code=X", memoryStore())).toBeUndefined();
    expect(guardTarget("chooseProfile", "/pair", memoryStore())).toBeUndefined();
  });

  it("noProfilePath covers the account pages and /pair only", () => {
    expect(noProfilePath("/account")).toBe(true);
    expect(noProfilePath("/account/devices")).toBe(true);
    expect(noProfilePath("/pair")).toBe(true);
    expect(noProfilePath("/pair/x")).toBe(false);
    expect(noProfilePath("/accounts")).toBe(false);
    expect(noProfilePath("/")).toBe(false);
  });
});
