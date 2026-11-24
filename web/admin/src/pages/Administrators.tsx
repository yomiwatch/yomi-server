// Administrators (canvas "BeheerBeheerders"): who may use these admin pages.
// A row shows the initial, the username (with "You" for yourself) and when
// they last signed in. Others get "New password" (asks first, then shows the
// temporary password once) and "Delete" (asks first); your own row only says
// that you can't delete yourself. "Add administrator" asks for a username and
// shows the temporary password the server made, once.
import { createSignal, For, onMount, Show } from "solid-js";
import { api, toApiError, type ApiError } from "../api/client";
import type { AdminCreated, AdminListEntry, TemporaryPassword } from "../api/types";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import LoadError from "../components/LoadError";
import Meta from "../components/Meta";
import Spinner from "../components/Spinner";
import AddAdminDialog from "../dialogs/AddAdminDialog";
import TempPasswordDialog from "../dialogs/TempPasswordDialog";
import { serverNow } from "../clock";
import { relativeTime } from "../events";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { cachedQuery, fetchQuery, registerPrefetch } from "../queries";
import AppPage from "./AppPage";

/** When the administrator last signed in and, if so, that a password is still to be chosen. */
function signInParts(a: AdminListEntry): string[] {
  if (a.you) return [t("administrators.signedInNow")];
  const last = a.lastLoginAt ? t("administrators.lastSignIn", { time: relativeTime(a.lastLoginAt, serverNow()) }) : t("administrators.neverSignedIn");
  return a.mustChangePassword ? [last, t("administrators.mustChange")] : [last];
}

registerPrefetch("/administrators", ["/admins"]);

export default function Administrators() {
  // Shown at once when kept from an earlier visit, refreshed on mount.
  const [admins, setAdmins] = createSignal<AdminListEntry[] | undefined>(cachedQuery<AdminListEntry[]>("/admins"));
  const [loadError, setLoadError] = createSignal<ApiError>();
  const [adding, setAdding] = createSignal(false);
  const [shown, setShown] = createSignal<{ username: string; password: string }>();
  const [confirmDelete, setConfirmDelete] = createSignal<AdminListEntry>();
  const [confirmReset, setConfirmReset] = createSignal<AdminListEntry>();
  // Errors belong to the confirmation they happened in, not the next one.
  const [deleteFailed, setDeleteFailed] = createSignal(false);
  const [resetFailed, setResetFailed] = createSignal(false);
  let seq = 0;

  async function load() {
    const n = ++seq;
    try {
      const list = await fetchQuery<AdminListEntry[]>("/admins");
      if (n !== seq) return;
      setAdmins(list);
      setLoadError(undefined);
    } catch (e) {
      if (n === seq) setLoadError(toApiError(e));
    }
  }
  onMount(() => void load());

  const remove = createAction((id: number) => api<void>("DELETE", `/admins/${id}`));
  const reset = createAction((id: number) => api<TemporaryPassword>("POST", `/admins/${id}/reset-password`));

  async function confirmRemove() {
    const a = confirmDelete();
    if (!a) return;
    await remove.run(a.id);
    // Already gone counts as done.
    if (remove.error() && remove.error()!.code !== "admin_not_found") {
      setDeleteFailed(true);
      return;
    }
    setConfirmDelete(undefined);
    void load();
  }

  async function confirmNewPassword() {
    const a = confirmReset();
    if (!a) return;
    const res = await reset.run(a.id);
    if (!res) {
      setResetFailed(true);
      return;
    }
    setConfirmReset(undefined);
    setShown({ username: a.username, password: res.temporaryPassword });
    void load();
  }

  function added(created: AdminCreated) {
    setAdding(false);
    setShown({ username: created.admin.username, password: created.temporaryPassword });
    void load();
  }

  const byId = (id: number) => admins()?.find((a) => a.id === id);

  return (
    <AppPage nav="administrators">
      <header class="page-header">
        <div class="page-header-text">
          <h1>{t("nav.administrators")}</h1>
          <p class="page-intro">{t("administrators.intro")}</p>
        </div>
        <Button variant="primary" onClick={() => setAdding(true)}>
          {t("administrators.add")}
        </Button>
      </header>

      <LoadError
        error={loadError()}
        stale={admins() !== undefined}
        onRetry={() => {
          setLoadError(undefined);
          void load();
        }}
      />
      <Show when={!admins() && !loadError()}>
        <Spinner label />
      </Show>

      <Show when={admins()}>
        <ul class="card-list admin-list" aria-label={t("administrators.listLabel")}>
          <For each={admins()!.map((a) => a.id)}>
            {(id) => (
              <Show when={byId(id)}>
                {(a) => (
                  <li class="row admin-row">
                    <span class="avatar admin-avatar" aria-hidden="true">
                      {a().username.charAt(0).toUpperCase()}
                    </span>
                    <span class="row-main">
                      <span class="row-title">
                        <span>{a().username}</span>
                        <Show when={a().you}>
                          <span class="badge">{t("administrators.you")}</span>
                        </Show>
                      </span>
                      <Meta class="row-sub" parts={signInParts(a())} />
                    </span>
                    <Show
                      when={!a().you}
                      fallback={<span class="row-sub admin-self">{t("administrators.cannotDeleteSelf")}</span>}
                    >
                      <span class="row-actions">
                        <Button
                          size="sm"
                          aria-label={t("administrators.newPasswordNamed", { username: a().username })}
                          onClick={() => {
                            setResetFailed(false);
                            setConfirmReset(a());
                          }}
                        >
                          {t("administrators.newPassword")}
                        </Button>
                        <Button
                          size="sm"
                          variant="danger"
                          aria-label={t("administrators.deleteNamed", { username: a().username })}
                          onClick={() => {
                            setDeleteFailed(false);
                            setConfirmDelete(a());
                          }}
                        >
                          {t("administrators.delete")}
                        </Button>
                      </span>
                    </Show>
                  </li>
                )}
              </Show>
            )}
          </For>
        </ul>
      </Show>

      <Show when={adding()}>
        <AddAdminDialog onClose={() => setAdding(false)} onAdded={added} />
      </Show>

      <Show when={shown()} keyed>
        {(s) => <TempPasswordDialog username={s.username} password={s.password} onClose={() => setShown(undefined)} />}
      </Show>

      <ConfirmDialog
        open={confirmDelete() !== undefined}
        title={t("administrators.deleteTitle", { username: confirmDelete()?.username ?? "" })}
        message={t("administrators.deleteMessage", { username: confirmDelete()?.username ?? "" })}
        confirmLabel={t("administrators.delete")}
        danger
        busy={remove.pending()}
        error={deleteFailed() && remove.error() ? errorText(remove.error()!) : undefined}
        onClose={() => setConfirmDelete(undefined)}
        onConfirm={() => void confirmRemove()}
      />

      <ConfirmDialog
        open={confirmReset() !== undefined}
        title={t("administrators.resetTitle", { username: confirmReset()?.username ?? "" })}
        message={t("administrators.resetMessage", { username: confirmReset()?.username ?? "" })}
        confirmLabel={t("administrators.newPassword")}
        busy={reset.pending()}
        error={resetFailed() && reset.error() ? errorText(reset.error()!) : undefined}
        onClose={() => setConfirmReset(undefined)}
        onConfirm={() => void confirmNewPassword()}
      />
    </AppPage>
  );
}
