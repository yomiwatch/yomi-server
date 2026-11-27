// Invite someone to the own household: the whole household or one profile.
// Never the manage right, libraries or a new household (the admin's). After
// "Link maken" the same dialog shows the link to pass on.
import { createSignal, Show, type JSX } from "solid-js";
import type { ManagedHousehold } from "../api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { Dialog } from "../ui/Dialog";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Field } from "../ui/Field";
import { ProfileChoice } from "./ProfileChoice";
import { ShareLink } from "./ShareLink";

export interface InviteDialogProps {
  household: ManagedHousehold;
  /** An invitation was made: reload the list. */
  onChanged: () => void;
  onClose: () => void;
}

export function InviteDialog(props: InviteDialogProps): JSX.Element {
  const session = useSession();
  const [label, setLabel] = createSignal("");
  const [single, setSingle] = createSignal(false);
  const [profileId, setProfileId] = createSignal<number | null>(null);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);
  const [made, setMade] = createSignal<{ url: string; label: string; expiresAt: string } | null>(null);

  async function make(e: SubmitEvent) {
    e.preventDefault();
    if (busy() || (single() && profileId() === null)) return;
    setBusy(true);
    setError(null);
    try {
      const r = await session.web.invite(label().trim(), single() ? profileId() : null);
      props.onChanged();
      setMade({ url: r.url, label: r.invitation.label, expiresAt: r.invitation.expiresAt });
    } catch (err) {
      if (!session.handleAuthError(err)) setError(failureText(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog title={t("hh.invite.title")} onClose={props.onClose}>
      <Show
        when={made()}
        fallback={
          <form class="form hh-form hh-invite" onSubmit={(e) => void make(e)}>
            <p class="dialog-message">{t("hh.invite.lead")}</p>
            <Field
              label={t("hh.invite.who")}
              required
              maxLength={60}
              autocomplete="off"
              data-autofocus
              value={label()}
              onInput={(e) => setLabel(e.currentTarget.value)}
            />
            <p class="field-hint">{t("hh.invite.whoHint")}</p>
            <ProfileChoice
              legend={t("hh.access")}
              hints
              householdName={props.household.household.name}
              profiles={props.household.profiles}
              single={single()}
              value={profileId()}
              onMode={setSingle}
              onProfile={setProfileId}
            />
            <p class="dialog-message">{t("hh.invite.newHousehold")}</p>
            <ErrorText message={error()} />
            <div class="dialog-actions">
              <Button type="submit" disabled={busy() || (single() && profileId() === null)}>
                {t("hh.invite.make")}
              </Button>
            </div>
          </form>
        }
      >
        {(m) => <ShareLink url={m().url} label={m().label} revocable expiresAt={m().expiresAt} onDone={props.onClose} />}
      </Show>
    </Dialog>
  );
}
