import { render } from "solid-js/web";
// Inter, bundled (no network at runtime).
import "@fontsource/inter/latin-400.css";
import "@fontsource/inter/latin-600.css";
import "./theme.css";
import "./ui/ui.css";
import "./shell/shell.css";
import "./account/account.css";
import "./pages/links.css";
import "./household/household.css";
import "./browse/browse.css";
import "./player/player.css";
import "./pwa/pwa.css";
import { createTvApi } from "@core/api/tv";
import { detectCapabilities } from "@core/caps/detect";
import { createStorage } from "@core/storage";
import App from "./App";
import { createWebApi } from "./api/web";
import { webCapsEnv } from "./player/caps";
import { listenForInstallPrompt, readInstallEnv } from "./pwa/install";
import { registerServiceWorker } from "./pwa/register";
import { createWebSession } from "./state/session";
import { askPassword } from "./ui/PasswordPrompt";

const root = document.getElementById("root");
if (!root) {
  throw new Error("#root is missing from index.html");
}
const session = createWebSession({
  web: createWebApi({ askPassword }),
  makeTv: createTvApi,
  // Per tab: a reload keeps the profile, a new tab asks again.
  tabStore: createStorage(() => sessionStorage),
  detectCaps: () => detectCapabilities(webCapsEnv()),
  // Not in dev: there is no Connect to pass through.
  navigate: import.meta.env.DEV ? undefined : (url) => location.assign(url),
  standalone: () => readInstallEnv().standalone,
});
listenForInstallPrompt();
registerServiceWorker();
void session.start();
render(() => <App session={session} />, root);
