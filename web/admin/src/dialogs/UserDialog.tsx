// "Change user": the household, whole household or one profile, and the
// household manage right (only for the whole household) → PUT /users/{id}.
// A server admin stays on the whole household (the server refuses a profile).
// Your own access is read-only here: changing it would sign you out (another
// server admin can change it). Any change
// signs the user out everywhere (the note says so); "Sign out everywhere"
// does that without changing anything. Closing it with unsaved input asks
// first.
// Mount it while it should be open (it reads `user` once).
import { createSignal, createUniqueId, Show } from "solid-js";
import { api } from "../api/client";
import type { Household, Profile, User } from "../api/types";
import Button from "../components/Button";
import Dialog from "../components/Dialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import Icon from "../components/Icon";
import Select from "../components/Select";
import Switch from "../components/Switch";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";

export interface UserDialogProps {
  user: User;
  /** The signed-in admin's own user: household, access and manage right are read-only. */
  self?: boolean;
  households: Household[];
  profiles: Profile[];
  onClose(): void;
  /** Saved; the dialog should close. */
  onChanged(): void;
}

export default function UserDialog(props: UserDialogProps) {
  const user = props.user;
  const [householdId, setHouseholdId] = createSignal(String(user.householdId));
  const [wantsProfile, setWantsProfile] = createSignal(user.profileId !== null);
  const [profileId, setProfileId] = createSignal(user.profileId === null ? "" : String(user.profileId));
  const [canManage, setCanManage] = createSignal(user.canManage);
  const [signedOut, setSignedOut] = createSignal(false);
  const formId = createUniqueId();
  const accessName = createUniqueId();
  const manageId = createUniqueId();

  const householdProfiles = () => props.profiles.filter((p) => String(p.householdId) === householdId());
  const onProfile = () => wantsProfile() && householdProfiles().length > 0;
  /** The selected profile, else the first of the household. */
  const chosenProfile = () => {
    const list = householdProfiles();
    return list.find((p) => String(p.id) === profileId())?.id ?? list[0]?.id;
  };
  const binding = () => ({
    householdId: Number(householdId()),
    profileId: onProfile() ? (chosenProfile() ?? null) : null,
    canManage: !onProfile() && canManage(),
  });
  const dirty = () => {
    const b = binding();
    return b.householdId !== user.householdId || b.profileId !== user.profileId || b.canManage !== user.canManage;
  };
  const guard = createDiscardGuard(dirty, () => props.onClose());

  const save = createAction((body: ReturnType<typeof binding>) => api<User>("PUT", `/users/${user.id}`, body).then(() => true));
  const signOut = createAction(() => api("DELETE", `/users/${user.id}/sessions`).then(() => true));

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!dirty()) {
      props.onClose();
      return;
    }
    if (await save.run(binding())) {
      props.onChanged();
      props.onClose();
    }
  }

  return (
    <Dialog
      open
      title={t("userDialog.title")}
      onClose={guard.close}
      footer={
        <>
          <Button variant="secondary" onClick={guard.close}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" type="submit" form={formId} busy={save.pending()}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id={formId} class="form" onSubmit={(e) => void submit(e)} novalidate>
        <p class="dialog-message">{user.username}</p>
        <Show when={props.households.length > 1}>
          <Select
            label={t("userDialog.household")}
            options={props.households.map((h) => ({ value: String(h.id), label: h.name }))}
            value={householdId()}
            disabled={props.self}
            onChange={(v) => {
              setHouseholdId(v);
              setProfileId("");
            }}
          />
        </Show>
        <fieldset class="invite-fieldset">
          <legend class="field-label">{t("userDialog.access")}</legend>
          <div class="radio-group">
            <label class="radio-row">
              <input
                type="radio"
                autocomplete="off"
                name={accessName}
                checked={!onProfile()}
                disabled={props.self}
                onChange={() => setWantsProfile(false)}
              />
              <span class="radio-text">
                <span class="radio-title">{t("users.wholeHousehold")}</span>
                <span class="radio-hint">{t("userDialog.wholeHouseholdHint")}</span>
              </span>
            </label>
            <label class="radio-row">
              <input
                type="radio"
                autocomplete="off"
                name={accessName}
                checked={onProfile()}
                disabled={props.self || householdProfiles().length === 0 || user.isAdmin}
                onChange={() => setWantsProfile(true)}
              />
              <span class="radio-text">
                <span class="radio-title">{t("userDialog.oneProfile")}</span>
                <span class="radio-hint">
                  {user.isAdmin
                    ? t("userDialog.adminWholeHousehold")
                    : householdProfiles().length === 0
                      ? t("userDialog.noProfiles")
                      : t("userDialog.oneProfileHint")}
                </span>
              </span>
            </label>
            <Show when={onProfile()}>
              <div class="radio-indent">
                <Select
                  label={t("userDialog.profile")}
                  options={householdProfiles().map((p) => ({ value: String(p.id), label: p.name }))}
                  value={String(chosenProfile() ?? "")}
                  onChange={setProfileId}
                />
              </div>
            </Show>
          </div>
        </fieldset>
        <div class="switch-row">
          <span class="switch-row-text">
            <span class="switch-row-title" id={manageId}>
              {t("userDialog.manage")}
            </span>
            <span class="field-hint">{t("userDialog.manageHint")}</span>
          </span>
          <Switch checked={canManage() && !onProfile()} disabled={props.self || onProfile()} labelledBy={manageId} onChange={setCanManage} />
        </div>
        <p class="field-hint">{props.self ? t("userDialog.selfNote") : t("userDialog.changeNote")}</p>
        <div class="row-actions">
          <Button
            busy={signOut.pending()}
            onClick={() => {
              setSignedOut(false);
              void signOut.run().then((ok) => setSignedOut(ok === true));
            }}
          >
            {t("userDialog.signOutEverywhere")}
          </Button>
        </div>
        <div role="status">
          <Show when={signedOut()}>
            <span class="success-text share-made">
              <Icon name="check" size={16} />
              {t("userDialog.signedOut")}
            </span>
          </Show>
        </div>
        <ErrorText>{save.error() ? errorText(save.error()!) : signOut.error() ? errorText(signOut.error()!) : undefined}</ErrorText>
      </form>
      {guard.confirm}
    </Dialog>
  );
}
