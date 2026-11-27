// Who is signed in, and the calls that change it. The router's guard
// (router.tsx) sends every path to the screen that fits the state:
// setup → /setup, signedOut → /signin, mustChange → /password.
import { createSignal } from "solid-js";
import { api, ApiError, onAuthError } from "./api/client";
import { resetServerTime } from "./clock";
import { resetRatings } from "./ratings";
import { forgetQueries } from "./queries";
import { forgetSettings, loadSettings } from "./settings";
import { ensureStatus, latestStatus, resetStatus } from "./status";
import type { LoginResponse, SessionState, SessionUser, SetupResponse, Time } from "./api/types";

/** The signed-in user (GET /session); `createdAt` only where the server sent it. */
export type Me = SessionUser & { createdAt?: Time };

export type AuthState =
  | { status: "loading" }
  | { status: "setup" }
  | { status: "signedOut" }
  | { status: "mustChange"; me: Me }
  | { status: "signedIn"; me: Me; onboardingDone: boolean };

const [authSignal, setAuth] = createSignal<AuthState>({ status: "loading" });
/** The current auth state (reactive). */
export const auth = authSignal;

const [loadErrorSignal, setLoadError] = createSignal<ApiError>();

/** Why the last refreshAuth failed (server unreachable…), while still "loading". */
export const loadError = loadErrorSignal;

const [setupTakenSignal, setSetupTaken] = createSignal(false);
/**
 * True when the first start was finished by someone else while this browser
 * was on the setup screen; the sign-in screen then says so.
 */
export const setupTaken = setupTakenSignal;

/** Server name and version for the navigation; empty until loaded. */
export interface ServerInfo {
  serverName: string;
  version: string;
}

const [serverInfoSignal, setServerInfo] = createSignal<ServerInfo>({ serverName: "", version: "" });
/**
 * Server name (GET /settings) and version (GET /status) (reactive). Both
 * come from the shared requests (settings.ts, status.ts), so a page that
 * needs them too does not ask again.
 */
export const serverInfo = serverInfoSignal;

/** Shown as the server name while GET /settings fails. */
export const fallbackServerName = "Yomi";

// Which parts are known, which are being asked for, and the sign-in they
// belong to (an answer that arrives after a sign-out is dropped).
let nameLoaded = false;
let versionLoaded = false;
let nameLoading = false;
let versionLoading = false;
let serverInfoGeneration = 0;

/**
 * Loads the server name and version unless they are known or on their way.
 * Call it again after a failure (on the next page or status poll): only
 * what is still missing is asked for. While GET /settings fails the name is
 * "Yomi".
 */
export function loadServerInfo(): void {
  const gen = serverInfoGeneration;
  if (!nameLoaded && !nameLoading) {
    nameLoading = true;
    loadSettings().then(
      (s) => {
        if (gen !== serverInfoGeneration) return;
        nameLoading = false;
        // Settings saved a newer name meanwhile.
        if (nameLoaded) return;
        nameLoaded = true;
        setServerInfo((i) => ({ ...i, serverName: s.serverName }));
      },
      () => {
        if (gen !== serverInfoGeneration) return;
        nameLoading = false;
        setServerInfo((i) => ({ ...i, serverName: i.serverName || fallbackServerName }));
      },
    );
  }
  if (!versionLoaded && !versionLoading) {
    versionLoading = true;
    void ensureStatus().then(() => {
      if (gen !== serverInfoGeneration) return;
      versionLoading = false;
      // Unknown after a failed request: the next page or status poll tries again.
      const s = latestStatus();
      if (!s) return;
      versionLoaded = true;
      setServerInfo((i) => ({ ...i, version: typeof s.version === "string" ? s.version : "" }));
    });
  }
}

/** Updates the server name in the navigation (after Settings saved it). */
export function setServerName(serverName: string): void {
  nameLoaded = true;
  setServerInfo((i) => ({ ...i, serverName }));
}

/**
 * Forgets the server name, version, settings, status, kept lists, server
 * clock and rating labels (on sign-out; tests).
 */
export function forgetServerInfo(): void {
  resetStatus();
  forgetSettings();
  forgetQueries();
  resetServerTime();
  resetRatings();
  serverInfoGeneration++;
  nameLoaded = versionLoaded = nameLoading = versionLoading = false;
  setServerInfo({ serverName: "", version: "" });
}

/** Back to the state of a fresh page load: nothing known, signed-in state unknown (tests). */
export function resetAuth(): void {
  forgetServerInfo();
  setLoadError(undefined);
  setSetupTaken(false);
  setAuth({ status: "loading" });
}

// The page to return to after signing in or the forced password change,
// relative to the router base (/admin).
let remembered: string | undefined;
// Set by an explicit sign-out: the page you were on is not remembered.
let signedOutOnPurpose = false;

/** Paths of the screens before you are signed in; never remembered. */
export const publicPaths = ["/setup", "/signin", "/password"];

/**
 * Returns `path` when it is a path inside this app (relative to /admin,
 * e.g. "/libraries?x=1") worth returning to, else undefined. Rejects
 * anything that could leave the app: scheme or protocol-relative URLs,
 * backslashes, relative paths.
 */
