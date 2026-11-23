// Sign-in (canvas "BeheerInloggen"). On success the guard moves on to the
// remembered page, or to the forced password change. When someone else
// finished the first start meanwhile, a notice says so.
import { createSignal, createUniqueId, Show } from "solid-js";
import { setupTaken, signIn } from "../auth";
import AuthFrame from "../components/AuthFrame";
import Button from "../components/Button";
import Field from "../components/Field";
import Icon from "../components/Icon";
import { createAction } from "../forms";
import { errorText, t, tParts } from "../i18n";

export default function SignIn() {
  const [username, setUsername] = createSignal("");
  const [password, setPassword] = createSignal("");
  const [stay, setStay] = createSignal(true);
  const action = createAction(signIn);
  const stayId = createUniqueId();

  function submit(e: SubmitEvent) {
    e.preventDefault();
    void action.run(username().trim(), password(), stay());
  }

  return (
    <AuthFrame title={t("signIn.title")} intro={t("signIn.intro")}>
      <Show when={setupTaken()}>
        <p class="notice">
          <Icon name="alert" size={18} />
          <span>{t("signIn.alreadySetUp")}</span>
        </p>
      </Show>
      <form class="form auth-form" onSubmit={submit}>
        <Field
          label={t("signIn.username")}
          autocomplete="username"
          autocapitalize="none"
          spellcheck={false}
          required
          value={username()}
          onInput={(e) => setUsername(e.currentTarget.value)}
        />
        <Field
          label={t("signIn.password")}
          type="password"
          autocomplete="current-password"
          required
          value={password()}
          onInput={(e) => setPassword(e.currentTarget.value)}
          error={action.error() && errorText(action.error()!)}
        />
        <div class="checkbox-row">
          <input id={stayId} type="checkbox" checked={stay()} onChange={(e) => setStay(e.currentTarget.checked)} />
          <label for={stayId}>{t("signIn.stay")}</label>
        </div>
        <Button type="submit" variant="primary" class="btn-block" busy={action.pending()}>
          {t("signIn.submit")}
        </Button>
      </form>
      <details class="disclosure">
        <summary>{t("signIn.forgot")}</summary>
        <p>{tParts("signIn.forgotBody", { command: <code>{t("signIn.forgotCommand")}</code> })}</p>
        <p>{t("signIn.forgotUpgrade")}</p>
      </details>
    </AuthFrame>
  );
}
