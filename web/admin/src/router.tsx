// The routes (base /admin) and the auth guard around all of them.
import { Navigate, Route, Router, useLocation, useNavigate, type RouteSectionProps } from "@solidjs/router";
import { createEffect, createMemo, Match, onMount, Switch } from "solid-js";
import { auth, loadError, refreshAuth, type AuthState } from "./auth";
import AuthFrame from "./components/AuthFrame";
import Button from "./components/Button";
import ErrorText from "./components/ErrorText";
import Spinner from "./components/Spinner";
import { errorText, t } from "./i18n";
import { prefetchPage } from "./queries";
import Movies from "./pages/Movies";
import Series from "./pages/Series";
import Title from "./pages/Title";
import Devices from "./pages/Devices";
import Libraries from "./pages/Libraries";
import NoAccess from "./pages/NoAccess";
import Overview from "./pages/Overview";
import Profiles from "./pages/Profiles";
import SetupAccount from "./pages/SetupAccount";
import SetupAddress from "./pages/SetupAddress";
import SetupLanguages from "./pages/SetupLanguages";
import SetupLibrary from "./pages/SetupLibrary";
import SettingsGeneral from "./pages/settings/General";
import SettingsMetadata from "./pages/settings/Metadata";
import SettingsNetwork from "./pages/settings/Network";
import SettingsProviders from "./pages/settings/Providers";
import SettingsSegments from "./pages/settings/Segments";
import SettingsSubtitles from "./pages/settings/Subtitles";
import SettingsTranscoding from "./pages/settings/Transcoding";
import Users from "./pages/Users";

/** The router base: the UI is served at /admin/. */
export const routerBase = "/admin";

/**
 * Where the guard sends `path` (relative to /admin) in state `s`, or
 * undefined to show it: setup → /setup; signed in, an unfinished first start
 * leads from / to /setup/library. Without a session there is no page here:
 * auth.ts sends the browser to the web app's sign-in. notAdmin shows the
 * No access page on every path.
 */
export function guardTarget(s: AuthState, path: string): string | undefined {
  switch (s.status) {
    case "loading":
    case "notAdmin":
      return undefined;
    case "setup":
      return path === "/setup" ? undefined : "/setup";
    case "signedIn":
      if (path === "/setup") return s.onboardingDone ? "/" : "/setup/library";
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

/**
 * While GET /session is on its way: an empty screen whose spinner fades in
 * only after a moment (components.css), so a quick reload does not flash a
 * card that looks like a sign-in page. A failure shows the card with a retry.
 */
function Loading() {
  return (
    <Switch>
      <Match when={loadError()}>
        {(e) => (
          <AuthFrame>
            <div class="form">
              <ErrorText>{errorText(e())}</ErrorText>
              <Button variant="primary" onClick={() => void refreshAuth()}>
                {t("common.retry")}
              </Button>
            </div>
          </AuthFrame>
        )}
      </Match>
      <Match when={true}>
        <main id="main" class="boot-loading">
          <Spinner size={28} label />
        </main>
      </Match>
    </Switch>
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
    navigate(to, { replace: true });
  });

  return (
    <Switch fallback={props.children}>
      <Match when={auth().status === "loading" || target() !== undefined}>
        <Loading />
      </Match>
      <Match when={auth().status === "notAdmin"}>
        <NoAccess />
      </Match>
    </Switch>
  );
}

export default function AppRouter() {
  return (
    <Router base={routerBase} root={Guard}>
      <Route path="/setup" component={SetupAccount} />
      <Route path="/setup/languages" component={SetupLanguages} />
      <Route path="/setup/library" component={SetupLibrary} />
      <Route path="/setup/address" component={SetupAddress} />
      <Route path="/" component={Overview} />
      <Route path="/movies" component={Movies} />
      <Route path="/series" component={Series} />
      <Route path="/titles/:id" component={Title} />
      <Route path="/libraries" component={Libraries} />
      <Route path="/profiles" component={Profiles} />
      <Route path="/users" component={Users} />
      <Route path="/devices" component={Devices} />
      <Route path="/settings/general" component={SettingsGeneral} />
      <Route path="/settings/providers" component={SettingsProviders} />
      <Route path="/settings/metadata" component={SettingsMetadata} />
      <Route path="/settings/subtitles" component={SettingsSubtitles} />
      <Route path="/settings/segments" component={SettingsSegments} />
      <Route path="/settings/transcoding" component={SettingsTranscoding} />
      <Route path="/settings/network" component={SettingsNetwork} />
      <Route path={["/settings", "/settings/*"]} component={() => <Navigate href="/settings/general" />} />
      <Route path="*" component={() => <Navigate href="/" />} />
    </Router>
  );
}
