// First start, step 1 (canvas "BeheerInstellen"): server name and the first
// administrator. On success the guard moves on to /setup/library.
import { createSignal } from "solid-js";
import { completeSetup } from "../auth";
import AuthFrame from "../components/AuthFrame";
import Button from "../components/Button";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import { createAction } from "../forms";
import { errorText, lang, t } from "../i18n";
import { checkNewPassword } from "./PasswordChangeForm";

// The suggested server name (the product name; not translated).
const defaultServerName = "Yomi";

// Server errors shown at a field; others go below the form.
const fieldOf: Record<string, "serverName" | "username" | "password"> = {
  invalid_server_name: "serverName",
  invalid_username: "username",
  password_too_short: "password",
  password_too_long: "password",
};

export default function SetupAccount() {
  const [serverName, setServerName] = createSignal(defaultServerName);
  const [username, setUsername] = createSignal("");
  const [password, setPassword] = createSignal("");
  const [repeat, setRepeat] = createSignal("");
  const [checks, setChecks] = createSignal<{ password?: string; repeat?: string }>({});
  const action = createAction(completeSetup);

  const serverError = (field: string) => {
    const e = action.error();
    return e && fieldOf[e.code] === field ? errorText(e) : undefined;
  };
  const otherError = () => {
    const e = action.error();
    return e && !fieldOf[e.code] ? errorText(e) : undefined;
  };

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const c = checkNewPassword(password(), repeat());
    setChecks(c);
    if (c.password || c.repeat) return;
    void action.run(serverName().trim(), username().trim(), password(), lang());
  }

  return (
    <AuthFrame step={1} wide title={t("setup.title")} intro={t("setup.intro")} note={t("setup.note")}>
      <form class="form auth-form" onSubmit={submit} novalidate>
        <Field
          label={t("setup.serverName")}
          hint={t("setup.serverNameHint")}
          required
          maxLength={64}
          value={serverName()}
          onInput={(e) => setServerName(e.currentTarget.value)}
          error={serverError("serverName")}
        />
        <hr class="divider" />
        <Field
          label={t("setup.username")}
          hint={t("setup.usernameHint")}
          autocomplete="username"
          autocapitalize="none"
          spellcheck={false}
          required
          maxLength={32}
          value={username()}
          onInput={(e) => setUsername(e.currentTarget.value)}
          error={serverError("username")}
        />
        <Field
          label={t("setup.password")}
          hint={t("setup.passwordHint")}
          type="password"
          autocomplete="new-password"
          required
          value={password()}
          onInput={(e) => setPassword(e.currentTarget.value)}
          error={checks().password ?? serverError("password")}
        />
        <Field
          label={t("setup.repeat")}
          type="password"
          autocomplete="new-password"
          required
          value={repeat()}
          onInput={(e) => setRepeat(e.currentTarget.value)}
          error={checks().repeat}
        />
        <ErrorText reserve>{otherError()}</ErrorText>
        <Button type="submit" variant="primary" class="btn-block" busy={action.pending()}>
          {t("setup.submit")}
        </Button>
      </form>
    </AuthFrame>
  );
}
