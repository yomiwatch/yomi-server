import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { RatingSystem } from "./api/types";
import { api } from "./api/client";
import { forgetSettings } from "./settings";
import { countryName, currentRatingSystem, limitAges, ratingAges, ratingLabel, resetRatings, useRatingSystem } from "./ratings";

const kijkwijzer: RatingSystem = {
  country: "NL",
  name: "Kijkwijzer",
  levels: [0, 6, 9, 12, 14, 16, 18].map((age) => ({ label: age === 0 ? "AL" : String(age), age })),
};

const usRatings: RatingSystem = {
  country: "US",
  name: "MPA",
  levels: [
    { label: "G", age: 0 },
    { label: "TV-G", age: 0 },
    { label: "TV-Y7", age: 7 },
    { label: "PG", age: 10 },
    { label: "PG-13", age: 13 },
    { label: "R", age: 17 },
    { label: "NC-17", age: 18 },
  ],
};

describe("rating labels", () => {
  it("lists the distinct ages and the ages a profile can be limited to", () => {
    expect(ratingAges(usRatings)).toEqual([0, 7, 10, 13, 17, 18]);
    expect(limitAges(kijkwijzer)).toEqual([6, 9, 12, 14, 16]);
    expect(limitAges(usRatings)).toEqual([7, 10, 13, 17]);
  });

  it("labels an age exactly, joining labels of the same age", () => {
    expect(ratingLabel(kijkwijzer, 12)).toEqual({ label: "12", age: 12 });
    expect(ratingLabel(usRatings, 0)).toEqual({ label: "G / TV-G", age: 0 });
  });

  it("labels an age without its own label with the nearest lower one", () => {
    expect(ratingLabel(usRatings, 9)).toEqual({ label: "TV-Y7", age: 7 });
    expect(ratingLabel(usRatings, 16)).toEqual({ label: "PG-13", age: 13 });
    expect(ratingLabel(kijkwijzer, 17)).toEqual({ label: "16", age: 16 });
  });

  it("has no label without a system or below every label", () => {
    expect(ratingLabel(undefined, 12)).toBeUndefined();
    expect(ratingLabel({ country: "XX", name: "X", levels: [{ label: "6+", age: 6 }] }, 3)).toBeUndefined();
  });

  it("names a country", () => {
    expect(countryName("nl")).toBe("Netherlands");
  });
});

describe("useRatingSystem", () => {
  let settings: unknown;
  beforeEach(() => {
    resetRatings();
    forgetSettings();
    settings = { ratingCountry: "US" };
    vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
      if (init?.method === "PUT") settings = JSON.parse(String(init.body));
      const body = url.endsWith("/rating-systems") ? [kijkwijzer, usRatings] : settings;
      return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
    });
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    resetRatings();
    forgetSettings();
  });

  it("picks the system of the rating country", async () => {
    const system = useRatingSystem();
    await vi.waitFor(() => expect(system()?.name).toBe("MPA"));
    settings = { ratingCountry: "NL" };
    forgetSettings();
    useRatingSystem();
    await vi.waitFor(() => expect(currentRatingSystem()?.name).toBe("Kijkwijzer"));
  });

  it("switches the country at once when the settings are saved", async () => {
    const system = useRatingSystem();
    await vi.waitFor(() => expect(system()?.name).toBe("MPA"));
    await api("PUT", "/settings", { ratingCountry: "NL" });
    expect(system()?.name).toBe("Kijkwijzer");
  });

  it("asks for the rating systems once per session, the country each time", async () => {
    const urls: string[] = [];
    const inner = globalThis.fetch;
    vi.stubGlobal("fetch", (url: string, init?: RequestInit) => {
      urls.push(url.replace("/admin/api/v1", ""));
      return inner(url, init);
    });
    const system = useRatingSystem();
    await vi.waitFor(() => expect(system()?.name).toBe("MPA"));
    forgetSettings();
    settings = { ratingCountry: "NL" };
    useRatingSystem();
    await vi.waitFor(() => expect(currentRatingSystem()?.name).toBe("Kijkwijzer"));
    expect(urls.filter((u) => u === "/rating-systems")).toHaveLength(1);
    expect(urls.filter((u) => u === "/settings")).toHaveLength(2);
  });

  it("stays unknown when the country has no system", async () => {
    settings = { ratingCountry: "ZZ" };
    const system = useRatingSystem();
    await new Promise((r) => setTimeout(r, 10));
    expect(system()).toBeUndefined();
  });
});
