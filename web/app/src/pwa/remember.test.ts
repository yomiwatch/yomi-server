import { describe, expect, it } from "vitest";
import { rememberTarget } from "./remember";

const env = {
  rememberUrl: "https://connect.yomi.watch/remember",
  origin: "https://abc.s.yomi.watch:8098",
  serverName: "Home",
  back: "/",
  standalone: false,
  dev: false,
};

describe("rememberTarget", () => {
  it("builds the Connect URL with the name only in the fragment", () => {
    const url = rememberTarget(env)!;
    expect(url).toBe(
      "https://connect.yomi.watch/remember?server=https%3A%2F%2Fabc.s.yomi.watch%3A8098&back=https%3A%2F%2Fabc.s.yomi.watch%3A8098%2Fweb%2F#name=Home",
    );
    expect(url.split("#")[0]).not.toContain("Home");
  });

  it("skips when the server is not at Connect, when installed, and in dev", () => {
    expect(rememberTarget({ ...env, rememberUrl: "" })).toBeNull();
    expect(rememberTarget({ ...env, standalone: true })).toBeNull();
    expect(rememberTarget({ ...env, dev: true })).toBeNull();
    expect(rememberTarget({ ...env, origin: "http://192.168.1.10:8098" })).toBeNull();
  });
});
