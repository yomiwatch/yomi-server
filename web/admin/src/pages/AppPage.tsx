// The frame of every signed-in page: Layout with the navigation, the
// signed-in user, server name and version (loaded once per sign-in, retried
// on the next page or status poll while that fails).
import { createEffect, on, type JSX } from "solid-js";
import { auth, loadServerInfo, serverInfo, signOut } from "../auth";
import { latestStatus } from "../status";
import Layout from "../components/Layout";
import type { NavKey } from "../components/Nav";
import type { SettingsSection } from "../settingsSections";

/** The signed-in username ("" when not signed in). */
export function currentUsername(): string {
  const s = auth();
  return s.status === "signedIn" ? s.user.username : "";
}

/** The signed-in user's id (undefined when not signed in). */
export function currentUserId(): number | undefined {
  const s = auth();
  return s.status === "signedIn" ? s.user.id : undefined;
}

export interface AppPageProps {
  nav: NavKey;
  /** The settings page shown (sub-link in the navigation). */
  section?: SettingsSection;
  children?: JSX.Element;
}

export default function AppPage(props: AppPageProps) {
  // On every page (so after each navigation), and after each status poll:
  // loads what is still missing after a failure.
  loadServerInfo();
  createEffect(on(latestStatus, () => loadServerInfo(), { defer: true }));
  return (
    <Layout
      current={props.nav}
      currentSection={props.section}
      user={currentUsername()}
      serverName={serverInfo().serverName}
      version={serverInfo().version}
      onSignOut={() => void signOut()}
    >
      {props.children}
    </Layout>
  );
}
