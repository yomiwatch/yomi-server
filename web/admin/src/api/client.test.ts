import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError, onAuthError, onConfirmationRequired } from "./client";

type Call = { url: string; init: RequestInit };

let calls: Call[];
let reply: () => Response;

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

beforeEach(() => {
  calls = [];
  reply = () => json(200, {});
  vi.stubGlobal("fetch", (url: string, init: RequestInit) => {
    calls.push({ url, init });
    return Promise.resolve(reply());
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  onAuthError(undefined);
  onConfirmationRequired(undefined);
});

function header(c: Call, name: string): string | null {
  return new Headers(c.init.headers).get(name);
}

describe("api", () => {
  it("GETs relative to the admin API and parses JSON", async () => {
    reply = () => json(200, { setUp: true, onboardingDone: false });
    const got = await api<{ setUp: boolean }>("GET", "/setup");
    expect(got).toEqual({ setUp: true, onboardingDone: false });
    expect(calls[0].url).toBe("/admin/api/v1/setup");
    expect(calls[0].init.method).toBe("GET");
    expect(calls[0].init.credentials).toBe("same-origin");
    expect(header(calls[0], "Content-Type")).toBeNull();
  });

  it("sends a JSON body with the JSON header on PUT", async () => {
    await api("PUT", "/settings", { serverName: "Home" });
    expect(calls[0].init.method).toBe("PUT");
    expect(header(calls[0], "Content-Type")).toBe("application/json");
    expect(calls[0].init.body).toBe('{"serverName":"Home"}');
  });

  it("sends the JSON header on a DELETE without body", async () => {
    reply = () => new Response(null, { status: 204 });
    await api("DELETE", "/profiles/3");
    expect(header(calls[0], "Content-Type")).toBe("application/json");
    expect(calls[0].init.body).toBeUndefined();
  });

  it("answers undefined for 204", async () => {
    reply = () => new Response(null, { status: 204 });
    expect(await api("POST", "/logout")).toBeUndefined();
  });

  it("throws an ApiError with status and code", async () => {
    reply = () => json(409, { error: "library is being scanned", code: "library_scanning" });
    const err = await api("DELETE", "/libraries/1").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 409, code: "library_scanning", message: "library is being scanned" });
  });

  it("throws an ApiError for a response that is not JSON", async () => {
    reply = () => new Response("<html>Bad gateway</html>", { status: 502 });
    const err = await api("GET", "/status").catch((e: unknown) => e);
    expect(err).toMatchObject({ status: 502, code: "unexpected_response" });
  });

  it("throws an ApiError when the server cannot be reached", async () => {
    vi.stubGlobal("fetch", () => Promise.reject(new TypeError("Failed to fetch")));
    const err = await api("GET", "/status").catch((e: unknown) => e);
    expect(err).toMatchObject({ status: 0, code: "network_error" });
  });

  it("gives up after 30 seconds with code timeout", async () => {
    vi.useFakeTimers();
    try {
      vi.stubGlobal("fetch", (_url: string, init: RequestInit) =>
        new Promise((_res, rej) => init.signal?.addEventListener("abort", () => rej(new DOMException("aborted", "AbortError")))),
      );
      const p = api("GET", "/status").catch((e: unknown) => e);
      await vi.advanceTimersByTimeAsync(29_999);
      let settled = false;
      void p.then(() => (settled = true));
      await Promise.resolve();
      expect(settled).toBe(false);
      await vi.advanceTimersByTimeAsync(1);
      expect(await p).toMatchObject({ status: 0, code: "timeout" });
    } finally {
      vi.useRealTimers();
    }
  });

  it("takes a longer timeout per call", async () => {
    vi.useFakeTimers();
    try {
      vi.stubGlobal("fetch", (_url: string, init: RequestInit) =>
        new Promise((_res, rej) => init.signal?.addEventListener("abort", () => rej(new DOMException("aborted", "AbortError")))),
      );
      const p = api("POST", "/hardware/test", undefined, { timeoutMs: 150_000 }).catch((e: unknown) => e);
      let settled = false;
      void p.then(() => (settled = true));
      await vi.advanceTimersByTimeAsync(120_000);
      expect(settled).toBe(false);
      await vi.advanceTimersByTimeAsync(30_000);
      expect(await p).toMatchObject({ code: "timeout" });
    } finally {
      vi.useRealTimers();
    }
  });

  it("stops when the caller aborts, with code aborted", async () => {
    vi.stubGlobal("fetch", (_url: string, init: RequestInit) =>
      new Promise((_res, rej) => init.signal?.addEventListener("abort", () => rej(new DOMException("aborted", "AbortError")))),
    );
    const controller = new AbortController();
    const p = api("POST", "/hardware/test", undefined, { signal: controller.signal }).catch((e: unknown) => e);
    controller.abort();
    expect(await p).toMatchObject({ status: 0, code: "aborted" });
  });

  it("does not start a call whose signal is already aborted", async () => {
    const controller = new AbortController();
    controller.abort();
    const err = await api("GET", "/status", undefined, { signal: controller.signal }).catch((e: unknown) => e);
    expect(err).toMatchObject({ code: "aborted" });
    expect(calls).toHaveLength(0);
  });

  it("calls the auth hook for 401 admin_unauthorized", async () => {
    const hook = vi.fn();
    onAuthError(hook);
    reply = () => json(401, { error: "not signed in", code: "admin_unauthorized" });
    await expect(api("GET", "/status")).rejects.toBeInstanceOf(ApiError);
    expect(hook).toHaveBeenCalledTimes(1);
    expect(hook.mock.calls[0][0]).toMatchObject({ status: 401, code: "admin_unauthorized" });
  });

  it("calls the auth hook for 403 password_change_required", async () => {
    const hook = vi.fn();
    onAuthError(hook);
    reply = () => json(403, { error: "change your password", code: "password_change_required" });
    await expect(api("GET", "/status")).rejects.toBeInstanceOf(ApiError);
    expect(hook).toHaveBeenCalledTimes(1);
  });

  it("calls the auth hook for 403 admin_required", async () => {
    const hook = vi.fn();
    onAuthError(hook);
    reply = () => json(403, { error: "no server admin", code: "admin_required" });
    await expect(api("GET", "/status")).rejects.toBeInstanceOf(ApiError);
    expect(hook).toHaveBeenCalledTimes(1);
    expect(hook.mock.calls[0][0]).toMatchObject({ status: 403, code: "admin_required" });
  });

  it("does not call the auth hook for other errors", async () => {
    const hook = vi.fn();
    onAuthError(hook);
    reply = () => json(401, { error: "wrong password", code: "invalid_credentials" });
    await expect(api("POST", "/setup", {})).rejects.toBeInstanceOf(ApiError);
    expect(hook).not.toHaveBeenCalled();
  });

  describe("password confirmation", () => {
    const required = () => json(403, { error: "confirm your password first", code: "password_confirmation_required" });

    it("asks for the password, confirms it and sends the change again", async () => {
      const replies = [required(), new Response(null, { status: 204 }), json(200, { serverName: "Home" })];
      reply = () => replies.shift()!;
      onConfirmationRequired(async (confirm) => {
        await confirm("secret");
        return true;
      });
      expect(await api("PUT", "/settings", { serverName: "Home" })).toEqual({ serverName: "Home" });
      expect(calls.map((c) => `${c.init.method} ${c.url}`)).toEqual([
        "PUT /admin/api/v1/settings",
        "POST /admin/api/v1/confirm-password",
        "PUT /admin/api/v1/settings",
      ]);
      expect(calls[1].init.body).toBe('{"password":"secret"}');
    });

    it("rejects with the error when cancelled", async () => {
      reply = required;
      onConfirmationRequired(async () => false);
      await expect(api("PUT", "/settings", {})).rejects.toMatchObject({ code: "password_confirmation_required" });
      expect(calls).toHaveLength(1);
    });

    it("rejects without a handler", async () => {
      reply = required;
      await expect(api("PUT", "/settings", {})).rejects.toMatchObject({ code: "password_confirmation_required" });
    });
  });
});
