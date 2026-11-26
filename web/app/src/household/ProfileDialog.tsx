// Add or edit a profile: name, colour, age limit and PIN; an existing profile
// can also be deleted, after a question that lists what goes with it.
import { createResource, createSignal, For, Show, type JSX } from "solid-js";
import type { ManagedProfile } from "../api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { Dialog } from "../ui/Dialog";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Field } from "../ui/Field";
import { profileColors } from "../ui/profileColors";

export interface ProfileDialogProps {
  /** The profile to edit; none adds a new one. */
  profile?: ManagedProfile;
  ages: number[];
  /** Something changed on the server: reload. */
  onChanged: () => void;
  onClose: () => void;
}

const PIN = /^\d{4}$/;

export function ProfileDialog(props: ProfileDialogProps): JSX.Element {
  const session = useSession();
  const profile = props.profile;
  const [name, setName] = createSignal(profile?.name ?? "");
  const [color, setColor] = createSignal(profile?.color ?? "amber");
  const [maxAge, setMaxAge] = createSignal(profile?.maxAge ?? null);
  const [pin, setPin] = createSignal("");
  const [removePin, setRemovePin] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);
  const [deleting, setDeleting] = createSignal(false);

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (busy()) return;
    // Removing the PIN needs no valid new one; the field is ignored then.
    if (!removePin() && pin() !== "" && !PIN.test(pin())) {
      setError(t("hh.pinInvalid"));
      return;
    }
    setError(null);
    setBusy(true);
    try {
      if (profile) {
        await session.web.updateProfile(profile.id, { name: name().trim(), color: color(), maxAge: maxAge() });
        if (removePin()) await session.web.clearPin(profile.id);
        else if (pin() !== "") await session.web.setPin(profile.id, pin());
      } else {
        await session.web.createProfile({
          name: name().trim(),
          color: color(),
          ...(pin() !== "" ? { pin: pin() } : {}),
          ...(maxAge() !== null ? { maxAge: maxAge() } : {}),
        });
      }
    } catch (err) {
      if (!session.handleAuthError(err)) setError(failureText(err));
      setBusy(false);
      props.onChanged();
      return;
    }
    props.onChanged();
    props.onClose();
  }

  return (
    <>
      <Dialog title={profile ? t("hh.profile.editTitle", { name: profile.name }) : t("hh.profile.addTitle")} onClose={props.onClose}>
        <form class="form hh-form" onSubmit={(e) => void save(e)}>
          <Field
            label={t("hh.name")}
            required
            maxLength={40}
            autocomplete="off"
            data-autofocus
            value={name()}
            onInput={(e) => setName(e.currentTarget.value)}
          />
          <fieldset class="hh-fieldset">
            <legend>{t("hh.color")}</legend>
            <div class="hh-colors">
              <For each={Object.keys(profileColors)}>
                {(key) => (
                  <label class="hh-color">
                    <input type="radio" name="color" value={key} checked={color() === key} onChange={() => setColor(key)} />
                    <span class={`avatar avatar-m avatar-${key} hh-swatch`} aria-hidden="true" />
                    <span class="sr-only">{t(`hh.color.${key}`)}</span>
                  </label>
                )}
              </For>
            </div>
          </fieldset>
          <div class="field">
            <label for="hh-age">{t("hh.ageLimit")}</label>
            <select
              id="hh-age"
              class="input"
              onChange={(e) => setMaxAge(e.currentTarget.value === "" ? null : Number(e.currentTarget.value))}
            >
              <option value="" selected={maxAge() === null}>
                {t("hh.noAgeLimit")}
              </option>
              <For each={props.ages}>
                {(a) => (
                  <option value={String(a)} selected={maxAge() === a}>
                    {t("hh.ageOption", { age: a })}
                  </option>
                )}
              </For>
            </select>
          </div>
          <Field
            label={profile?.hasPin ? t("hh.pinChange") : t("hh.pinField")}
            inputMode="numeric"
            maxLength={4}
            autocomplete="off"
            disabled={removePin()}
            value={pin()}
            onInput={(e) => setPin(e.currentTarget.value)}
          />
          <Show when={profile?.hasPin}>
            <label class="check">
              <input type="checkbox" checked={removePin()} onChange={(e) => setRemovePin(e.currentTarget.checked)} />
              {t("hh.pinRemove")}
            </label>
          </Show>
          <ErrorText message={error()} />
          <div class="dialog-actions hh-actions">
            <Show when={profile}>
              <Button variant="danger" class="hh-delete" onClick={() => setDeleting(true)}>
                {t("hh.delete")}
              </Button>
            </Show>
            <Button type="submit" disabled={busy()}>
              {t("hh.save")}
            </Button>
          </div>
        </form>
      </Dialog>
      <Show when={deleting() && profile}>
        {(p) => (
          <DeleteProfileDialog
            profile={p()}
            onDeleted={() => {
              props.onChanged();
              props.onClose();
            }}
            onClose={() => setDeleting(false)}
          />
        )}
      </Show>
    </>
  );
}

/** The question before deleting: lists the users and TVs that go with the profile, or why it cannot. */
function DeleteProfileDialog(props: { profile: ManagedProfile; onDeleted: () => void; onClose: () => void }): JSX.Element {
  const session = useSession();
  const [deps, { refetch }] = createResource(() =>
    session.web.profileDependents(props.profile.id).catch((e: unknown) => {
      session.handleAuthError(e);
      throw e;
    }),
  );
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);

  async function confirm() {
    if (busy()) return;
    setBusy(true);
    setError(null);
    try {
      await session.web.deleteProfile(props.profile.id);
    } catch (e) {
      if (!session.handleAuthError(e)) setError(failureText(e));
      setBusy(false);
      return;
    }
    props.onDeleted();
    props.onClose();
  }

  return (
    <Dialog title={t("hh.deleteProfileTitle", { name: props.profile.name })} onClose={props.onClose}>
      <Show when={!deps.error} fallback={<ErrorText message={failureText(deps.error)} />}>
        <Show when={deps()} fallback={<p class="dialog-message" aria-busy="true">{t("app.loading")}</p>}>
          {(d) => (
            <>
              <Show when={d().users.length > 0 || d().devices.length > 0} fallback={<p class="dialog-message">{t("hh.deleteProfileNothing")}</p>}>
                <p class="dialog-message">{t("hh.deleteProfileLead")}</p>
                <Show when={d().users.length > 0}>
                  <div class="hh-goes">
                    <h3>{t("hh.deleteProfileUsers")}</h3>
                    <ul>
                      <For each={d().users}>{(u) => <li>{u.username}</li>}</For>
                    </ul>
                  </div>
                </Show>
                <Show when={d().devices.length > 0}>
                  <div class="hh-goes">
                    <h3>{t("hh.deleteProfileTvs")}</h3>
                    <ul>
                      <For each={d().devices}>{(v) => <li>{v.name}</li>}</For>
                    </ul>
                  </div>
                </Show>
              </Show>
            </>
          )}
        </Show>
      </Show>
      <ErrorText message={error()} />
      <div class="dialog-actions">
        <Button variant="outline" data-autofocus onClick={props.onClose}>
          {t("common.cancel")}
        </Button>
        <Show when={deps.error}>
          <Button variant="outline" onClick={() => void refetch()}>
            {t("common.retry")}
          </Button>
        </Show>
        <Show when={deps.state === "ready"}>
          <Button variant="danger" disabled={busy()} onClick={() => void confirm()}>
            {t("hh.deleteProfileConfirm")}
          </Button>
        </Show>
      </div>
    </Dialog>
  );
}
