// The frame of every signed-in page: Layout with the navigation, the
// signed-in user, server name and version (loaded once per sign-in).
import { type JSX } from "solid-js";
import { auth, loadServerInfo, serverInfo, signOut } from "../auth";
import Layout from "../components/Layout";
import type { NavKey } from "../components/Nav";

/** The signed-in username ("" when not signed in). */
export function currentUsername(): string {
  const s = auth();
  return s.status === "signedIn" || s.status === "mustChange" ? s.me.username : "";
}

export interface AppPageProps {
  nav: NavKey;
  children?: JSX.Element;
}

export default function AppPage(props: AppPageProps) {
  loadServerInfo();
  return (
    <Layout
      current={props.nav}
      user={currentUsername()}
      serverName={serverInfo().serverName}
      version={serverInfo().version}
      onSignOut={() => void signOut()}
    >
      {props.children}
    </Layout>
  );
}
