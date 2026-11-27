// Signed in (through the web app) as a user without the server admin right:
// who you are, a link to the web app and signing out (to sign in as someone
// else). Shown on every path while in that state.
import { createSignal } from "solid-js";
import { auth, signOut } from "../auth";
import AuthFrame from "../components/AuthFrame";
import Button from "../components/Button";
import { t, tParts } from "../i18n";
import { webHome } from "../webApp";

export default function NoAccess() {
  const [busy, setBusy] = createSignal(false);
  const name = () => {
    const s = auth();
    return s.status === "notAdmin" || s.status === "signedIn" ? s.user.username : "";
  };
  return (
    <AuthFrame title={t("noAccess.title")}>
      <div class="form">
        <p class="page-intro">{tParts("noAccess.body", { name: <strong class="text-strong">{name()}</strong> })}</p>
        <div class="form-actions">
          <a class="btn btn-primary" href={webHome} rel="external">
            {t("noAccess.toWebApp")}
          </a>
          <Button
            busy={busy()}
            onClick={() => {
              setBusy(true);
              void signOut();
            }}
          >
            {t("nav.signOut")}
          </Button>
        </div>
      </div>
    </AuthFrame>
  );
}
