// The web app's sign-in state: the user (cookie session, `me()`), the server's
// profiles, and the chosen profile's session token (`ys_…`). The token lives in
// memory and in this tab's sessionStorage only, so a reload keeps the profile
// and a new tab asks again.
import { createContext, createSignal, useContext } from "solid-js";
import { ApiError } from "@core/api/errors";
import type { createTvApi, TvApi } from "@core/api/tv";
import type { Capabilities, Profile, ServerInfo } from "@core/api/types";
import type { KeyValueStore } from "@core/storage";
import type { Me } from "../api/types";
import type { WebApi } from "../api/web";
import { rememberTarget } from "../pwa/remember";
import { noProfilePath } from "../router";
import { safeNext } from "./next";

export type Status = "loading" | "signedOut" | "mustChange" | "chooseProfile" | "pin" | "ready" | "error";

export interface SessionDeps {
  web: WebApi;
  makeTv: typeof createTvApi;
  tabStore: KeyValueStore;
  detectCaps: () => Promise<Capabilities>;
  /** Opens a URL in this tab (location.assign). Absent (tests, dev): no pass through Yomi Connect. */
  navigate?: (url: string) => void;
  standalone?: () => boolean;
}

export interface WebSession {
  status(): Status;
  me(): Me | null;
  server(): ServerInfo | null;
  profile(): Profile | null;
  /** The profile waiting for its PIN (status "pin"). */
  pinFor(): Profile | null;
  tv: TvApi;
  web: WebApi;
  error(): unknown;
  start(): Promise<void>;
  /** Rejects with ApiError on failure (invalid_credentials, rate_limited …). */
  signIn(username: string, password: string, stay: boolean): Promise<void>;
  /** After accepting an invitation or using a password link: as start(), marks freshLogin. */
  afterAccountCreated(): Promise<void>;
  /** True after signIn/afterAccountCreated in this page load; false after a reload. */
  freshLogin(): boolean;
  /** Returns freshLogin() and clears it: whoever acts on a fresh login (the install sheet) does so once. */
  consumeFreshLogin(): boolean;
  signOut(): Promise<void>;
  /** No PIN: select it. PIN: status "pin". */
  choose(p: Profile): Promise<void>;
  /** Rejects with ApiError (wrong_pin …) and stays "pin". */
  enterPin(pin: string): Promise<void>;
  /** Drops the profile session: status "chooseProfile". */
  switchProfile(): void;
  /**
   * Reloads the server's profiles (after the household's manager changed
   * them). A failure keeps the old list; unauthorized signs out.
   */
  refreshProfiles(): Promise<void>;
  /** Routes a failed request by code; true when it changed the status. */
  handleAuthError(e: unknown): boolean;
}

/** sessionStorage key (prefixed "yomi." by createStorage). */
export const PROFILE_SESSION_KEY = "profileSession";
/** The page to return to after sign-in (see router.tsx). */
export const AFTER_LOGIN_KEY = "afterLogin";
/** Set while the page is away at Yomi Connect after a fresh sign-in; start() turns it back into freshLogin. */
export const FRESH_LOGIN_PENDING_KEY = "freshLoginPending";

interface StoredSession {
  userId: number;
  profile: Profile;
  token: string;
}

function readStored(store: KeyValueStore): StoredSession | null {
  const raw = store.get(PROFILE_SESSION_KEY);
  if (!raw) return null;
  try {
    const v = JSON.parse(raw) as StoredSession;
    if (typeof v?.userId === "number" && typeof v.token === "string" && typeof v.profile?.id === "number") return v;
  } catch {
    /* corrupt: treated as absent */
  }
  return null;
}

const hasCode = (e: unknown, code: string) => e instanceof ApiError && e.code === code;

