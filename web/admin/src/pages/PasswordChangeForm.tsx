// The password change form of My account and the forced password change:
// current, new and repeat. Checks length and repeat before calling
// PUT /me/password; server errors appear at the field they are about.
import { createSignal, Show } from "solid-js";
import { changePassword } from "../auth";
import Button from "../components/Button";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";

/** Minimum password length (the server's rule; README `password_too_short`). */
export const minPasswordLength = 8;

/** Client-side checks of a new password and its repeat; translated errors. */
export function checkNewPassword(password: string, repeat: string): { password?: string; repeat?: string } {
  if (password.length < minPasswordLength) return { password: t("errors.password_too_short") };
  if (password !== repeat) return { repeat: t("password.mismatch") };
  return {};
}

// Server errors about the new password.
const newPasswordCodes = ["password_too_short", "password_too_long", "password_unchanged"];

export interface PasswordChangeFormProps {
  /** Signed-in username, for password managers (hidden field). */
  username: string;
  /** Label of the current password field ("Temporary password" when forced). */
  currentLabel: string;
  hint?: string;
  /** Called after a successful change (the fields are cleared). */
  onDone?: () => void;
}

export default function PasswordChangeForm(props: PasswordChangeFormProps) {
  const [current, setCurrent] = createSignal("");
  const [next, setNext] = createSignal("");
  const [repeat, setRepeat] = createSignal("");
  const [checks, setChecks] = createSignal<{ password?: string; repeat?: string }>({});
  const [done, setDone] = createSignal(false);
  const action = createAction(changePassword);

  // Server errors about a field are shown at that field, others below.
  const err = () => action.error();
  const currentError = () => (err()?.code === "invalid_credentials" ? t("password.currentWrong") : undefined);
  const newError = () => {
    const e = err();
    return e && newPasswordCodes.includes(e.code) ? errorText(e) : checks().password;
  };
  const otherError = () => {
    const e = err();
    return e && e.code !== "invalid_credentials" && !newPasswordCodes.includes(e.code) ? errorText(e) : undefined;
  };

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    setDone(false);
    const c = checkNewPassword(next(), repeat());
    setChecks(c);
    if (c.password || c.repeat) return;
    await action.run(current(), next());
    if (action.error()) return;
    setCurrent("");
    setNext("");
    setRepeat("");
    setDone(true);
    props.onDone?.();
  }

  return (
    <form class="form" onSubmit={submit} novalidate>
      {/* Not filled in by anyone: tells a password manager whose new password this is. */}
      <input type="text" name="username" autocomplete="username" value={props.username} readOnly hidden />
      {/* Autocomplete is off here like everywhere but the sign-in form (Field's default). */}
      <Field
        label={props.currentLabel}
        type="password"
        required
        value={current()}
        onInput={(e) => setCurrent(e.currentTarget.value)}
        error={currentError()}
      />
      <div class="form-row">
        <Field
          label={t("password.new")}
          type="password"
          autocomplete="new-password"
          required
          value={next()}
          onInput={(e) => setNext(e.currentTarget.value)}
          error={newError()}
        />
        <Field
          label={t("password.repeat")}
          type="password"
          autocomplete="new-password"
          required
          value={repeat()}
          onInput={(e) => setRepeat(e.currentTarget.value)}
          error={checks().repeat}
        />
      </div>
      <Show when={props.hint}>
        <p class="field-hint">{props.hint}</p>
      </Show>
      <ErrorText>{otherError()}</ErrorText>
      <div class="form-actions">
        <Button type="submit" variant="primary" busy={action.pending()}>
          {t("password.submit")}
        </Button>
        <Show when={done()}>
          <span class="success-text" role="status">
            {t("password.changed")}
          </span>
        </Show>
      </div>
    </form>
  );
}
