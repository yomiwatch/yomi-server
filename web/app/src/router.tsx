// The web app's routes (Dutch paths) and the guard that sends a visitor to the
// page their sign-in state allows. Later tasks replace the placeholders.
import { noteNavigation, resetNavigationCount } from "./browse/back";
import { Navigate, Route, Router, useNavigate, useSearchParams, type RouteSectionProps } from "@solidjs/router";
import { createEffect, createMemo, Match, on, Switch, type JSX } from "solid-js";
import { ApiError } from "@yomiwatch/sdk/api/errors";
import { normalizeCode } from "@yomiwatch/sdk/pairing/code";
import { createStorage, type KeyValueStore } from "@yomiwatch/sdk/storage";
import { errorText, t } from "./i18n";
import { Button } from "./ui/Button";
import AccountLayout from "./account/AccountLayout";
import Devices from "./account/Devices";
import Password from "./account/Password";
import Household from "./household/Household";
import Detail from "./browse/Detail";
import Favorites from "./browse/Favorites";
import Grid from "./browse/Grid";
import Home from "./browse/Home";
import { PlayerPage } from "./player/PlayerPage";
import Search from "./browse/Search";
import Invitation from "./pages/Invitation";
import PasswordLink from "./pages/PasswordLink";
import Profiles from "./pages/Profiles";
import { BASE, useAppLocation } from "./appPath";
import Shell from "./shell/Shell";
import SignIn from "./pages/SignIn";
import { nav, nextDestination, nextOf } from "./state/next";
import NewPassword from "./pages/NewPassword";
import { AFTER_LOGIN_KEY, useSession, type Status } from "./state/session";

const SIGN_IN = "/login";
const PROFILES = "/profiles";
const NEW_PASSWORD = "/new-password";
const PAIR = "/pair";

const tabStore = createStorage(() => sessionStorage);

const isPublic = (p: string) => p === SIGN_IN || p.startsWith("/invite/") || p.startsWith("/password/");
const isAccount = (p: string) => p === "/account" || p.startsWith("/account/");

/** Paths that need a signed-in user but no chosen profile: /account/* and /pair. */
export const noProfilePath = (pathname: string): boolean => isAccount(pathname) || pathname === PAIR;

/**
 * Where to send a visitor on `path` (pathname plus search), or undefined to show it.
 * The page a visitor could not see yet (signed out, or no profile chosen) is
 * remembered in `store` and returned once when the status is `ready`.
 */