export function createWebSession(deps: SessionDeps): WebSession {
  const { web, tabStore } = deps;
  const [status, setStatus] = createSignal<Status>("loading");
  const [me, setMe] = createSignal<Me | null>(null);
  const [server, setServer] = createSignal<ServerInfo | null>(null);
  const [profile, setProfile] = createSignal<Profile | null>(null);
  const [pinFor, setPinFor] = createSignal<Profile | null>(null);
  const [error, setError] = createSignal<unknown>(null);
  const [freshLogin, setFreshLogin] = createSignal(false);

  let token: string | null = null;
  // Each start() gets a number; an older run that finishes late changes nothing.
  let run = 0;
  let rechecking = false;

  const raw = deps.makeTv("", { device: () => null, session: () => token });

  // Errors from the cookie-device routes: there `unauthorized` means the user
  // session is gone. Everywhere else it means the profile session is.
  const deviceErrors = new WeakSet<object>();
  const viaCookie =
    <A extends unknown[], R>(f: (...a: A) => Promise<R>) =>
    (...a: A): Promise<R> =>
      f(...a).catch((e: unknown) => {
        if (e instanceof Error) deviceErrors.add(e);
        throw e;
      });
  const tv: TvApi = {
    ...raw,
    server: viaCookie(raw.server),
    selectProfile: viaCookie(raw.selectProfile),
    putCapabilities: viaCookie(raw.putCapabilities),
  };

  function dropProfile() {
    token = null;
    tabStore.remove(PROFILE_SESSION_KEY);
    setProfile(null);
    setPinFor(null);
  }

  function signedOut() {
    run++;
    dropProfile();
    setMe(null);
    setServer(null);
    setFreshLogin(false);
    setStatus("signedOut");
  }

  function activate(p: Profile, t: string) {
    token = t;
    const user = me();
    if (user) tabStore.set(PROFILE_SESSION_KEY, JSON.stringify({ userId: user.user.id, profile: p, token: t }));
    setPinFor(null);
    setProfile(p);
    setStatus("ready");
  }

  function fail(e: unknown) {
    setError(e);
    setStatus("error");
  }

  async function start(): Promise<void> {
    const mine = ++run;
    const current = () => mine === run;
    setStatus("loading");
    setError(null);
    if (tabStore.get(FRESH_LOGIN_PENDING_KEY) !== null) {
      tabStore.remove(FRESH_LOGIN_PENDING_KEY);
      setFreshLogin(true);
    }
    try {
      const m = await web.me();
      if (!current()) return;
      setMe(m);
      if (m.user.mustChangePassword) {
        // Every other request is refused (403) until the temporary password is replaced.
        dropProfile();
        setServer(null);
        setStatus("mustChange");
        return;
      }
      const info = await tv.server();
      if (!current()) return;
      setServer(info);
      void deps
        .detectCaps()
        .then((c) => tv.putCapabilities(c))
        .catch(() => {});

      const stored = readStored(tabStore);
      const still = stored && stored.userId === m.user.id && info.profiles.find((p) => p.id === stored.profile.id);
      if (stored && still) {
        activate(still, stored.token);
        return;
      }
      dropProfile();

      const only = info.profiles.length === 1 ? info.profiles[0] : null;
      if (only && only.hasPin) {
        setPinFor(only);
        setStatus("pin");
      } else if (only) {
        const { sessionToken } = await tv.selectProfile(only.id);
        if (current()) activate(only, sessionToken);
      } else {
        setStatus("chooseProfile");
      }
    } catch (e) {
      if (!current()) return;
      // Every request here is a cookie request: unauthorized means signed out.
      if (hasCode(e, "unauthorized")) signedOut();
      else if (!handleAuthError(e)) fail(e);
    }
  }

  /** After a fresh sign-in: once through Yomi Connect's /remember, then back to where the user was going. */
  async function rememberAtConnect(afterLogin: string | null): Promise<void> {
    const navigate = deps.navigate;
    if (!navigate || status() === "signedOut" || status() === "error" || status() === "mustChange") return;
    // A ?next= wins: the router sends the user there, not through Yomi Connect.
    if (safeNext(new URLSearchParams(location.search).get("next"))) return;
    try {
      const { name, rememberUrl } = await web.serverName();
      const back = afterLogin && afterLogin.startsWith("/") && noProfilePath(afterLogin.split(/[?#]/)[0]) ? afterLogin : "/";
      const target = rememberTarget({
        rememberUrl,
        origin: location.origin,
        serverName: name,
        back,
        standalone: deps.standalone?.() ?? false,
        dev: false, // dev builds get no navigate (main.tsx)
      });
      if (!target) return;
      tabStore.set(FRESH_LOGIN_PENDING_KEY, "1");
      navigate(target);
    } catch {
      /* Connect is a nicety: never block the sign-in */
    }
  }

  function handleAuthError(e: unknown): boolean {
    if (hasCode(e, "user_unauthorized") || (hasCode(e, "unauthorized") && deviceErrors.has(e as object))) {
      signedOut();
      return true;
    }
    if (hasCode(e, "unauthorized") && status() !== "signedOut") {
      dropProfile();
      if (!rechecking) {
        rechecking = true;
        void start().finally(() => (rechecking = false));
      }
      return true;
    }
    return false;
  }

  async function choose(p: Profile): Promise<void> {
    if (p.hasPin) {
      setPinFor(p);
      setStatus("pin");
      return;
    }
    try {
      const { sessionToken } = await tv.selectProfile(p.id);
      activate(p, sessionToken);
    } catch (e) {
      handleAuthError(e);
      throw e;
    }
  }

  async function enterPin(pin: string): Promise<void> {
    const p = pinFor();
    if (!p) throw new Error("enterPin without a profile waiting for its PIN");
    try {
      const { sessionToken } = await tv.selectProfile(p.id, pin);
      activate(p, sessionToken);
    } catch (e) {
      handleAuthError(e);
      throw e;
    }
  }

  return {
    status,
    me,
    server,
    profile,
    pinFor,
    tv,
    web,
    error,
    start,
    freshLogin,
    consumeFreshLogin() {
      const was = freshLogin();
      if (was) setFreshLogin(false);
      return was;
    },
    handleAuthError,
    choose,
    enterPin,
    async signIn(username, password, stay) {
      await web.login(username, password, stay);
      setFreshLogin(true);
      const afterLogin = tabStore.get(AFTER_LOGIN_KEY);
      await start();
      await rememberAtConnect(afterLogin);
    },
    async afterAccountCreated() {
      setFreshLogin(true);
      const afterLogin = tabStore.get(AFTER_LOGIN_KEY);
      await start();
      await rememberAtConnect(afterLogin);
    },
    async signOut() {
      try {
        await web.logout();
      } catch {
        /* the cookie may already be gone; sign out here regardless */
      }
      signedOut();
      // After signedOut(): the router remembers the page it is on when the status
      // changes, and that page is the one the next person must not land on.
      tabStore.remove(AFTER_LOGIN_KEY);
    },
    switchProfile() {
      dropProfile();
      setStatus("chooseProfile");
    },
    async refreshProfiles() {
      const mine = run;
      try {
        const info = await tv.server();
        if (mine === run) setServer(info);
      } catch (e) {
        if (mine === run) handleAuthError(e);
      }
    },
  };
}

export const SessionContext = createContext<WebSession>();

export function useSession(): WebSession {
  const s = useContext(SessionContext);
  if (!s) throw new Error("useSession outside <SessionContext.Provider>");
  return s;
}
