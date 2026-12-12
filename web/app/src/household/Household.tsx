// "Household" (/account/household): profiles, users and open
// invitations of the manager's own household. The rights are the server's and
// the page mirrors them: a manager acts only on users without the manage right
// (rows of managing users, themselves included, have no actions here), invites
// only into the own household and never sets the manage right; which libraries
// the household sees is the server administrator's.
import { A, Navigate } from "@solidjs/router";
import { createResource, createSignal, For, Show, type JSX } from "solid-js";
import type { ManagedHousehold, ManagedInvitation, ManagedProfile, ManagedUser } from "../api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Avatar } from "../ui/Avatar";
import { Badge } from "../ui/Badge";
import { Button } from "../ui/Button";
import { ConfirmDialog } from "../ui/ConfirmDialog";
import { Dialog } from "../ui/Dialog";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Meta } from "../ui/Meta";
import { InviteDialog } from "./InviteDialog";
import { ProfileDialog } from "./ProfileDialog";
import { ShareLink } from "./ShareLink";
import { UserDialog } from "./UserDialog";
import { SkeletonRows } from "../ui/Skeletons";

/** "PIN" and "Up to age 12", "No PIN": the facts of a profile row. */
function profileInfo(p: ManagedProfile): string[] {
  if (!p.hasPin && p.maxAge === null) return [t("hh.pinNone")];
  return [p.hasPin ? t("hh.pinOnly") : "", p.maxAge !== null ? t("hh.ageOnly", { age: p.maxAge }) : ""];
}

export default function Household(): JSX.Element {
  const session = useSession();
  return (
    <Show when={session.me()?.user.canManage || session.me()?.user.isAdmin} fallback={<Navigate href="/account" />}>
      <HouseholdPage />
    </Show>
  );
}

type Dialogs =
  | { kind: "profile"; profile?: ManagedProfile }
  | { kind: "user"; user: ManagedUser }
  | { kind: "invite" }
  | { kind: "revoke"; invitation: ManagedInvitation }
  | { kind: "reshare"; invitation: ManagedInvitation; url: string };

