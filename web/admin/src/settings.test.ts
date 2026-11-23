import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "./api/client";
import { forgetSettings, loadSettings } from "./settings";

let gets: number;
let stored: Record<string, unknown>;

beforeEach(() => {
  gets = 0;
  stored = { serverName: "Yomi" };
  vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
    if ((init.method ?? "GET") === "GET") gets++;
    else stored = { ...stored, ...JSON.parse(init.body as string) };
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
});
