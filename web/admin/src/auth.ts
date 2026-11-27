// Who is signed in, and the calls that change it. The admin screen has no
// sign-in of its own: one account and one sign-in page, the web app's
// (/web/login). The router's guard (router.tsx) sends every path to the
// screen that fits the state: setup → /setup, notAdmin → the No access page;
// without a session the browser leaves for the web app's sign-in, and with a
// password to change for its new-password page, both returning here.
import { createSignal } from "solid-js";
import { api, ApiError, onAuthError } from "./api/client";
import { resetServerTime } from "./clock";
import { resetRatings } from "./ratings";
import { forgetQueries } from "./queries";
import { forgetSettings, loadSettings } from "./settings";
import { ensureStatus, latestStatus, resetStatus } from "./status";
import { currentAdminPath, nav, newPasswordURL, signInURL, webSignOut } from "./webApp";
import type { SessionState, SessionUser, SetupResponse } from "./api/types";

export type AuthState =
  | { status: "loading" }
  | { status: "setup" }
  | { status: "signedIn"; user: SessionUser; onboardingDone: boolean }
  /** Signed in without the server admin right. */
  | { status: "notAdmin"; user: SessionUser };

const [authSignal, setAuth] = createSignal<AuthState>({ status: "loading" });
/** The current auth state (reactive). */
export const auth = authSignal;

const [loadErrorSignal, setLoadError] = createSignal<ApiError>();

/** Why the last refreshAuth failed (server unreachable…), while still "loading". */
export const loadError = loadErrorSignal;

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
  setAuth({ status: "loading" });
}

/** Marks onboarding done or not (the setup steps call this). */
export function setOnboardingDone(onboardingDone: boolean): void {
  const s = auth();
  if (s.status === "signedIn") setAuth({ ...s, onboardingDone });
}

/**
 * Leaves for a page of the web app (sign-in, new password) that returns to
 * the page shown now. The state stays "loading" (a spinner) meanwhile.
 */
function leaveFor(url: (next: string) => string): void {
  forgetServerInfo();
  setAuth({ status: "loading" });
  nav.assign(url(currentAdminPath()));
}

// The client calls this for 401 admin_unauthorized, 403
// password_change_required and 403 admin_required from any request.
function handleAuthError(err: ApiError): void {
  const s = auth();
  // Still finding out (a page's prefetch answered before GET /session):
  // refreshAuth decides, e.g. "setup" rather than sign-in on a new server.
  if (s.status === "loading" || s.status === "setup") return;
  if (err.status === 401) leaveFor(signInURL);
  else if (err.code === "password_change_required") leaveFor(newPasswordURL);
  else if (s.status === "signedIn") {
    // The right was taken away meanwhile.
    forgetServerInfo();
    setAuth({ status: "notAdmin", user: s.user });
  }
}
onAuthError(handleAuthError);

/**
 * Finds out the state from the server in one call, GET /session: not set
 * up → "setup"; no user (or 401) → the web app's sign-in; a password to
 * change → the web app's new-password page; a user without the server
 * admin right → notAdmin; else signedIn.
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
      nav.assign(signInURL(currentAdminPath()));
      return;
    }
    setLoadError(e instanceof ApiError ? e : new ApiError(0, "internal_error", String(e)));
    return;
  }
  if (!s.setUp) setAuth({ status: "setup" });
  else if (!s.user) nav.assign(signInURL(currentAdminPath()));
  else if (s.user.mustChangePassword) nav.assign(newPasswordURL(currentAdminPath()));
  else if (!s.user.isAdmin) setAuth({ status: "notAdmin", user: s.user });
  else setAuth({ status: "signedIn", user: s.user, onboardingDone: s.onboardingDone });
}

/** Signs out through the web app (the one session) and goes to its sign-in page. */
export async function signOut(): Promise<void> {
  forgetServerInfo();
  await webSignOut();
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
 * POST /setup: creates the first user, with the server admin right, and
 * signs in (onboarding pending), with the language and region chosen.
 */
export async function completeSetup(serverName: string, username: string, password: string, region: SetupRegion): Promise<void> {
  let res: SetupResponse;
  try {
    res = await api<SetupResponse>("POST", "/setup", { serverName, username, password, ...region });
  } catch (e) {
    // Someone else finished the first start meanwhile: sign in at the web app.
    if (e instanceof ApiError && e.code === "already_set_up") nav.assign(signInURL("/admin/"));
    throw e;
  }
  setAuth({ status: "signedIn", user: res.user, onboardingDone: false });
}