function HouseholdPage(): JSX.Element {
  const session = useSession();
  const [data, { refetch }] = createResource(() =>
    session.web.household().catch((e: unknown) => {
      session.handleAuthError(e);
      throw e;
    }),
  );
  const [dialog, setDialog] = createSignal<Dialogs | null>(null);
  const [problem, setProblem] = createSignal<string | null>(null);
  const close = () => setDialog(null);
  const reload = () => void refetch();
  // The profile choice shows the session's list: refresh that too.
  const profilesChanged = () => {
    reload();
    void session.refreshProfiles();
  };

  function userLine(u: ManagedUser, h: ManagedHousehold): string[] {
    if (u.canManage) return [t("hh.bindHousehold"), u.self ? t("hh.you") : t("hh.manager")];
    const p = u.profileId === null ? undefined : h.profiles.find((x) => x.id === u.profileId);
    return [p ? t("hh.bindProfile", { name: p.name }) : t("hh.bindHousehold")];
  }

  function invitationLine(i: ManagedInvitation, h: ManagedHousehold): string {
    const p = i.profileId === null ? undefined : h.profiles.find((x) => x.id === i.profileId);
    return p ? t("hh.bindProfile", { name: p.name }) : t("hh.bindHousehold");
  }

  async function reshare(i: ManagedInvitation) {
    setProblem(null);
    try {
      const r = await session.web.reissueInvitation(i.id);
      setDialog({ kind: "reshare", invitation: i, url: r.url });
    } catch (e) {
      if (!session.handleAuthError(e)) setProblem(failureText(e));
    }
  }

  return (
    <Show
      when={!data.error}
      fallback={
        <section class="account-page">
          <ErrorText message={failureText(data.error)} />
          <Button variant="outline" onClick={reload}>
            {t("common.retry")}
          </Button>
        </section>
      }
    >
      <Show when={data()} fallback={<SkeletonRows />}>
        {(h) => (
          <section class="account-page household">
            <header class="hh-head">
              <h1>{t("hh.title")}</h1>
            </header>
            <ErrorText message={problem()} />

            <section class="hh-section" aria-labelledby="hh-profiles">
              <div class="hh-section-head">
                <h2 id="hh-profiles">{t("hh.profiles")}</h2>
                <Button variant="outline" onClick={() => setDialog({ kind: "profile" })}>
                  {t("hh.addProfile")}
                </Button>
              </div>
              <Show
                when={h().profiles.length > 0}
                fallback={
                  <div class="hh-list hh-empty">
                    <svg width="40" height="40" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <circle cx="9" cy="8" r="3.5" />
                      <path d="M2.5 20c0-3.6 2.9-6 6.5-6s6.5 2.4 6.5 6" />
                      <path d="M16 4.7a3.5 3.5 0 0 1 0 6.6M18 14.4c2.2.7 3.5 2.6 3.5 5.6" />
                    </svg>
                    <p class="hh-empty-title">{t("hh.noProfiles")}</p>
                    <p class="hh-empty-text">{t("hh.noProfilesText")}</p>
                    <Button onClick={() => setDialog({ kind: "profile" })}>{t("hh.addProfile")}</Button>
                  </div>
                }
              >
              <ul class="hh-list">
                <For each={h().profiles}>
                  {(p) => (
                    <li class="hh-row">
                      <Avatar name={p.name} color={p.color} size="s" />
                      <div class="hh-text">
                        <span class="hh-name">{p.name}</span>
                        <Meta class="hh-info" lead="none" parts={profileInfo(p)} />
                      </div>
                      <Button variant="quiet" class="hh-act" aria-label={t("hh.editNamed", { name: p.name })} onClick={() => setDialog({ kind: "profile", profile: p })}>
                        {t("hh.edit")}
                      </Button>
                    </li>
                  )}
                </For>
              </ul>
              </Show>
            </section>

            <section class="hh-section" aria-labelledby="hh-users">
              <div class="hh-section-head">
                <h2 id="hh-users">{t("hh.users")}</h2>
                <Button onClick={() => setDialog({ kind: "invite" })}>
                  {t("hh.invite")}
                </Button>
              </div>
              <ul class="hh-list">
                <For each={h().users}>
                  {(u) => (
                    <li class="hh-row">
                      <div class="hh-text">
                        <span class="hh-name">{u.username}</span>
                        <Meta class="hh-info" lead="none" parts={userLine(u, h())} />
                      </div>
                      <Show when={u.canManage}>
                        <Badge variant="accent">{t("hh.canManage")}</Badge>
                      </Show>
                      <Show when={u.isAdmin}>
                        <Badge>{t("hh.serverAdmin")}</Badge>
                      </Show>
                      <Show when={u.self}>
                        <A class="btn btn-quiet hh-act" href="/account/password">
                          {t("hh.password")}
                        </A>
                      </Show>
                      <Show when={!u.canManage && !u.isAdmin}>
                        <Button variant="quiet" class="hh-act" aria-label={t("hh.editNamed", { name: u.username })} onClick={() => setDialog({ kind: "user", user: u })}>
                          {t("hh.edit")}
                        </Button>
                      </Show>
                    </li>
                  )}
                </For>
                {/* Open invitations sit among the users, marked as sent. */}
                <For each={h().invitations}>
                  {(i) => (
                    <li class="hh-row">
                      <div class="hh-text">
                        <span class="hh-name">{i.label}</span>
                        <span class="hh-info">{invitationLine(i, h())}</span>
                      </div>
                      <Badge>{t("hh.invitationSentChip")}</Badge>
                      <Button variant="quiet" class="hh-act" aria-label={t("hh.reshareNamed", { name: i.label })} onClick={() => void reshare(i)}>
                        {t("hh.reshare")}
                      </Button>
                      <Button variant="quiet" class="hh-act" aria-label={t("hh.revokeNamed", { name: i.label })} onClick={() => setDialog({ kind: "revoke", invitation: i })}>
                        {t("hh.revoke")}
                      </Button>
                    </li>
                  )}
                </For>
              </ul>
            </section>

            <Show when={dialog()}>
              {(d) => {
                const x = d();
                if (x.kind === "profile") return <ProfileDialog profile={x.profile} ages={h().ages} ratingSystem={h().ratingSystem} onChanged={profilesChanged} onClose={close} />;
                if (x.kind === "user") return <UserDialog user={x.user} household={h()} onChanged={reload} onClose={close} />;
                if (x.kind === "invite") return <InviteDialog household={h()} onChanged={reload} onClose={close} />;
                if (x.kind === "revoke") {
                  const inv = x.invitation;
                  return (
                    <ConfirmDialog
                      title={t("hh.revokeTitle")}
                      body={t("hh.revokeBody", { name: inv.label })}
                      confirmLabel={t("hh.revoke")}
                      danger
                      onConfirm={async () => {
                        try {
                          await session.web.revokeInvitation(inv.id);
                        } catch (e) {
                          session.handleAuthError(e);
                          throw e;
                        } finally {
                          reload();
                        }
                      }}
                      onClose={close}
                    />
                  );
                }
                return (
                  <Dialog title={t("hh.invite.title")} onClose={close}>
                    <ShareLink url={x.url} label={x.invitation.label} revocable expiresAt={x.invitation.expiresAt} onDone={close} />
                  </Dialog>
                );
              }}
            </Show>
          </section>
        )}
      </Show>
    </Show>
  );
}
