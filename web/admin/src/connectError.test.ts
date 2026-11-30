import { afterEach, describe, expect, it } from "vitest";
import { connectErrorText } from "./connectError";
import { setLang } from "./i18n";

const base = { lastError: "", clockOffsetSeconds: null };

afterEach(() => setLang("en"));

describe("connectErrorText", () => {
  it("translates a known code and falls back for an unknown one", () => {
    setLang("en");
    expect(connectErrorText("settings", { ...base, lastError: "register_failed" })).toBe("Registering with Yomi Connect failed.");
    expect(connectErrorText("settings", { ...base, lastError: "something_new" })).toBe("Yomi Connect can’t be reached.");
  });

  it("says an older Yomi Connect does not support VPS hosting", () => {
    setLang("en");
    const c = { ...base, lastError: "vps_unsupported" };
    expect(connectErrorText("overview", c)).toBe("Yomi Connect does not support VPS hosting yet");
    expect(connectErrorText("settings", c)).toBe("Yomi Connect does not support VPS hosting yet.");
    setLang("nl");
    expect(connectErrorText("overview", c)).toBe("Yomi Connect ondersteunt VPS-hosting nog niet");
    expect(connectErrorText("settings", c)).toBe("Yomi Connect ondersteunt VPS-hosting nog niet.");
  });

  it("says how far the clock is off, and which way", () => {
    setLang("en");
    const clock = (s: number) => connectErrorText("overview", { lastError: "clock_wrong", clockOffsetSeconds: s });
    expect(clock(420)).toBe("The server's clock is 7 minutes fast");
    expect(clock(-7200)).toBe("The server's clock is 2 hours slow");
    expect(clock(-3 * 86400 - 100)).toBe("The server's clock is 3 days slow");
    expect(clock(59 * 60 + 40)).toBe("The server's clock is 60 minutes fast");
    expect(connectErrorText("settings", { lastError: "clock_wrong", clockOffsetSeconds: 600 })).toMatch(
      /^This server's clock is 10 minutes fast, so Yomi Connect refuses its requests\./,
    );
    // Without the amount (an older server): still the clock.
    expect(connectErrorText("overview", { lastError: "clock_wrong", clockOffsetSeconds: null })).toBe("The server's clock is wrong");
  });

  it("speaks Dutch", () => {
    setLang("nl");
    expect(connectErrorText("overview", { lastError: "clock_wrong", clockOffsetSeconds: 420 })).toBe("De klok van de server loopt 7 minuten voor");
    expect(connectErrorText("overview", { lastError: "clock_wrong", clockOffsetSeconds: -3600 * 5 })).toBe("De klok van de server loopt 5 uur achter");
    expect(connectErrorText("overview", { lastError: "clock_wrong", clockOffsetSeconds: 86400 * 2 })).toBe("De klok van de server loopt 2 dagen voor");
  });
});
