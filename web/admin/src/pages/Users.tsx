// Users: the watcher
// accounts, grouped by household with the libraries it sees. A row shows
// the avatar, the username, whether it is one profile or the whole
// household, the last activity, a badge when sign-ins are blocked, the
// "Manage household" and "Server admin" switches (only for a whole
// household; your own server admin right can't be changed here), "Change",
// "Password link" and "Delete". Open invitations sit in their household (a new
// household gets a section of its own) with "Invitation open, N days left", "Share
// link again" and "Withdraw". The links come from the server (address_not_set
// without an address: a link to Settings).
import { createSignal, For, onMount, Show } from "solid-js";
import { api, toApiError, type ApiError } from "../api/client";
import type { Household, Invitation, InvitationCreated, Library, Profile, ReissuedLink, ShareLink, User } from "../api/types";
import AddressNotSet from "../components/AddressNotSet";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import ErrorText from "../components/ErrorText";
import LoadError from "../components/LoadError";
import Meta from "../components/Meta";
import PageLoading from "../components/PageLoading";
import Switch from "../components/Switch";
import { serverNow } from "../clock";
import InviteDialog from "../dialogs/InviteDialog";
import ShareLinkDialog from "../dialogs/ShareLinkDialog";
import UserDialog from "../dialogs/UserDialog";
import { libraryNamer, relativeTime } from "../events";
import { createAction } from "../forms";
import { errorText, t, tParts } from "../i18n";
import { cachedQuery, fetchQuery, registerPrefetch } from "../queries";
import AppPage, { currentUserId } from "./AppPage";

interface Data {
  users: User[];
  invitations: Invitation[];
  households: Household[];
  profiles: Profile[];
  libraries: Library[];
}

const dayMs = 86_400_000;

registerPrefetch("/users", ["/users", "/invitations", "/households", "/profiles", "/libraries"]);

/** The lists kept from an earlier visit, if all are. */
function cachedData(): Data | undefined {
  const users = cachedQuery<{ users: User[] }>("/users");
  const invitations = cachedQuery<{ invitations: Invitation[] }>("/invitations");
  const households = cachedQuery<Household[]>("/households");
  const profiles = cachedQuery<Profile[]>("/profiles");
  const libraries = cachedQuery<Library[]>("/libraries");
  return users && invitations && households && profiles && libraries
    ? { users: users.users, invitations: invitations.invitations, households, profiles, libraries }
    : undefined;
}

/** What is shared in the link dialog. */
interface Sharing {
  kind: "invite" | "password";
  name: string;
  url: string;
  expiresAt: string;
}

