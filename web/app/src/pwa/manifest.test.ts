import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

const read = (name: string) => readFileSync(join(process.cwd(), "public", name), "utf8");

describe("manifest", () => {
  it("is valid JSON with 192 and 512 icons", () => {
    const m = JSON.parse(read("manifest.webmanifest"));
    expect(m).toMatchObject({ name: "Yomi", short_name: "Yomi", start_url: "/web/", scope: "/web/", display: "standalone" });
    expect(m.background_color).toBe("#0e1014");
    expect(m.theme_color).toBe("#0e1014");
    const sizes = m.icons.map((i: { sizes: string }) => i.sizes);
    expect(sizes).toContain("192x192");
    expect(sizes).toContain("512x512");
    for (const i of m.icons) expect(i.src).toMatch(/^\/web\/[\w.-]+$/);
  });
});

describe("sw.js", () => {
  it("never handles fetches: nothing is cached, video and the API go straight to the network", () => {
    const sw = read("sw.js");
    expect(sw).not.toMatch(/["']fetch["']/);
    expect(sw).not.toMatch(/caches/);
    expect(sw).toContain("skipWaiting()");
    expect(sw).toContain("clients.claim()");
  });
});
