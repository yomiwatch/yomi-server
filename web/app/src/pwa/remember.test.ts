import { describe, expect, it } from "vitest";
import { rememberTarget } from "./remember";

const env = {
  rememberUrl: "https://connect.yomi.watch/onthoud",
  origin: "https://abc.s.yomi.watch:8098",
  serverName: "Thuis",
  back: "/",
  standalone: false,
  dev: false,
};

describe("rememberTarget", () => {
  it("builds the Connect URL with the name only in the fragment", () => {
    const url = rememberTarget(env)!;
    expect(url).toBe(
      "https://connect.yomi.watch/onthoud?server=https%3A%2F%2Fabc.s.yomi.watch%3A8098&terug=https%3A%2F%2Fabc.s.yomi.watch%3A8098%2F#naam=Thuis",
    );
    expect(url.split("#")[0]).not.toContain("Thuis");
  });

  it("skips when the server is not at Connect, when installed, and in dev", () => {
    expect(rememberTarget({ ...env, rememberUrl: "" })).toBeNull();
    expect(rememberTarget({ ...env, standalone: true })).toBeNull();
    expect(rememberTarget({ ...env, dev: true })).toBeNull();
  });
});
