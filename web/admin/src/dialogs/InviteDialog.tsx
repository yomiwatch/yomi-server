// "Invite someone" (canvas "BeheerUitnodigen"): who it is for (only a label to
// recognize the invitation), an existing household or a new one (its name and
// the libraries it sees), whole household or one profile (not for a new
// household, which has no profiles yet) and whether they may manage the
// household (not with one profile). "Make link" sends POST /invitations; the
// link is shown by the caller (onCreated). Without an address the server
// answers address_not_set: a link to Settings is shown. Closing it with
// unsaved input asks first.
// Mount it while it should be open.
import { createSignal, createUniqueId, For, Show } from "solid-js";
import { api } from "../api/client";
import type { Household, InvitationCreated, Library, Profile } from "../api/types";
import AddressNotSet from "../components/AddressNotSet";
import Button from "../components/Button";
import Dialog from "../components/Dialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Select from "../components/Select";
import Switch from "../components/Switch";
import { libraryNamer } from "../events";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";

/** The longest household name the server accepts. */
const maxNameLength = 40;

export interface InviteDialogProps {
  households: Household[];
  profiles: Profile[];
  libraries: Library[];
  onClose(): void;
  /** The invitation was made; the dialog should close. */
  onCreated(made: InvitationCreated): void;
}

type Target = "existing" | "new";
type Access = "household" | "profile";