export function guardTarget(status: Status, path: string, store: KeyValueStore = tabStore): string | { assign: string } | undefined {
  const pathname = path.split(/[?#]/)[0];
  if (status === "loading" || status === "error") return undefined;
  if (status === "signedOut") {
    if (isPublic(pathname)) return undefined;
    store.set(AFTER_LOGIN_KEY, path);
    return SIGN_IN;
  }
  // signed in from here on
  if (status === "mustChange") {
    if (pathname === NEW_PASSWORD) return undefined;
    // Keep the page the user was heading for (an admin sent here from the admin app).
    const next = nextOf(path);
    return next ? `${NEW_PASSWORD}?next=${encodeURIComponent(next)}` : NEW_PASSWORD;
  }
  if (pathname === NEW_PASSWORD || pathname === SIGN_IN) {
    // A page the visitor was sent here from (?next=): /admin/… is a full page load, /web/… a route.
    const next = nextOf(path);
    if (next) {
      const d = nextDestination(next);
      return d.app === "admin" ? { assign: d.to } : d.to;
    }
    if (pathname === NEW_PASSWORD) return status === "ready" ? "/" : PROFILES;
  }
  if (pathname === SIGN_IN || pathname === PROFILES) {
    if (status !== "ready") {
      if (pathname !== SIGN_IN) return undefined;
      // A page that needs no profile (pairing a TV from its QR code) comes back right away.
      const back = store.get(AFTER_LOGIN_KEY);
      if (back && noProfilePath(back.split(/[?#]/)[0])) {
        store.remove(AFTER_LOGIN_KEY);
        return back;
      }
      return PROFILES;
    }
    const back = store.get(AFTER_LOGIN_KEY);
    store.remove(AFTER_LOGIN_KEY);
    if (back && !isPublic(back.split(/[?#]/)[0])) return back;
    // Signed in with a profile: nothing left to choose here.
    return "/";
  }
  if (isPublic(pathname) || noProfilePath(pathname) || status === "ready") return undefined;
  // chooseProfile or pin: back here once a profile is chosen
  if (store.get(AFTER_LOGIN_KEY) === null) store.set(AFTER_LOGIN_KEY, path);
  return PROFILES;
}

function Guard(props: RouteSectionProps): JSX.Element {
  const session = useSession();
  const location = useAppLocation();
  const navigate = useNavigate();
  // A memo: guardTarget reads and clears the remembered page, so it must run once per change.
  const target = createMemo(() => guardTarget(session.status(), location.pathname + location.search));

  // Count in-app page changes, so a title page knows whether "Back" stays in the app.
  resetNavigationCount();
  let first = true;
  createEffect(
    on(
      () => location.pathname + location.search,
      () => {
        if (first) first = false;
        else noteNavigation();
      },
    ),
  );

  createEffect(() => {
    const to = target();
    if (to === undefined) return;
    if (typeof to === "object") nav.assign(to.assign);
    else navigate(to, { replace: true });
  });

  return (
    <Switch fallback={props.children}>
      <Match when={session.status() === "loading"}>
        <main aria-busy="true">{t("app.loading")}</main>
      </Match>
      <Match when={session.status() === "error" && !isPublic(location.pathname)}>
        <main class="session-error">
          <p role="alert">{failureText(session.error())}</p>
          <div class="session-error-actions">
            <Button onClick={() => void session.start()}>{t("common.retry")}</Button>
            <Button variant="outline" onClick={() => void session.signOut()}>
              {t("common.signOut")}
            </Button>
          </div>
        </main>
      </Match>
      <Match when={target() !== undefined}>{null}</Match>
    </Switch>
  );
}

function failureText(e: unknown): string {
  return e instanceof ApiError ? errorText(e.code) : t("errors.network");
}

/** /pair?code=X, the address in a TV's QR code: the pairing card with the code filled in. */
function PairLanding(): JSX.Element {
  const [params] = useSearchParams();
  const raw = params.code;
  const code = normalizeCode(typeof raw === "string" ? raw : "");
  return <Navigate href={code ? `/account/devices?code=${code}&qr=1` : "/account/devices"} />;
}

/** Stand-in for a page a later task builds. */
const placeholder = (name: string) => () => <main data-page={name} />;

export function AppRouter(): JSX.Element {
  return (
    <Router base={BASE} root={Guard}>
      <Route path="/login" component={SignIn} />
      <Route path="/new-password" component={NewPassword} />
      <Route path="/invite/:token" component={Invitation} />
      <Route path="/password/:token" component={PasswordLink} />
      <Route path="/profiles" component={Profiles} />
      <Route component={Shell}>
        <Route path="/" component={Home} />
        <Route path="/movies" component={() => <Grid kind="movie" />} />
        <Route path="/series" component={() => <Grid kind="series" />} />
        <Route path="/favorites" component={Favorites} />
        <Route path="/search" component={Search} />
        <Route path="/title/:id" component={Detail} />
      </Route>
      <Route path="/pair" component={PairLanding} />
      <Route path="/watch/:id" component={() => <PlayerPage />} />
      <Route path="/account" component={AccountLayout}>
        <Route path="/" component={() => null} />
        <Route path="/devices" component={Devices} />
        <Route path="/household" component={Household} />
        <Route path="/password" component={Password} />
      </Route>
      <Route path="*" component={placeholder("not-found")} />
    </Router>
  );
}
