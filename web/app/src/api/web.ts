// The web version's API: every call goes through the core's request() with
// base "" (same origin); the session is the user cookie.
import { request } from "@core/api/http";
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
  WebUser,
} from "./types";

export interface WebApi {
  serverName(): Promise<{ name: string }>;
  login(username: string, password: string, staySignedIn: boolean): Promise<{ user: WebUser }>;
  logout(): Promise<void>;
  me(): Promise<Me>;
  invitation(token: string): Promise<InvitationInfo>;
  acceptInvitation(token: string, username: string, password: string): Promise<{ user: WebUser }>;
  passwordLink(token: string): Promise<{ username: string }>;
  usePasswordLink(token: string, password: string): Promise<{ user: WebUser }>;
  changePassword(currentPassword: string, newPassword: string): Promise<void>;
  devices(): Promise<{ devices: WebDevice[] }>;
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

const W = "/api/v1/web";
const enc = encodeURIComponent;

export function createWebApi(): WebApi {
  const get = <T>(path: string) => request<T>("", W + path);
  const send = <T>(method: string, path: string, body?: unknown) => request<T>("", W + path, { method, body });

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
    devices: () => get("/devices"),
    removeDevice: (id) => send("DELETE", `/devices/${id}`),
    lockDevice: (id, lockedProfileId) => send("PUT", `/devices/${id}`, { lockedProfileId }),
    household: () => get("/household"),
    createProfile: (body) => send("POST", "/household/profiles", body),
    updateProfile: (id, body) => send("PUT", `/household/profiles/${id}`, body),
    deleteProfile: (id) => send("DELETE", `/household/profiles/${id}`),
    profileDependents: (id) => get(`/household/profiles/${id}/dependents`),
    setPin: (id, pin) => send("PUT", `/household/profiles/${id}/pin`, { pin }),
    clearPin: (id) => send("DELETE", `/household/profiles/${id}/pin`),
    updateUser: (id, profileId) => send("PUT", `/household/users/${id}`, { profileId }),
    deleteUser: (id) => send("DELETE", `/household/users/${id}`),
    passwordLinkFor: (id) => send("POST", `/household/users/${id}/password-link`),
    endSessions: (id) => send("DELETE", `/household/users/${id}/sessions`),
    invite: (label, profileId) => send("POST", "/household/invitations", { label, profileId }),
    reissueInvitation: (id) => send("POST", `/household/invitations/${id}/reissue`),
    revokeInvitation: (id) => send("DELETE", `/household/invitations/${id}`),
  };
}
