// The forced password change after signing in with a temporary password.
// Every other admin API call answers 403 password_change_required until it
// is done; on success the guard returns to the remembered page.
import { signOut } from "../auth";
import AuthFrame from "../components/AuthFrame";
import { t } from "../i18n";
import { currentUsername } from "./AppPage";
import PasswordChangeForm from "./PasswordChangeForm";

export default function ForcePassword() {
  return (
    <AuthFrame title={t("forcePassword.title")} intro={t("forcePassword.intro")} wide>
      <PasswordChangeForm username={currentUsername()} currentLabel={t("forcePassword.current")} hint={t("password.hint")} />
      <div>
        <button type="button" class="link-button" onClick={() => void signOut()}>
          {t("nav.signOut")}
        </button>
      </div>
    </AuthFrame>
  );
}