export default function InviteDialog(props: InviteDialogProps) {
  const [label, setLabel] = createSignal("");
  const [target, setTarget] = createSignal<Target>(props.households.length > 0 ? "existing" : "new");
  const [householdId, setHouseholdId] = createSignal(String(props.households[0]?.id ?? ""));
  const [newName, setNewName] = createSignal("");
  const [libraryIds, setLibraryIds] = createSignal<number[]>(props.libraries.map((l) => l.id));
  const [access, setAccess] = createSignal<Access>("household");
  const [profileId, setProfileId] = createSignal("");
  const [canManage, setCanManage] = createSignal(false);
  const [labelCheck, setLabelCheck] = createSignal<string>();
  const [nameCheck, setNameCheck] = createSignal<string>();
  const formId = createUniqueId();
  const accessName = createUniqueId();
  const targetName = createUniqueId();
  const newNoteId = createUniqueId();
  const noProfilesId = createUniqueId();
  const manageId = createUniqueId();
  const guard = createDiscardGuard(
    () => label().trim() !== "" || newName().trim() !== "",
    () => props.onClose(),
  );
  const libraryName = libraryNamer(props.libraries);

  const householdProfiles = () => props.profiles.filter((p) => String(p.householdId) === householdId());
  const profileAllowed = () => target() === "existing" && householdProfiles().length > 0;
  const onProfile = () => access() === "profile" && profileAllowed();

  function chooseHousehold(id: string) {
    setHouseholdId(id);
    setProfileId("");
  }
  /** The selected profile: the first of the household until another is chosen. */
  const chosenProfile = () => {
    const list = householdProfiles();
    return list.find((p) => String(p.id) === profileId())?.id ?? list[0]?.id;
  };

  function chooseTarget(next: Target) {
    setTarget(next);
    if (next === "new") setAccess("household");
  }

  function toggleLibrary(id: number, on: boolean) {
    setLibraryIds((ids) => (on ? [...ids, id] : ids.filter((x) => x !== id)));
  }

  const create = createAction((body: unknown) => api<InvitationCreated>("POST", "/invitations", body));

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const who = label().trim();
    const name = newName().trim();
    setLabelCheck(who === "" ? t("invite.whoRequired") : undefined);
    const nameBad = target() === "new" && (name === "" || name.length > maxNameLength);
    setNameCheck(nameBad ? t("errors.invalid_household_name") : undefined);
    if (who === "" || nameBad) return;
    const isNew = target() === "new";
    const made = await create.run({
      label: who,
      householdId: isNew ? null : Number(householdId()),
      newHouseholdName: isNew ? name : "",
      libraryIds: isNew ? libraryIds() : [],
      profileId: onProfile() ? (chosenProfile() ?? null) : null,
      canManage: !onProfile() && canManage(),
    });
    if (made) props.onCreated(made);
  }

  // Name errors show at the name, the rest below.
  const code = () => create.error()?.code;
  const nameError = () => nameCheck() ?? (code() === "invalid_household_name" ? errorText(create.error()!) : undefined);
  const otherError = () => (create.error() && code() !== "address_not_set" && code() !== "invalid_household_name" ? errorText(create.error()!) : undefined);

  return (
    <Dialog
      open
      title={t("invite.title")}
      class="dialog-wide"
      onClose={guard.close}
      footer={
        <>
          <span class="dialog-footer-note">{t("invite.footer")}</span>
          <span class="spacer" />
          <Button variant="secondary" onClick={guard.close}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" type="submit" form={formId} busy={create.pending()}>
            {t("invite.make")}
          </Button>
        </>
      }
    >
      <form id={formId} class="form" onSubmit={(e) => void submit(e)} novalidate>
        <Field
          data-autofocus
          label={t("invite.who")}
          hint={t("invite.whoHint")}
          value={label()}
          autocomplete="off"
          error={labelCheck()}
          onInput={(e) => {
            setLabel(e.currentTarget.value);
            setLabelCheck(undefined);
          }}
        />

        <fieldset class="invite-fieldset">
          <legend class="field-label">{t("invite.household")}</legend>
          <div class="radio-group">
            <label class="radio-row">
              <input type="radio" autocomplete="off" name={targetName} checked={target() === "existing"} disabled={props.households.length === 0} onChange={() => chooseTarget("existing")} />
              <span class="radio-text">
                <span class="radio-title">{t("invite.existing")}</span>
              </span>
            </label>
            <Show when={target() === "existing"}>
              <div class="radio-indent">
                <Select
                  label={t("invite.chooseHousehold")}
                  options={props.households.map((h) => ({ value: String(h.id), label: h.name }))}
                  value={householdId()}
                  onChange={chooseHousehold}
                />
              </div>
            </Show>
            <label class="radio-row">
              <input type="radio" autocomplete="off" name={targetName} checked={target() === "new"} onChange={() => chooseTarget("new")} />
              <span class="radio-text">
                <span class="radio-title">{t("invite.new")}</span>
              </span>
            </label>
            <Show when={target() === "new"}>
              <div class="radio-indent">
                <Field
                  label={t("invite.newName")}
                  value={newName()}
                  maxlength={maxNameLength}
                  autocomplete="off"
                  error={nameError()}
                  onInput={(e) => {
                    setNewName(e.currentTarget.value);
                    setNameCheck(undefined);
                  }}
                />
                <fieldset class="invite-fieldset">
                  <legend class="field-label">{t("invite.newLibraries")}</legend>
                  <For each={props.libraries} fallback={<span class="field-hint">{t("householdDialog.noLibraries")}</span>}>
                    {(lib) => (
                      <div class="checkbox-row">
                        <input
                          type="checkbox"
                          id={`${formId}-lib-${lib.id}`}
                          autocomplete="off"
                          checked={libraryIds().includes(lib.id)}
                          onChange={(e) => toggleLibrary(lib.id, e.currentTarget.checked)}
                        />
                        <label for={`${formId}-lib-${lib.id}`}>{libraryName(lib.id)}</label>
                      </div>
                    )}
                  </For>
                </fieldset>
              </div>
            </Show>
          </div>
        </fieldset>

        <fieldset class="invite-fieldset">
          <legend class="field-label">{t("invite.access")}</legend>
          <div class="radio-group">
            <label class="radio-row">
              <input type="radio" autocomplete="off" name={accessName} checked={!onProfile()} onChange={() => setAccess("household")} />
              <span class="radio-text">
                <span class="radio-title">{t("invite.wholeHousehold")}</span>
              </span>
            </label>
            <label class="radio-row">
              <input
                type="radio"
                autocomplete="off"
                name={accessName}
                checked={onProfile()}
                disabled={!profileAllowed()}
                aria-describedby={!profileAllowed() ? (target() === "new" ? newNoteId : noProfilesId) : undefined}
                onChange={() => setAccess("profile")}
              />
              <span class="radio-text">
                <span class="radio-title">{t("invite.oneProfile")}</span>
              </span>
            </label>
            <Show when={target() === "new"}>
              <span class="field-hint radio-indent" id={newNoteId}>
                {t("invite.newNoProfiles")}
              </span>
            </Show>
            <Show when={target() === "existing" && householdProfiles().length === 0}>
              <span class="field-hint radio-indent" id={noProfilesId}>
                {t("invite.noProfiles")}
              </span>
            </Show>
            <Show when={onProfile()}>
              <div class="radio-indent">
                <Select
                  label={t("invite.profile")}
                  options={householdProfiles().map((p) => ({ value: String(p.id), label: p.name }))}
                  value={String(chosenProfile() ?? "")}
                  onChange={setProfileId}
                />
              </div>
            </Show>
          </div>
          <div class="switch-row">
            <span class="switch-row-text">
              <span class="switch-row-title" id={manageId}>
                {t("invite.manage")}
              </span>
              <span class="field-hint">{t("invite.manageHint")}</span>
            </span>
            <Switch checked={canManage() && !onProfile()} disabled={onProfile()} labelledBy={manageId} onChange={setCanManage} />
          </div>
        </fieldset>

        <Show when={code() === "address_not_set"}>
          <AddressNotSet />
        </Show>
        <ErrorText>{otherError()}</ErrorText>
      </form>
      {guard.confirm}
    </Dialog>
  );
}