export default function Users() {
  const [data, setData] = createSignal<Data | undefined>(cachedData());
  const [loadError, setLoadError] = createSignal<ApiError>();
  const [inviting, setInviting] = createSignal(false);
  const [editing, setEditing] = createSignal<User>();
  const [sharing, setSharing] = createSignal<Sharing>();
  const [deleting, setDeleting] = createSignal<User>();
  const [revoking, setRevoking] = createSignal<Invitation>();
  // Only the answer to the latest load counts.
  let seq = 0;

  async function load() {
    const n = ++seq;
    try {
      const [users, invitations, households, profiles, libraries] = await Promise.all([
        fetchQuery<{ users: User[] }>("/users"),
        fetchQuery<{ invitations: Invitation[] }>("/invitations"),
        fetchQuery<Household[]>("/households"),
        fetchQuery<Profile[]>("/profiles"),
        fetchQuery<Library[]>("/libraries"),
      ]);
      if (n !== seq) return;
      setData({ users: users.users, invitations: invitations.invitations, households, profiles, libraries });
      setLoadError(undefined);
    } catch (e) {
      if (n === seq) setLoadError(toApiError(e));
    }
  }
  onMount(() => void load());

  const users = () => data()?.users ?? [];
  const invitations = () => data()?.invitations ?? [];
  const households = () => data()?.households ?? [];
  const profiles = () => data()?.profiles ?? [];
  const libraries = () => data()?.libraries ?? [];
  const libraryName = () => libraryNamer(libraries());

  /** What a household sees: "Sees: Movies, Series". */
  const sees = (ids: number[]) => {
    const names = ids.map((id) => libraryName()(id));
    return names.length > 0 ? t("users.sees", { libraries: names.join(t("common.listSeparator")) }) : t("users.seesNone");
  };

  const accessText = (profileId: number | null) => {
    if (profileId === null) return t("users.wholeHousehold");
    const p = profiles().find((x) => x.id === profileId);
    return p ? t("users.profileNamed", { name: p.name }) : t("users.profileGone");
  };

  // The switch and the links: one at a time, their failure shown under the header.
  const act = createAction(async (fn: () => Promise<unknown>) => {
    await fn();
    return true;
  });
  const removeUser = createAction((u: User) => api("DELETE", `/users/${u.id}`).then(() => true));
  const revokeInvitation = createAction((i: Invitation) => api("DELETE", `/invitations/${i.id}`).then(() => true));

  function toggleManage(u: User, canManage: boolean) {
    void act
      .run(() => api("PUT", `/users/${u.id}`, { householdId: u.householdId, profileId: u.profileId, canManage }))
      .then((ok) => {
        if (ok) void load();
      });
  }
  function toggleAdmin(u: User, isAdmin: boolean) {
    void act.run(() => api<User>("PUT", `/users/${u.id}/admin`, { isAdmin })).then((ok) => {
      if (ok) void load();
    });
  }
  function passwordLink(u: User) {
    void act.run(async () => {
      const link = await api<ShareLink>("POST", `/users/${u.id}/password-link`);
      setSharing({ kind: "password", name: u.username, url: link.url, expiresAt: link.expiresAt });
    });
  }
  function reshare(i: Invitation) {
    void act.run(async () => {
      const link = await api<ReissuedLink>("POST", `/invitations/${i.id}/reissue`);
      // A reissue keeps the invitation's expiry.
      setSharing({ kind: "invite", name: i.label, url: link.url, expiresAt: i.expiresAt });
    });
  }
  function created(made: InvitationCreated) {
    setInviting(false);
    setSharing({ kind: "invite", name: made.invitation.label, url: made.url, expiresAt: made.invitation.expiresAt });
    void load();
  }

  const lastActive = (u: User) =>
    u.lastLoginAt ? t("users.lastActive", { when: relativeTime(u.lastLoginAt, serverNow()) }) : t("users.neverActive");
  const daysLeft = (i: Invitation) => Math.max(1, Math.ceil((Date.parse(i.expiresAt) - serverNow()) / dayMs));

  function UserRow(props: { user: User }) {
    const u = () => props.user;
    return (
      <li class="row user-row">
        <span class="profile-avatar user-avatar" aria-hidden="true">
          {u().username.charAt(0).toUpperCase()}
        </span>
        <span class="row-main">
          <span class="row-title">
            <span class="row-title-name">{u().username}</span>
            <Show when={u().locked}>
              <span class="status-badge">{t("users.blocked")}</span>
            </Show>
          </span>
          <Meta class="row-sub" parts={[accessText(u().profileId), lastActive(u())]} />
        </span>
        <span class="user-manage">
          <Switch
            checked={u().canManage}
            disabled={u().profileId !== null || u().id === currentUserId() || act.pending()}
            label={t("users.manageNamed", { name: u().username })}
            onChange={(on) => toggleManage(u(), on)}
          />
          <span aria-hidden="true">{t("users.manage")}</span>
        </span>
        <span class="user-manage">
          <Switch
            checked={u().isAdmin}
            disabled={u().profileId !== null || u().id === currentUserId() || act.pending()}
            label={t("users.adminNamed", { name: u().username })}
            onChange={(on) => toggleAdmin(u(), on)}
          />
          <span aria-hidden="true">{t("users.admin")}</span>
        </span>
        <span class="row-actions">
          <Button size="sm" aria-label={t("users.changeNamed", { name: u().username })} onClick={() => setEditing(u())}>
            {t("users.change")}
          </Button>
          <Button size="sm" aria-label={t("users.passwordLinkNamed", { name: u().username })} onClick={() => passwordLink(u())}>
            {t("users.passwordLink")}
          </Button>
          <Button size="sm" variant="danger" aria-label={t("users.deleteNamed", { name: u().username })} onClick={() => setDeleting(u())}>
            {t("common.delete")}
          </Button>
        </span>
      </li>
    );
  }

  function InvitationRow(props: { invitation: Invitation }) {
    const i = () => props.invitation;
    return (
      <li class="row user-row">
        <span class="profile-avatar user-avatar" aria-hidden="true">
          {i().label.charAt(0).toUpperCase()}
        </span>
        <span class="row-main">
          <span class="row-title">
            <span class="row-title-name">{i().label}</span>
            <span class="status-badge status-badge-open">{t("users.invitationOpen", { count: daysLeft(i()) })}</span>
          </span>
          <Meta
            class="row-sub"
            parts={[accessText(i().profileId), i().createdBy ? t("users.invitedBy", { name: i().createdBy! }) : undefined]}
          />
        </span>
        <span class="user-manage">
          <Switch checked={i().canManage} disabled label={t("users.manageNamed", { name: i().label })} onChange={() => {}} />
          <span aria-hidden="true">{t("users.manage")}</span>
        </span>
        <span class="row-actions">
          <Button size="sm" aria-label={t("users.reshareNamed", { name: i().label })} onClick={() => reshare(i())}>
            {t("users.reshare")}
          </Button>
          <Button size="sm" variant="danger" aria-label={t("users.revokeNamed", { name: i().label })} onClick={() => setRevoking(i())}>
            {t("users.revoke")}
          </Button>
        </span>
      </li>
    );
  }

  /** A household (or a household an invitation will make) with its rows. */
  function Group(props: { id: string; title: string; note: string[]; users: User[]; invitations: Invitation[]; empty: string }) {
    return (
      <section class="household" aria-labelledby={props.id}>
        <div class="household-head">
          <h2 id={props.id}>{props.title}</h2>
          <span class="household-counts">
            <Meta parts={props.note} />
          </span>
        </div>
        <Show when={props.users.length + props.invitations.length > 0} fallback={<p class="card-list profiles-empty">{props.empty}</p>}>
          <ul class="card-list">
            <For each={props.users}>{(u) => <UserRow user={u} />}</For>
            <For each={props.invitations}>{(i) => <InvitationRow invitation={i} />}</For>
          </ul>
        </Show>
      </section>
    );
  }

  const newHouseholdInvitations = () => invitations().filter((i) => i.householdId === null);

  return (
    <AppPage nav="users">
      <header class="page-header">
        <div class="page-header-text">
          <h1>{t("nav.users")}</h1>
          <p class="page-intro">{tParts("users.intro", { admin: <strong class="text-strong">{t("users.admin")}</strong> })}</p>
        </div>
        <div class="row-actions">
          <Button variant="primary" disabled={!data()} onClick={() => setInviting(true)}>
            {t("users.invite")}
          </Button>
        </div>
      </header>

      <LoadError
        error={loadError()}
        stale={data() !== undefined}
        onRetry={() => {
          setLoadError(undefined);
          void load();
        }}
      />
      <Show when={!data() && !loadError()}>
        <PageLoading />
      </Show>
      <Show when={act.error()}>
        {(e) => (
          <Show when={e().code === "address_not_set"} fallback={<ErrorText>{errorText(e())}</ErrorText>}>
            <AddressNotSet />
          </Show>
        )}
      </Show>

      <Show when={data()}>
        <Show when={users().length + invitations().length > 0} fallback={<p class="card-list profiles-empty">{t("users.empty")}</p>}>
          <For each={households().map((h) => h.id)}>
            {(id) => (
              <Show when={households().find((h) => h.id === id)}>
                {(h) => (
                  <Group
                    id={`users-household-${id}`}
                    title={h().name}
                    note={[sees(h().libraryIds)]}
                    users={users().filter((u) => u.householdId === id)}
                    invitations={invitations().filter((i) => i.householdId === id)}
                    empty={t("users.householdEmpty")}
                  />
                )}
              </Show>
            )}
          </For>
          <For each={newHouseholdInvitations()}>
            {(i) => (
              <Group
                id={`users-invitation-${i.id}`}
                title={i.newHouseholdName}
                note={[t("users.newHousehold"), sees(i.libraryIds)]}
                users={[]}
                invitations={[i]}
                empty=""
              />
            )}
          </For>
        </Show>
        <p class="hint-box">{t("users.footnote")}</p>
      </Show>

      <Show when={inviting()}>
        <InviteDialog
          households={households()}
          profiles={profiles()}
          libraries={libraries()}
          onClose={() => setInviting(false)}
          onCreated={created}
        />
      </Show>

      <Show when={editing()} keyed>
        {(u) => (
          <UserDialog user={u} self={u.id === currentUserId()} households={households()} profiles={profiles()} onClose={() => setEditing(undefined)} onChanged={() => void load()} />
        )}
      </Show>

      <Show when={sharing()} keyed>
        {(s) => <ShareLinkDialog kind={s.kind} name={s.name} url={s.url} expiresAt={s.expiresAt} onClose={() => setSharing(undefined)} />}
      </Show>

      <ConfirmDialog
        open={deleting() !== undefined}
        title={t("users.deleteTitle")}
        message={t("users.deleteMessage", { name: deleting()?.username ?? "" })}
        confirmLabel={t("common.delete")}
        danger
        busy={removeUser.pending()}
        error={removeUser.error() ? errorText(removeUser.error()!) : undefined}
        onClose={() => {
          setDeleting(undefined);
          removeUser.reset();
        }}
        onConfirm={() => {
          const u = deleting();
          if (!u) return;
          void removeUser.run(u).then((ok) => {
            if (!ok) return;
            setDeleting(undefined);
            void load();
          });
        }}
      />

      <ConfirmDialog
        open={revoking() !== undefined}
        title={t("users.revokeTitle")}
        message={t("users.revokeMessage", { name: revoking()?.label ?? "" })}
        confirmLabel={t("users.revoke")}
        danger
        busy={revokeInvitation.pending()}
        error={revokeInvitation.error() ? errorText(revokeInvitation.error()!) : undefined}
        onClose={() => {
          setRevoking(undefined);
          revokeInvitation.reset();
        }}
        onConfirm={() => {
          const i = revoking();
          if (!i) return;
          void revokeInvitation.run(i).then((ok) => {
            if (!ok) return;
            setRevoking(undefined);
            void load();
          });
        }}
      />
    </AppPage>
  );
}
