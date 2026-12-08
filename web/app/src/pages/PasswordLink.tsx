// /password/:token: a manager's one-time link to set a new password; success signs in.
import { useNavigate, useParams } from "@solidjs/router";
import { createResource, createSignal, Show, type JSX } from "solid-js";
import { ApiError } from "@yomiwatch/sdk/api/errors";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Field } from "../ui/Field";
import { clearTabProfile, InvalidLink, LinkShell, MIN_PASSWORD } from "./Invitation";
import { appLink, showAppLinkHere } from "./openInApp";
import { SkeletonRows } from "../ui/Skeletons";

const isGone = (e: unknown) => e instanceof ApiError && e.code === "password_link_invalid";

export default function PasswordLink(): JSX.Element {
  const params = useParams<{ token: string }>();
  const session = useSession();
  const navigate = useNavigate();
  const [link] = createResource(
    () => params.token,
    (token): Promise<{ l?: { username: string }; error?: unknown }> =>
      session.web.passwordLink(token).then((l) => ({ l }), (error: unknown) => ({ error })),
  );
  const [password, setPassword] = createSignal("");
  const [again, setAgain] = createSignal("");
  const [error, setError] = createSignal<string | null>(null);
  const [gone, setGone] = createSignal(false);
  const [busy, setBusy] = createSignal(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (busy()) return;
    if (Array.from(password()).length < MIN_PASSWORD) {
      setError(t("errors.password_too_short"));
      return;
    }
    if (password() !== again()) {
      setError(t("links.mismatch"));
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await session.web.usePasswordLink(params.token, password());
      clearTabProfile();
      await session.afterAccountCreated();
      navigate("/", { replace: true });
    } catch (err) {
      if (isGone(err)) setGone(true);
      else setError(failureText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <LinkShell>
      <Show when={link()} fallback={<SkeletonRows />}>
        {(r) => (
          <Show
            when={r().l && !gone() ? r().l : undefined}
            fallback={<InvalidLink message={isGone(r().error) || gone() ? t("pwlink.invalid") : failureText(r().error)} />}
          >
            {(l) => (
              <>
                <header class="card-head">
                  <h1>{t("pwlink.title", { username: l().username })}</h1>
                </header>
                <Show when={showAppLinkHere()}>
                  <a class="btn btn-outline open-in-app" href={appLink("password", location.origin, params.token)}>
                    {t("links.openInApp")}
                  </a>
                </Show>
                <form class="form" onSubmit={(e) => void submit(e)}>
                  <input type="text" class="link-hidden" autocomplete="username" value={l().username} readonly tabindex="-1" aria-hidden="true" />
                  <Field
                    label={t("pwlink.new")}
                    type="password"
                    autocomplete="new-password"
                    required
                    aria-describedby="pwlink-hint"
                    value={password()}
                    onInput={(e) => setPassword(e.currentTarget.value)}
                  />
                  <p class="field-hint" id="pwlink-hint">
                    {t("links.hint")}
                  </p>
                  <Field
                    label={t("pwlink.repeat")}
                    type="password"
                    autocomplete="new-password"
                    required
                    value={again()}
                    onInput={(e) => setAgain(e.currentTarget.value)}
                  />
                  <ErrorText message={error()} />
                  <Button type="submit" disabled={busy()}>
                    {t("pwlink.submit")}
                  </Button>
                </form>
              </>
            )}
          </Show>
        )}
      </Show>
    </LinkShell>
  );
}