export function safeAppPath(path: string): string | undefined {
  if (!path.startsWith("/") || path.startsWith("//") || path.includes("\\")) return undefined;
  if (/[\u0000-\u001f]/.test(path)) return undefined;
  const pathname = path.split(/[?#]/)[0];
  if (publicPaths.includes(pathname)) return undefined;
  return path;
}

/** Remembers where to go after signing in (ignored after an explicit sign-out). */
export function rememberPath(path: string): void {
  if (signedOutOnPurpose) return;
  const safe = safeAppPath(path);
  if (safe) remembered = safe;
}

/** The remembered page (or "/"), forgetting it. */
export function takeRememberedPath(): string {
  const p = remembered ?? "/";
  remembered = undefined;
  return p;
}

/** Marks onboarding done or not (the setup steps of Task 4 call this). */
export function setOnboardingDone(onboardingDone: boolean): void {
  const s = auth();
  if (s.status === "signedIn") setAuth({ ...s, onboardingDone });
}

// The client calls this for 401 admin_unauthorized and 403
// password_change_required from any request.
function handleAuthError(err: ApiError): void {
  const s = auth();
  // Still finding out (a page's prefetch answered before GET /session):
  // refreshAuth decides, e.g. "setup" rather than sign-in on a new server.
  if (s.status === "loading") return;
  if (err.status === 401) {
    if (s.status === "setup") return;
    forgetServerInfo();
    setAuth({ status: "signedOut" });
  } else if (s.status === "signedIn" || s.status === "mustChange") {
    setAuth({ status: "mustChange", me: s.me });
  }
}
onAuthError(handleAuthError);

/**
 * Finds out the state from the server in one call, GET /session: not set
 * up → "setup", no user, a user without the administrator right (or 401)
 * → signedOut, else signedIn or mustChange.
 * Any other failure stays "loading" with `loadError` set (the screen offers
 * a retry).
 */
export async function refreshAuth(): Promise<void> {
  setLoadError(undefined);
  setAuth({ status: "loading" });
  let s: SessionState;
  try {
    s = await api<SessionState>("GET", "/session");
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      setAuth({ status: "signedOut" });
      return;
    }
    setLoadError(e instanceof ApiError ? e : new ApiError(0, "internal_error", String(e)));
    return;
  }
  if (!s.setUp) setAuth({ status: "setup" });
  else if (!s.user || !s.user.isAdmin) setAuth({ status: "signedOut" });
  else if (s.user.mustChangePassword) setAuth({ status: "mustChange", me: s.user });
  else setAuth({ status: "signedIn", me: s.user, onboardingDone: s.onboardingDone });
}

/** After signing in or the forced change: GET /session for whether onboarding is done. */
async function enterSignedIn(me: Me): Promise<void> {
  const s = await api<SessionState>("GET", "/session");
  signedOutOnPurpose = false;
  setAuth({ status: "signedIn", me: { ...me, mustChangePassword: false }, onboardingDone: s.onboardingDone });
}

/** POST /login; rejects with the ApiError (invalid_credentials, rate_limited…). */
export async function signIn(username: string, password: string, stay: boolean): Promise<void> {
  const res = await api<LoginResponse>("POST", "/login", { username, password, staySignedIn: stay });
  setSetupTaken(false);
  const me: Me = { ...res.admin, isAdmin: true };
  if (res.mustChangePassword) {
    signedOutOnPurpose = false;
    setAuth({ status: "mustChange", me });
    return;
  }
  await enterSignedIn(me);
}

/** POST /logout, then signedOut (also when the call fails: the user wants out). */
export async function signOut(): Promise<void> {
  try {
    await api("POST", "/logout");
  } catch {
    // Signed out locally anyway; an expired session is already gone.
  }
  signedOutOnPurpose = true;
  remembered = undefined;
  forgetServerInfo();
  setAuth({ status: "signedOut" });
}

/** What POST /setup chooses besides the account. */
export interface SetupRegion {
  /** The admin screen's language ("nl" or "en"); also names the default household. */
  language: string;
  /** TMDB language of titles and descriptions ("de-DE"). */
  metadataLanguage: string;
  /** Omitted: the server derives it from `language`. */
  ratingCountry?: string;
}

/**
 * POST /setup: creates the first administrator and signs in (onboarding
 * pending), with the language and region chosen.
 */
export async function completeSetup(serverName: string, username: string, password: string, region: SetupRegion): Promise<void> {
  let res: SetupResponse;
  try {
    res = await api<SetupResponse>("POST", "/setup", { serverName, username, password, ...region });
  } catch (e) {
    // Someone else finished the first start meanwhile: go to sign-in.
    if (e instanceof ApiError && e.code === "already_set_up") {
      setSetupTaken(true);
      setAuth({ status: "signedOut" });
    }
    throw e;
  }
  signedOutOnPurpose = false;
  setAuth({ status: "signedIn", me: res.user, onboardingDone: false });
}

/**
 * PUT /me/password. After a forced change the state becomes signedIn; the
 * other sessions of this administrator end on the server. Once the PUT
 * succeeded it never rejects: when the follow-up GET /session fails, the whole
 * state is loaded again (the loading screen offers a retry if that fails too).
 */
export async function changePassword(currentPassword: string, newPassword: string): Promise<void> {
  await api("PUT", "/me/password", { currentPassword, newPassword });
  const s = auth();
  if (s.status !== "mustChange") return;
  try {
    await enterSignedIn(s.me);
  } catch {
    await refreshAuth();
  }
}
