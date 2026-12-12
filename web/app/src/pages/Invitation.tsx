// /invite/:token: who invited you, for which profile, and the form that
// creates the account. Reachable signed in or out; success signs in as the new user.
import { A, useNavigate, useParams } from "@solidjs/router";
import { createResource, createSignal, Show, type JSX } from "solid-js";
import { ApiError } from "@yomiwatch/sdk/api/errors";
import { createStorage } from "@yomiwatch/sdk/storage";
import { t } from "../i18n";
import type { InvitationInfo } from "../api/types";
import { PROFILE_SESSION_KEY, useSession } from "../state/session";
import { Avatar } from "../ui/Avatar";
import { Badge } from "../ui/Badge";
import { Button } from "../ui/Button";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Field } from "../ui/Field";
import { Meta } from "../ui/Meta";
import { appLink, showAppLinkHere } from "./openInApp";
import logoUrl from "../brand/yomi-logo.svg";
import { SkeletonRows } from "../ui/Skeletons";

export const MIN_PASSWORD = 10;
const DAY_MS = 24 * 3600 * 1000;

/** Whole days until `expiresAt`, at least 1 while it is still valid. */
function daysLeft(expiresAt: string): number {
  return Math.max(1, Math.ceil((Date.parse(expiresAt) - Date.now()) / DAY_MS));
}

/** Forgets the profile chosen in this tab: the new account chooses its own. */
export function clearTabProfile(): void {
  createStorage(() => sessionStorage).remove(PROFILE_SESSION_KEY);
}

export function LinkShell(props: { children: JSX.Element }): JSX.Element {
  return (
    <div class="page signin link-page">
      <div class="brand">
        <img class="logo logo-brand" src={logoUrl} alt="Yomi" />
      </div>
      <main class="card link-card">{props.children}</main>
    </div>
  );
}

export function InvalidLink(props: { message: string }): JSX.Element {
  return (
    <>
      <p class="error-text link-invalid" role="alert">
        {props.message}
      </p>
      <p class="link-foot">
        <A href="/login">{t("invite.signIn")}</A>
      </p>
    </>
  );
}

const isGone = (e: unknown, code: string) => e instanceof ApiError && e.code === code;

export default function Invitation(): JSX.Element {
  const params = useParams<{ token: string }>();
  const session = useSession();
  const navigate = useNavigate();
  const [info] = createResource(
    () => params.token,
    (token): Promise<{ i?: InvitationInfo; error?: unknown }> =>
      session.web.invitation(token).then((i) => ({ i }), (error: unknown) => ({ error })),
  );
  const [username, setUsername] = createSignal("");
  const [password, setPassword] = createSignal("");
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
    setBusy(true);
    setError(null);
    try {
      await session.web.acceptInvitation(params.token, username().trim(), password());
      clearTabProfile();
      await session.afterAccountCreated();
      navigate("/", { replace: true });
    } catch (err) {
      setPassword("");
      if (isGone(err, "invitation_invalid")) setGone(true);
      else setError(failureText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <LinkShell>
      <Show when={info()} fallback={<SkeletonRows />}>
        {(r) => (
          <Show
            when={r().i && !gone() ? r().i : undefined}
            fallback={
              <InvalidLink
                message={isGone(r().error, "invitation_invalid") || gone() ? t("invite.invalid") : failureText(r().error)}
              />
            }
          >
            {(inv) => (
              <>
                <header class="card-head">
                  <span class="kicker">{t("invite.kicker")}</span>
                  <h1>{t("invite.title", { invitedBy: inv().invitedBy })}</h1>
                  <p>
                    {t(inv().profile ? "invite.lead.profile" : "invite.lead.household", { serverName: inv().serverName })}
                  </p>
                </header>
                <div class="who">
                  <Avatar name={inv().profile?.name ?? inv().household?.name ?? inv().newHouseholdName} color={inv().profile?.color ?? "amber"} size="s" />
                  <div class="who-text">
                    <span class="who-name">
                      {inv().profile ? t("invite.profile", { name: inv().profile!.name }) : t("invite.wholeHousehold")}
                    </span>
                    <Meta
                      class="who-sub"
                      lead="none"
                      parts={[
                        t("invite.household", { name: inv().household?.name ?? inv().newHouseholdName }),
                        inv().profile?.hasPin && <Badge>{t("invite.withPin")}</Badge>,
                      ]}
                    />
                  </div>
                </div>
                <Show when={showAppLinkHere()}>
                  <a class="btn btn-outline open-in-app" href={appLink("invite", location.origin, params.token)}>
                    {t("links.openInApp")}
                  </a>
                </Show>
                <form class="form" onSubmit={(e) => void submit(e)}>
                  <Field
                    label={t("invite.username")}
                    autocomplete="username"
                    autocapitalize="none"
                    spellcheck={false}
                    required
                    value={username()}
                    onInput={(e) => setUsername(e.currentTarget.value)}
                  />
                  <Field
                    label={t("invite.password")}
                    type="password"
                    autocomplete="new-password"
                    required
                    aria-describedby="invite-hint"
                    value={password()}
                    onInput={(e) => setPassword(e.currentTarget.value)}
                  />
                  <p class="field-hint" id="invite-hint">
                    {t("links.hint")}
                  </p>
                  <ErrorText message={error()} />
                  <Button type="submit" disabled={busy()}>
                    {t("invite.submit")}
                  </Button>
                </form>
                <p class="link-foot">
                  {t("invite.valid", { count: daysLeft(inv().expiresAt) })} {t("invite.haveAccount")}{" "}
                  <A href="/login">{t("invite.signIn")}</A>.
                </p>
              </>
            )}
          </Show>
        )}
      </Show>
    </LinkShell>
  );
}
