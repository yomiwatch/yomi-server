import { describe, expect, it, vi } from "vitest";
import { ApiError } from "@yomiwatch/sdk/api/errors";
import { ConfirmationCancelled, createWebApi, type WebApi } from "./web";

type Call = (api: WebApi) => Promise<unknown>;
const W = "/api/v1/web";

// [name, call, method, url, JSON body (undefined: none)]
const table: [string, Call, string, string, unknown][] = [
  ["serverName", (a) => a.serverName(), "GET", `${W}/server`, undefined],
  ["login", (a) => a.login("a", "b", true), "POST", `${W}/login`, { username: "a", password: "b", staySignedIn: true }],
  ["logout", (a) => a.logout(), "POST", `${W}/logout`, undefined],
  ["me", (a) => a.me(), "GET", `${W}/me`, undefined],
  ["invitation", (a) => a.invitation("t/1"), "GET", `${W}/invitations/t%2F1`, undefined],
  ["acceptInvitation", (a) => a.acceptInvitation("t/1", "u", "p"), "POST", `${W}/invitations/t%2F1/accept`, { username: "u", password: "p" }],
  ["passwordLink", (a) => a.passwordLink("t?x"), "GET", `${W}/password-links/t%3Fx`, undefined],
  ["usePasswordLink", (a) => a.usePasswordLink("t?x", "p"), "POST", `${W}/password-links/t%3Fx`, { password: "p" }],
  ["changePassword", (a) => a.changePassword("old", "new"), "PUT", `${W}/me/password`, { currentPassword: "old", newPassword: "new" }],
  ["confirmPassword", (a) => a.confirmPassword("pw"), "POST", `${W}/me/confirm-password`, { password: "pw" }],
  ["devices", (a) => a.devices(), "GET", `${W}/devices`, undefined],
  ["claimDevice", (a) => a.claimDevice("K7MQ2F"), "POST", `${W}/devices/claim`, { code: "K7MQ2F" }],
  ["removeDevice", (a) => a.removeDevice(4), "DELETE", `${W}/devices/4`, undefined],
  ["lockDevice", (a) => a.lockDevice(4, null), "PUT", `${W}/devices/4`, { lockedProfileId: null }],
  ["household", (a) => a.household(), "GET", `${W}/household`, undefined],
  ["createProfile", (a) => a.createProfile({ name: "Kids", maxAge: 12 }), "POST", `${W}/household/profiles`, { name: "Kids", maxAge: 12 }],
  ["updateProfile", (a) => a.updateProfile(2, { maxAge: null }), "PUT", `${W}/household/profiles/2`, { maxAge: null }],
  ["deleteProfile", (a) => a.deleteProfile(2), "DELETE", `${W}/household/profiles/2`, undefined],
  ["profileDependents", (a) => a.profileDependents(2), "GET", `${W}/household/profiles/2/dependents`, undefined],
  ["setPin", (a) => a.setPin(2, "1234"), "PUT", `${W}/household/profiles/2/pin`, { pin: "1234" }],
  ["clearPin", (a) => a.clearPin(2), "DELETE", `${W}/household/profiles/2/pin`, undefined],
  ["updateUser", (a) => a.updateUser(7, 2), "PUT", `${W}/household/users/7`, { profileId: 2 }],
  ["deleteUser", (a) => a.deleteUser(7), "DELETE", `${W}/household/users/7`, undefined],
  ["passwordLinkFor", (a) => a.passwordLinkFor(7), "POST", `${W}/household/users/7/password-link`, undefined],
  ["endSessions", (a) => a.endSessions(7), "DELETE", `${W}/household/users/7/sessions`, undefined],
  ["invite", (a) => a.invite("Grandpa", null), "POST", `${W}/household/invitations`, { label: "Grandpa", profileId: null }],
  ["reissueInvitation", (a) => a.reissueInvitation(9), "POST", `${W}/household/invitations/9/reissue`, undefined],
  ["revokeInvitation", (a) => a.revokeInvitation(9), "DELETE", `${W}/household/invitations/9`, undefined],
];

describe("createWebApi", () => {
  it("maps every method to its route", async () => {
    const methods = Object.keys(createWebApi()).sort();
    expect(table.map((r) => r[0]).sort()).toEqual(methods);

    for (const [name, call, method, url, body] of table) {
      const fetchMock = vi.fn(async () => new Response("{}", { status: 200 }));
      vi.stubGlobal("fetch", fetchMock);
      await call(createWebApi());
      expect(fetchMock, name).toHaveBeenCalledTimes(1);
      const [gotUrl, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
      expect(gotUrl, name).toBe(url);
      expect(init.method, name).toBe(method);
      expect(init.credentials, name).toBe("same-origin");
      expect(init.body === undefined ? undefined : JSON.parse(init.body as string), name).toEqual(body);
      const headers = init.headers as Record<string, string>;
      expect(headers["Content-Type"], name).toBe(method === "GET" ? undefined : "application/json");
    }
  });

  it("returns undefined for 204", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(null, { status: 204 })));
    await expect(createWebApi().logout()).resolves.toBeUndefined();
  });
});

describe("password confirmation", () => {
  const needs = () => new Response(JSON.stringify({ code: "password_confirmation_required" }), { status: 403 });
  const ok = () => new Response(null, { status: 204 });

  it("asks, confirms and retries the request once", async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(needs()).mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok());
    vi.stubGlobal("fetch", fetchMock);
    const ask = vi.fn(async (confirm: (pw: string) => Promise<void>) => {
      await confirm("pw");
      return true;
    });
    await createWebApi({ askPassword: ask }).clearPin(2);
    expect(ask).toHaveBeenCalledTimes(1);
    const urls = fetchMock.mock.calls.map((c) => c[0] as string);
    expect(urls).toEqual([`${W}/household/profiles/2/pin`, `${W}/me/confirm-password`, `${W}/household/profiles/2/pin`]);
  });

  it("retries only once", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => needs()));
    const ask = vi.fn(async () => true);
    await expect(createWebApi({ askPassword: ask }).clearPin(2)).rejects.toMatchObject({ code: "password_confirmation_required" });
    expect(ask).toHaveBeenCalledTimes(1);
  });

  it("a cancel rejects with ConfirmationCancelled and sends nothing more", async () => {
    const fetchMock = vi.fn(async () => needs());
    vi.stubGlobal("fetch", fetchMock);
    await expect(createWebApi({ askPassword: async () => false }).lockDevice(4, null)).rejects.toBeInstanceOf(ConfirmationCancelled);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("claiming a TV never asks for the password", async () => {
    const fetchMock = vi.fn(async () => needs());
    vi.stubGlobal("fetch", fetchMock);
    const ask = vi.fn(async () => true);
    await expect(createWebApi({ askPassword: ask }).claimDevice("K7MQ2F")).rejects.toBeInstanceOf(ApiError);
    expect(ask).not.toHaveBeenCalled();
    expect(fetchMock.mock.calls.map((c) => (c as unknown[])[0])).toEqual([`${W}/devices/claim`]);
  });

  it("other errors and routes outside household changes never ask", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => needs()));
    const ask = vi.fn(async () => true);
    const api = createWebApi({ askPassword: ask });
    await expect(api.household()).rejects.toBeInstanceOf(ApiError);
    await expect(api.changePassword("a", "b")).rejects.toBeInstanceOf(ApiError);
    expect(ask).not.toHaveBeenCalled();
  });
});
