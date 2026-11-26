// The routes (base /admin) and the auth guard around all of them.
import { Navigate, Route, Router, useLocation, useNavigate, type RouteSectionProps } from "@solidjs/router";
import { createEffect, createMemo, Match, onMount, Switch } from "solid-js";
import { auth, loadError, refreshAuth, rememberPath, takeRememberedPath, type AuthState } from "./auth";
import AuthFrame from "./components/AuthFrame";
import Button from "./components/Button";
import ErrorText from "./components/ErrorText";
import Spinner from "./components/Spinner";
import { errorText, t } from "./i18n";
import { prefetchPage } from "./queries";
import Account from "./pages/Account";
import Administrators from "./pages/Administrators";
import Devices from "./pages/Devices";
import ForcePassword from "./pages/ForcePassword";
import Libraries from "./pages/Libraries";
import Overview from "./pages/Overview";
import Profiles from "./pages/Profiles";
import SetupAccount from "./pages/SetupAccount";
import SetupAddress from "./pages/SetupAddress";
import SetupLibrary from "./pages/SetupLibrary";
import Settings from "./pages/Settings";
import SetupTv from "./pages/SetupTv";
import SignIn from "./pages/SignIn";
import Users from "./pages/Users";

/** The router base: the UI is served at /admin/. */
export const routerBase = "/admin";

// Redirect target meaning "the remembered page, else /".
const back = "back";

/**
 * Where the guard sends `path` (relative to /admin) in state `s`, or
 * undefined to show it: setup → /setup; signedOut → /signin; mustChange →
 * /password; signed in, the sign-in screens lead back to the remembered page
 * and an unfinished first start leads from / to /setup/library.
 */
export function guardTarget(s: AuthState, path: string): string | undefined {
  switch (s.status) {
    case "loading":
      return undefined;
    case "setup":
      return path === "/setup" ? undefined : "/setup";
    case "signedOut":
      return path === "/signin" ? undefined : "/signin";
    case "mustChange":
      return path === "/password" ? undefined : "/password";
    case "signedIn":
      if (path === "/setup") return s.onboardingDone ? "/" : "/setup/library";
      if (path === "/signin" || path === "/password") return back;
      if (path === "/" && !s.onboardingDone) return "/setup/library";
      return undefined;
  }
}

/** The location's path relative to the router base, without a trailing slash. */
function appPath(pathname: string): string {
  let p = pathname.startsWith(routerBase) ? pathname.slice(routerBase.length) : pathname;
  if (p.length > 1 && p.endsWith("/")) p = p.replace(/\/+$/, "");
  return p === "" ? "/" : p;
}

function Loading() {
  return (
    <AuthFrame>
      <Switch>
        <Match when={loadError()}>
          {(e) => (
            <div class="form">
              <ErrorText>{errorText(e())}</ErrorText>
              <Button variant="primary" onClick={() => void refreshAuth()}>
                {t("common.retry")}
              </Button>
            </div>
          )}
        </Match>
        <Match when={true}>
          <Spinner label />
        </Match>
      </Switch>
    </AuthFrame>
  );
}

/** The root of the router: finds out the auth state and redirects by it. */
function Guard(props: RouteSectionProps) {
  const location = useLocation();
  const navigate = useNavigate();
  const path = createMemo(() => appPath(location.pathname));
  const target = createMemo(() => guardTarget(auth(), path()));

  onMount(() => {
    // The page's lists are asked for together with GET /session, not after it.
    prefetchPage(path());
    void refreshAuth();
  });

  createEffect(() => {
    const to = target();
    if (to === undefined) return;
    if (to === "/signin" || to === "/password") rememberPath(path() + location.search);
    navigate(to === back ? takeRememberedPath() : to, { replace: true });
  });

  return (
    <Switch fallback={props.children}>
      <Match when={auth().status === "loading" || target() !== undefined}>
        <Loading />
      </Match>
    </Switch>
  );
}

/** A section of a later task: the page frame with its title for now. */

export default function AppRouter() {
  return (
    <Router base={routerBase} root={Guard}>
      <Route path="/setup" component={SetupAccount} />
      <Route path="/setup/library" component={SetupLibrary} />
      <Route path="/setup/address" component={SetupAddress} />
      <Route path="/setup/tv" component={SetupTv} />
      <Route path="/signin" component={SignIn} />
      <Route path="/password" component={ForcePassword} />
      <Route path="/" component={Overview} />
      <Route path="/libraries" component={Libraries} />
      <Route path="/profiles" component={Profiles} />
      <Route path="/users" component={Users} />
      <Route path="/administrators" component={Administrators} />
      <Route path="/devices" component={Devices} />
      <Route path="/settings" component={Settings} />
      <Route path="/account" component={Account} />
      <Route path="*" component={() => <Navigate href="/" />} />
    </Router>
  );
}
