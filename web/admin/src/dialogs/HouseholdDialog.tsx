// "Add household" / "Edit household" (canvas "BeheerHuishouden"): the name,
// and when editing the household's TVs (GET /devices, by householdId) and
// profiles. Delete is only enabled when both are empty (otherwise disabled
// with the explanation; also for the only household) and asks first; the server's 409s (household_not_empty,
// last_household) are shown translated. Closing it with an unsaved name asks
// first.
// Mount it while it should be open (it reads `existing` once).
import { createSignal, createUniqueId, onMount, Show } from "solid-js";
import { api, toApiError, type ApiError } from "../api/client";
import type { Device, Household, Profile } from "../api/types";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import Dialog from "../components/Dialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Icon from "../components/Icon";
import Spinner from "../components/Spinner";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { fetchQuery } from "../queries";

/** The longest household name the server accepts. */
const maxNameLength = 40;

export interface HouseholdDialogProps {
  /** The household to change; without it a new one is added. */
  existing?: Household;
  /** The profiles of `existing`. */
  profiles: Profile[];
  /** `existing` is the only household (which can't be deleted). */
  last?: boolean;
  onClose(): void;
  /** Something was saved or deleted; the dialog should close. */
  onChanged(): void;
}

export default function HouseholdDialog(props: HouseholdDialogProps) {
  const existing = props.existing;
  const [name, setName] = createSignal(existing?.name ?? "");
  const [nameError, setNameError] = createSignal<string>();
  const [devices, setDevices] = createSignal<Device[]>();
  const [devicesError, setDevicesError] = createSignal<ApiError>();
  const [confirmDelete, setConfirmDelete] = createSignal(false);
  const formId = createUniqueId();
  const membersLabelId = createUniqueId();
  const deleteNoteId = createUniqueId();
  const guard = createDiscardGuard(
    () => name().trim() !== (existing?.name ?? ""),
    () => props.onClose(),
  );

  async function loadDevices() {
    if (!existing) return;
    setDevicesError(undefined);
    try {
      const all = await fetchQuery<Device[]>("/devices");
      setDevices(all.filter((d) => d.householdId === existing.id));
    } catch (e) {
      setDevicesError(toApiError(e));
    }
  }
  onMount(() => void loadDevices());

  const save = createAction(async (n: string) => {
    if (existing) await api("PUT", `/households/${existing.id}`, { name: n });
    else await api("POST", "/households", { name: n });
    return true;
  });
  const remove = createAction(() => api("DELETE", `/households/${existing!.id}`).then(() => true));

  async function submit(e?: Event) {
    e?.preventDefault();
    const n = name().trim();
    const problem = n === "" || n.length > maxNameLength ? t("errors.invalid_household_name") : undefined;
    setNameError(problem);
    if (problem) return;
    if (existing && n === existing.name) {
      props.onClose();
      return;
    }
    if (await save.run(n)) {
      props.onChanged();
      props.onClose();
    }
  }

  /** Empty for sure: the TVs are loaded and there are none, and no profiles. */
  const empty = () => !props.last && devices()?.length === 0 && props.profiles.length === 0;
  /** Known to have members (Delete is also disabled while the TVs load). */
  const hasMembers = () => props.profiles.length > 0 || (devices()?.length ?? 0) > 0;
  /** Why Delete is disabled, once that is known. */
  const deleteNote = () =>
    props.last
      ? t("errors.last_household")
      : hasMembers()
        ? t("householdDialog.deleteExplanation")
        : devicesError()
          ? t("householdDialog.devicesUnknown")
          : undefined;

  return (
    <>
      <Dialog
        open
        title={existing ? t("householdDialog.editTitle") : t("profiles.addHousehold")}
        onClose={guard.close}
        footer={
          <>
            <Show when={existing}>
              <Button
                variant="danger"
                disabled={!empty()}
                aria-describedby={!empty() && deleteNote() ? deleteNoteId : undefined}
                onClick={() => setConfirmDelete(true)}>
                {t("common.delete")}
              </Button>
              <span class="spacer" />
            </Show>
            <Button variant="secondary" onClick={guard.close}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" type="submit" form={formId} busy={save.pending()}>
              {existing ? t("common.save") : t("profiles.addHousehold")}
            </Button>
          </>
        }
      >
        <form id={formId} class="form" onSubmit={(e) => void submit(e)} novalidate>
          <Field
            data-autofocus
            label={t("householdDialog.name")}
            hint={t("householdDialog.nameHint")}
            value={name()}
            maxlength={maxNameLength}
            autocomplete="off"
            error={nameError()}
            onInput={(e) => setName(e.currentTarget.value)}
          />
          <Show when={existing}>
            <div class="field">
              <span class="field-label" id={membersLabelId}>
                {t("householdDialog.members")}
              </span>
              <div class="household-members" role="group" aria-labelledby={membersLabelId}>
                <span class="household-member">
                  <Icon name="tv" size={16} label={t("householdDialog.tvsLabel")} />
                  <Show when={devices()} fallback={<Show when={!devicesError()}><Spinner size={16} /></Show>}>
                    {(list) => (
                      <span>{list().length > 0 ? list().map((d) => d.name).join(", ") : t("householdDialog.noTvs")}</span>
                    )}
                  </Show>
                </span>
                <span class="household-member">
                  <Icon name="profiles" size={16} label={t("householdDialog.profilesLabel")} />
                  <span>
                    {props.profiles.length > 0 ? props.profiles.map((p) => p.name).join(", ") : t("householdDialog.noProfiles")}
                  </span>
                </span>
              </div>
              <Show when={deleteNote()}>
                <span class="field-hint" id={deleteNoteId}>
                  {deleteNote()}
                </span>
              </Show>
              <Show when={devicesError()}>
                <div>
                  <Button size="sm" onClick={() => void loadDevices()}>
                    {t("common.retry")}
                  </Button>
                </div>
              </Show>
            </div>
          </Show>
          <ErrorText>{save.error() ? errorText(save.error()!) : undefined}</ErrorText>
        </form>
      </Dialog>

      <ConfirmDialog
        open={confirmDelete()}
        title={t("householdDialog.deleteTitle")}
        message={t("householdDialog.deleteMessage", { name: existing?.name ?? "" })}
        confirmLabel={t("common.delete")}
        danger
        busy={remove.pending()}
        error={remove.error() ? errorText(remove.error()!) : undefined}
        onClose={() => {
          setConfirmDelete(false);
          remove.reset();
        }}
        onConfirm={() => {
          void remove.run().then((ok) => {
            if (!ok) return;
            setConfirmDelete(false);
            props.onChanged();
            props.onClose();
          });
        }}
      />
      {guard.confirm}
    </>
  );
}
