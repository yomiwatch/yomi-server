// The routes (base /admin) and the auth guard around all of them.
import { Navigate, Route, Router, useLocation, useNavigate, type RouteSectionProps } from "@solidjs/router";
import { createEffect, createMemo, Match, onMount, Switch } from "solid-js";
import { auth, loadError, refreshAuth, rememberPath, takeRememberedPath, type AuthState } from "./auth";
import AuthFrame from "./components/AuthFrame";
import Button from "./components/Button";
import ErrorText from "./components/ErrorText";
import type { NavKey } from "./components/Nav";
import Spinner from "./components/Spinner";
import { errorText, t } from "./i18n";
import Account from "./pages/Account";
import AppPage from "./pages/AppPage";
import ForcePassword from "./pages/ForcePassword";
import SetupAccount from "./pages/SetupAccount";
import SignIn from "./pages/SignIn";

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

  onMount(() => void refreshAuth());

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
function Placeholder(props: { nav: Exclude<NavKey, "account"> }) {
  return (
    <AppPage nav={props.nav}>
      <header class="page-header">
        <h1>{t(`nav.${props.nav}`)}</h1>
      </header>
    </AppPage>
  );
}

/** A first-start step of a later task: the frame with its step for now. */
function SetupPlaceholder(props: { step: number; titleKey: string }) {
  return <AuthFrame step={props.step} wide title={t(props.titleKey)} />;
}

export default function AppRouter() {
  return (
    <Router base={routerBase} root={Guard}>
      <Route path="/setup" component={SetupAccount} />
      <Route path="/setup/library" component={() => <SetupPlaceholder step={2} titleKey="setup.steps.library" />} />
      <Route path="/setup/tv" component={() => <SetupPlaceholder step={3} titleKey="setup.steps.tv" />} />
      <Route path="/signin" component={SignIn} />
      <Route path="/password" component={ForcePassword} />
      <Route path="/" component={() => <Placeholder nav="overview" />} />
      <Route path="/libraries" component={() => <Placeholder nav="libraries" />} />
      <Route path="/profiles" component={() => <Placeholder nav="profiles" />} />
      <Route path="/administrators" component={() => <Placeholder nav="administrators" />} />
      <Route path="/devices" component={() => <Placeholder nav="devices" />} />
      <Route path="/settings" component={() => <Placeholder nav="settings" />} />
      <Route path="/account" component={Account} />
      <Route path="*" component={() => <Navigate href="/" />} />
    </Router>
  );
}
