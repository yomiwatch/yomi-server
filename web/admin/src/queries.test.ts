import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "./api/client";
import { cachedQuery, fetchQuery, forgetQueries, maxKeptAnswers, prefetchPage, prefetchTtlMs, registerPrefetch } from "./queries";

let gets: string[];
let value: number;
// When set, GETs answer (with the value when they were asked) only once released.
let gate: Promise<void> | undefined;

beforeEach(() => {
  gets = [];
  value = 1;
  gate = undefined;
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const path = url.replace("/admin/api/v1", "");
    if ((init.method ?? "GET") === "GET") {
      gets.push(path);
      const answer = JSON.stringify({ value });
      if (gate) await gate;
      if (path === "/broken") return new Response(JSON.stringify({ error: "x", code: "internal_error" }), { status: 500 });
      return new Response(answer, { status: 200 });
    }
    value++;
    return new Response(null, { status: 204 });
  });
});

afterEach(() => {
  forgetQueries();
  vi.unstubAllGlobals();
});

describe("fetchQuery", () => {
  it("shares a request on its way", async () => {
    const [a, b] = await Promise.all([fetchQuery("/households"), fetchQuery("/households")]);
    expect(a).toBe(b);
    expect(gets).toEqual(["/households"]);
  });

  it("asks again once the earlier request has answered (a refresh)", async () => {
    await fetchQuery("/households");
    await fetchQuery("/households");
    expect(gets).toEqual(["/households", "/households"]);
  });

  it("keeps the last answer for the session", async () => {
    expect(cachedQuery("/households")).toBeUndefined();
    await fetchQuery("/households");
    expect(cachedQuery("/households")).toEqual({ value: 1 });
  });

  it("does not join a request asked for before a change", async () => {
    let release!: () => void;
    gate = new Promise((r) => (release = r));
    const before = fetchQuery<{ value: number }>("/devices");
    const change = api("DELETE", "/devices/1");
    release();
    await change;
    gate = undefined;
    expect((await fetchQuery<{ value: number }>("/devices")).value).toBe(2);
    expect((await before).value).toBe(1);
    expect(gets).toEqual(["/devices", "/devices"]);
    // The older answer never replaces the newer one.
    expect(cachedQuery("/devices")).toEqual({ value: 2 });
  });

  it("forgets what it kept after a change, so no page shows outdated data", async () => {
    await fetchQuery("/households");
    await api("POST", "/households", { name: "x" });
    expect(cachedQuery("/households")).toBeUndefined();
  });

  it("rejects with the error and keeps nothing", async () => {
    await expect(fetchQuery("/broken")).rejects.toMatchObject({ code: "internal_error" });
    expect(cachedQuery("/broken")).toBeUndefined();
  });

  it("drops an answer that arrives after forgetQueries (sign-out)", async () => {
    let release!: () => void;
    gate = new Promise((r) => (release = r));
    const p = fetchQuery("/admins");
    forgetQueries();
    release();
    await p;
    expect(cachedQuery("/admins")).toBeUndefined();
  });
});

describe("prefetchPage", () => {
  it("starts the requests of a page, which the page then joins", async () => {
    registerPrefetch("/devices", ["/devices", "/households"]);
    prefetchPage("/devices");
    expect(gets).toEqual(["/devices", "/households"]);
    await fetchQuery("/devices");
    await fetchQuery("/households");
    expect(gets).toEqual(["/devices", "/households"]);
  });

  it("does nothing for a page without lists, and ignores its failures", async () => {
    registerPrefetch("/broken", ["/broken"]);
    prefetchPage("/broken");
    await new Promise((r) => setTimeout(r, 0));
    gets = [];
    prefetchPage("/settings");
    prefetchPage("/signin");
    expect(gets).toEqual([]);
  });
});

describe("prefetchPage and refreshes", () => {
  it("asks again for a refresh after a page joined the prefetch", async () => {
    registerPrefetch("/libraries", ["/libraries"]);
    prefetchPage("/libraries");
    await fetchQuery("/libraries");
    await fetchQuery("/libraries");
    expect(gets).toEqual(["/libraries", "/libraries"]);
  });
});

describe("a prefetched answer", () => {
  it("serves every component that mounts with the page, then a refresh asks again", async () => {
    registerPrefetch("/devices", ["/households"]);
    prefetchPage("/devices");
    await new Promise((r) => setTimeout(r, 0));
    const [a, b] = await Promise.all([fetchQuery("/households"), fetchQuery("/households")]);
    expect(a).toBe(b);
    expect(gets).toEqual(["/households"]);
    await fetchQuery("/households");
    expect(gets).toEqual(["/households", "/households"]);
  });
});

describe("review follow-ups", () => {
  it("does not keep an answer to a GET asked before a change that succeeded meanwhile", async () => {
    let release!: () => void;
    gate = new Promise((r) => (release = r));
    const before = fetchQuery("/devices");
    await api("DELETE", "/devices/1");
    release();
    await before;
    expect(cachedQuery("/devices")).toBeUndefined();
  });

  it("does not offer such an answer as a prefetched one", async () => {
    let release!: () => void;
    gate = new Promise((r) => (release = r));
    registerPrefetch("/devices", ["/devices"]);
    prefetchPage("/devices");
    await api("DELETE", "/devices/1");
    release();
    await new Promise((r) => setTimeout(r, 0));
    gate = undefined;
    await fetchQuery("/devices");
    expect(gets).toEqual(["/devices", "/devices"]);
  });

  it("lets an unclaimed prefetched answer expire", async () => {
    const now = vi.spyOn(Date, "now");
    now.mockReturnValue(1_000_000);
    registerPrefetch("/admins", ["/admins"]);
    prefetchPage("/admins");
    await new Promise((r) => setTimeout(r, 0));
    now.mockReturnValue(1_000_000 + prefetchTtlMs + 1);
    await fetchQuery("/admins");
    expect(gets).toEqual(["/admins", "/admins"]);
    now.mockRestore();
  });

  it("keeps at most maxKeptAnswers answers, forgetting the least recently used", async () => {
    for (let i = 0; i <= maxKeptAnswers; i++) await fetchQuery(`/items?offset=${i}`);
    expect(cachedQuery("/items?offset=0")).toBeUndefined();
    expect(cachedQuery("/items?offset=1")).toBeDefined();
    expect(cachedQuery(`/items?offset=${maxKeptAnswers}`)).toBeDefined();
  });
});
