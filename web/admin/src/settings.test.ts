import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "./api/client";
import { forgetSettings, loadSettings } from "./settings";

let gets: number;
let stored: Record<string, unknown>;
// When set, GET /settings answers (with what was stored when it was asked) only once released.
let getGate: Promise<void> | undefined;

beforeEach(() => {
  gets = 0;
  stored = { serverName: "Yomi" };
  getGate = undefined;
  vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
    if ((init.method ?? "GET") === "GET") {
      gets++;
      const answer = JSON.stringify(stored);
      if (getGate) await getGate;
      return new Response(answer, { status: 200 });
    }
    stored = { ...stored, ...JSON.parse(init.body as string) };
    return new Response(JSON.stringify(stored), { status: 200 });
  });
});

afterEach(() => {
  forgetSettings();
  vi.unstubAllGlobals();
});

describe("loadSettings", () => {
  it("shares one request and reuses its answer for a while", async () => {
    const [a, b] = await Promise.all([loadSettings(), loadSettings()]);
    expect(a).toBe(b);
    await loadSettings();
    expect(gets).toBe(1);
  });

  it("keeps what any PUT /settings answered, wherever it was made", async () => {
    await loadSettings();
    await api("PUT", "/settings", { serverName: "Thuis" });
    expect((await loadSettings()).serverName).toBe("Thuis");
    expect(gets).toBe(1);
  });

  it("does not let a GET answered after a newer PUT overwrite it", async () => {
    let release!: () => void;
    getGate = new Promise((r) => (release = r));
    const late = loadSettings();
    await api("PUT", "/settings", { serverName: "Thuis" });
    release();
    // The late answer is older than the PUT: whoever asked gets the newer settings.
    expect((await late).serverName).toBe("Thuis");
    getGate = undefined;
    expect((await loadSettings()).serverName).toBe("Thuis");
    expect(gets).toBe(1);
  });
});
