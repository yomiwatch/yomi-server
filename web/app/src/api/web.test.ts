import { describe, expect, it, vi } from "vitest";
import { createWebApi, type WebApi } from "./web";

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
  ["devices", (a) => a.devices(), "GET", `${W}/devices`, undefined],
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
  ["invite", (a) => a.invite("Opa", null), "POST", `${W}/household/invitations`, { label: "Opa", profileId: null }],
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
