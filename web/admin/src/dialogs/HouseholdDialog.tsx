// "Add household" / "Edit household" (canvas "BeheerHuishouden"): the name,
// and when editing the household's TVs (GET /devices, by householdId) and
// profiles. Delete is only enabled when both are empty (otherwise disabled
// with the explanation; also for the only household) and asks first; the server's 409s (household_not_empty,
// last_household) are shown translated. Closing it with an unsaved name asks
// first.
// It also lists the libraries the household sees (checkboxes; a new household
// starts with all of them; sent as `libraryIds`, for an existing household
// only when changed, since that makes titles of other libraries disappear
// from its TVs) and, when editing, how many users it has with a link to them.
// Mount it while it should be open (it reads `existing` once).
import { A } from "@solidjs/router";
import { createSignal, createUniqueId, For, onMount, Show } from "solid-js";
import { api, toApiError, type ApiError } from "../api/client";
import type { Device, Household, Library, Profile, User } from "../api/types";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import Dialog from "../components/Dialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Icon from "../components/Icon";
import Spinner from "../components/Spinner";
import { createAction } from "../forms";
import { libraryNamer } from "../events";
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
  // Both are optional extras: when they don't load, the dialog works without them.
  const [libraries, setLibraries] = createSignal<Library[]>();
  const [libraryIds, setLibraryIds] = createSignal<number[]>(existing?.libraryIds ?? []);
  const [userCount, setUserCount] = createSignal<number>();
  const formId = createUniqueId();
  const membersLabelId = createUniqueId();
  const deleteNoteId = createUniqueId();
  const libraryName = () => libraryNamer(libraries() ?? []);
  const guard = createDiscardGuard(
    () => name().trim() !== (existing?.name ?? "") || librariesChanged(),
    () => props.onClose(),
  );

  const sameIds = (a: number[], b: number[]) => a.length === b.length && a.every((id) => b.includes(id));
  /** The libraries were changed (an existing household: against what it saw). */
  const librariesChanged = () => (existing ? !sameIds(libraryIds(), existing.libraryIds) : false);

  async function loadExtras() {
    try {
      const all = await fetchQuery<Library[]>("/libraries");
      setLibraries(all);
      // A new household starts with every library.
      if (!existing) setLibraryIds(all.map((l) => l.id));
    } catch {
      // The dialog works without the library choice.
    }
    if (!existing) return;
    try {
      const { users } = await fetchQuery<{ users: User[] }>("/users");
      setUserCount(users.filter((u) => u.householdId === existing.id).length);
    } catch {
      // Without the count the link to the users is left out.
    }
  }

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
  onMount(() => {
    void loadDevices();
    void loadExtras();
  });

  const save = createAction(async (n: string) => {
    const withLibraries = libraries() !== undefined && (!existing || librariesChanged());
    const body = withLibraries ? { name: n, libraryIds: libraryIds() } : { name: n };
    if (existing) await api("PUT", `/households/${existing.id}`, body);
    else await api("POST", "/households", body);
    return true;
  });
  const remove = createAction(() => api("DELETE", `/households/${existing!.id}`).then(() => true));

  async function submit(e?: Event) {
    e?.preventDefault();
    const n = name().trim();
    const problem = n === "" || n.length > maxNameLength ? t("errors.invalid_household_name") : undefined;
    setNameError(problem);
    if (problem) return;
    if (existing && n === existing.name && !librariesChanged()) {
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
          <Show when={libraries()?.length}>
            <fieldset class="invite-fieldset">
              <legend class="field-label">{t("householdDialog.libraries")}</legend>
              <For each={libraries()}>
                {(lib) => (
                  <div class="checkbox-row">
                    <input
                      type="checkbox"
                      id={`${formId}-lib-${lib.id}`}
                      autocomplete="off"
                      checked={libraryIds().includes(lib.id)}
                      onChange={(e) =>
                        setLibraryIds((ids) => (e.currentTarget.checked ? [...ids, lib.id] : ids.filter((x) => x !== lib.id)))
                      }
                    />
                    <label for={`${formId}-lib-${lib.id}`}>{libraryName()(lib.id)}</label>
                  </div>
                )}
              </For>
              <span class="field-hint">{t("householdDialog.librariesHint")}</span>
            </fieldset>
          </Show>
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
                <Show when={userCount() !== undefined}>
                  <span class="household-member">
                    <Icon name="key" size={16} />
                    <span>
                      {t("householdDialog.users", { count: userCount()! })}
                      {" · "}
                      <A href="/users">{t("householdDialog.viewUsers")}</A>
                    </span>
                  </span>
                </Show>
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
