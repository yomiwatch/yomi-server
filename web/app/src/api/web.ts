// The web version's API: every call goes through the core's request() with
// base "" (same origin); the session is the user cookie.
//
// Changes to the household and to TVs need a password confirmed in the last
// 10 minutes (server: 403 password_confirmation_required). Those calls go
// through `change`: on that answer it asks the user (askPassword), and after
// a right password retries the request once.
import { ApiError } from "@yomiwatch/sdk/api/errors";
import { request } from "@yomiwatch/sdk/api/http";
import type {
  InvitationInfo,
  ManagedHousehold,
  ManagedInvitation,
  ManagedProfile,
  ManagedUser,
  Me,
  NewProfileBody,
  ProfileBody,
  ProfileDependents,
  WebDevice,
  WebServer,
  WebUser,
} from "./types";

export interface WebApi {
  serverName(): Promise<WebServer>;
  login(username: string, password: string, staySignedIn: boolean): Promise<{ user: WebUser }>;
  logout(): Promise<void>;
  me(): Promise<Me>;
  invitation(token: string): Promise<InvitationInfo>;
  acceptInvitation(token: string, username: string, password: string): Promise<{ user: WebUser }>;
  passwordLink(token: string): Promise<{ username: string }>;
  usePasswordLink(token: string, password: string): Promise<{ user: WebUser }>;
  changePassword(currentPassword: string, newPassword: string): Promise<void>;
  /** Confirms this browser session for 10 minutes; rejects with invalid_credentials or rate_limited. */
  confirmPassword(password: string): Promise<void>;
  devices(): Promise<{ devices: WebDevice[] }>;
  /** Pairs the TV showing `code` (normalized) into the user's household; a plain request, no password (D2). */
  claimDevice(code: string): Promise<{ source: "local" | "connect" }>;
  removeDevice(id: number): Promise<void>;
  lockDevice(id: number, lockedProfileId: number | null): Promise<void>;
  household(): Promise<ManagedHousehold>;
  createProfile(body: NewProfileBody): Promise<ManagedProfile>;
  updateProfile(id: number, body: ProfileBody): Promise<void>;
  deleteProfile(id: number): Promise<void>;
  profileDependents(id: number): Promise<ProfileDependents>;
  setPin(id: number, pin: string): Promise<void>;
  clearPin(id: number): Promise<void>;
  updateUser(id: number, profileId: number | null): Promise<ManagedUser>;
  deleteUser(id: number): Promise<void>;
  passwordLinkFor(id: number): Promise<{ url: string; expiresAt: string }>;
  endSessions(id: number): Promise<void>;
  invite(label: string, profileId: number | null): Promise<{ invitation: ManagedInvitation; url: string }>;
  reissueInvitation(id: number): Promise<{ url: string }>;
  revokeInvitation(id: number): Promise<void>;
}

/**
 * Asks the user for their password and sends it with `confirm` (which rejects
 * on a wrong one, the asker then asks again). Resolves true once confirmed,
 * false when the user cancels.
 */
export type AskPassword = (confirm: (password: string) => Promise<void>) => Promise<boolean>;

/** The user cancelled the password confirmation: nothing was changed (never shown as an error). */
export class ConfirmationCancelled extends Error {
  constructor() {
    super("password confirmation cancelled");
    this.name = "ConfirmationCancelled";
  }
}

const W = "/api/v1/web";
const enc = encodeURIComponent;

export function createWebApi(opts: { askPassword?: AskPassword } = {}): WebApi {
  const get = <T>(path: string) => request<T>("", W + path);
  const send = <T>(method: string, path: string, body?: unknown) => request<T>("", W + path, { method, body });
  const confirmPassword = (password: string) => send<void>("POST", "/me/confirm-password", { password });
  const change = async <T>(method: string, path: string, body?: unknown): Promise<T> => {
    try {
      return await send<T>(method, path, body);
    } catch (e) {
      const ask = opts.askPassword;
      if (!(e instanceof ApiError && e.code === "password_confirmation_required") || !ask) throw e;
      if (!(await ask(confirmPassword))) throw new ConfirmationCancelled();
      return send<T>(method, path, body);
    }
  };

  return {
    serverName: () => get("/server"),
    login: (username, password, staySignedIn) => send("POST", "/login", { username, password, staySignedIn }),
    logout: () => send("POST", "/logout"),
    me: () => get("/me"),
    invitation: (token) => get(`/invitations/${enc(token)}`),
    acceptInvitation: (token, username, password) =>
      send("POST", `/invitations/${enc(token)}/accept`, { username, password }),
    passwordLink: (token) => get(`/password-links/${enc(token)}`),
    usePasswordLink: (token, password) => send("POST", `/password-links/${enc(token)}`, { password }),
    changePassword: (currentPassword, newPassword) => send("PUT", "/me/password", { currentPassword, newPassword }),
    confirmPassword,
    devices: () => get("/devices"),
    claimDevice: (code) => send("POST", "/devices/claim", { code }),
    removeDevice: (id) => change("DELETE", `/devices/${id}`),
    lockDevice: (id, lockedProfileId) => change("PUT", `/devices/${id}`, { lockedProfileId }),
    household: () => get("/household"),
    createProfile: (body) => change("POST", "/household/profiles", body),
    updateProfile: (id, body) => change("PUT", `/household/profiles/${id}`, body),
    deleteProfile: (id) => change("DELETE", `/household/profiles/${id}`),
    profileDependents: (id) => get(`/household/profiles/${id}/dependents`),
    setPin: (id, pin) => change("PUT", `/household/profiles/${id}/pin`, { pin }),
    clearPin: (id) => change("DELETE", `/household/profiles/${id}/pin`),
    updateUser: (id, profileId) => change("PUT", `/household/users/${id}`, { profileId }),
    deleteUser: (id) => change("DELETE", `/household/users/${id}`),
    passwordLinkFor: (id) => change("POST", `/household/users/${id}/password-link`),
    endSessions: (id) => change("DELETE", `/household/users/${id}/sessions`),
    invite: (label, profileId) => change("POST", "/household/invitations", { label, profileId }),
    reissueInvitation: (id) => change("POST", `/household/invitations/${id}/reissue`),
    revokeInvitation: (id) => change("DELETE", `/household/invitations/${id}`),
  };
}
