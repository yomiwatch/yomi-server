import { afterEach, expect, it, vi } from "vitest";
import { registerServiceWorker } from "./register";

afterEach(() => vi.unstubAllGlobals());

it("registers the service worker at /web/sw.js with scope /web/", () => {
  const register = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { serviceWorker: { register } });
  vi.stubEnv("PROD", true);
  registerServiceWorker();
  expect(register).toHaveBeenCalledWith("/web/sw.js", { scope: "/web/" });
  vi.unstubAllEnvs();
});
