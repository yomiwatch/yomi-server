// A user without the manage right: which profile they are tied to, a password
// link, signing out everywhere, and removal. Never the manage right itself.
import { createSignal, Show, type JSX } from "solid-js";
import type { ManagedHousehold, ManagedUser } from "../api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { ConfirmDialog } from "../ui/ConfirmDialog";
import { Dialog } from "../ui/Dialog";
import { ErrorText, failureText } from "../ui/ErrorText";
import { ProfileChoice } from "./ProfileChoice";
import { ShareLink } from "./ShareLink";

export interface UserDialogProps {
  user: ManagedUser;
  household: ManagedHousehold;
  onChanged: () => void;
  onClose: () => void;
}

export function UserDialog(props: UserDialogProps): JSX.Element {
  const session = useSession();
  const [single, setSingle] = createSignal(props.user.profileId !== null);
  const [profileId, setProfileId] = createSignal<number | null>(props.user.profileId);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);
  const [status, setStatus] = createSignal<string | null>(null);
  const [link, setLink] = createSignal<{ url: string; expiresAt: string } | null>(null);
  const [deleting, setDeleting] = createSignal(false);

  /** Runs `action`; a failure is shown here. Returns whether it worked. */
  async function run(action: () => Promise<void>): Promise<boolean> {
    if (busy()) return false;
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      await action();
      return true;
    } catch (e) {
      if (!session.handleAuthError(e)) setError(failureText(e));
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (single() && profileId() === null) return;
    const id = single() ? profileId() : null;
    if (await run(async () => void (await session.web.updateUser(props.user.id, id)))) {
      props.onChanged();
      props.onClose();
    }
  }

  const makeLink = () =>
    run(async () => {
      setLink(await session.web.passwordLinkFor(props.user.id));
    });

  const signOutEverywhere = async () => {
    if (await run(() => session.web.endSessions(props.user.id))) setStatus(t("hh.signedOutEverywhere", { name: props.user.username }));
  };

  return (
    <>
      <Dialog title={t("hh.user.title", { name: props.user.username })} onClose={props.onClose}>
        <form class="form hh-form" onSubmit={(e) => void save(e)}>
          <ProfileChoice
            legend={t("hh.access")}
            householdName={props.household.household.name}
            profiles={props.household.profiles}
            single={single()}
            value={profileId()}
            onMode={setSingle}
            onProfile={setProfileId}
          />
          <div class="hh-tools">
            <Button variant="outline" disabled={busy()} onClick={() => void makeLink()}>
              {t("hh.passwordLink")}
            </Button>
            <Button variant="outline" disabled={busy()} onClick={() => void signOutEverywhere()}>
              {t("hh.signOutEverywhere")}
            </Button>
          </div>
          <ErrorText message={error()} />
          <Show when={status()}>
            <p class="account-done" role="status">
              {status()}
            </p>
          </Show>
          <div class="dialog-actions hh-actions">
            <Button variant="danger" class="hh-delete" onClick={() => setDeleting(true)}>
              {t("hh.delete")}
            </Button>
            <Button type="submit" disabled={busy() || (single() && profileId() === null)}>
              {t("hh.save")}
            </Button>
          </div>
        </form>
      </Dialog>
      <Show when={link()}>
        {(l) => (
          <Dialog title={t("hh.passwordLinkTitle", { name: props.user.username })} onClose={() => setLink(null)}>
            <ShareLink url={l().url} label={props.user.username} revocable={false} expiresAt={l().expiresAt} onDone={() => setLink(null)} />
          </Dialog>
        )}
      </Show>
      <Show when={deleting()}>
        <ConfirmDialog
          title={t("hh.deleteUserTitle", { name: props.user.username })}
          body={t("hh.deleteUserBody", { name: props.user.username })}
          confirmLabel={t("hh.delete")}
          danger
          onConfirm={async () => {
            try {
              await session.web.deleteUser(props.user.id);
            } catch (e) {
              session.handleAuthError(e);
              throw e;
            }
            props.onChanged();
            props.onClose();
          }}
          onClose={() => setDeleting(false)}
        />
      </Show>
    </>
  );
}
