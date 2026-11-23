// "Change" a paired device: its name and (with more than one household) its
// household → PUT /devices/{id} with only the fields that changed. Moving a
// TV ends the sessions of the old household's profiles on it at once (the
// hint says so). Closing it with unsaved input asks first.
// Mount it while it should be open (it reads `device` once).
import { createSignal, createUniqueId, Show } from "solid-js";
import { api } from "../api/client";
import type { Device, Household } from "../api/types";
import Button from "../components/Button";
import Dialog from "../components/Dialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Select from "../components/Select";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";

/** The longest device name the server accepts. */
const maxNameLength = 60;

export interface DeviceDialogProps {
  device: Device;
  households: Household[];
  onClose(): void;
  /** Saved; the dialog should close. */
  onChanged(): void;
}

export default function DeviceDialog(props: DeviceDialogProps) {
  const device = props.device;
  const [name, setName] = createSignal(device.name);
  const [household, setHousehold] = createSignal(String(device.householdId));
  const [nameCheck, setNameCheck] = createSignal<string>();
  const formId = createUniqueId();
  const dirty = () => name().trim() !== device.name || Number(household()) !== device.householdId;
  const guard = createDiscardGuard(dirty, () => props.onClose());

  const save = createAction((body: { name?: string; householdId?: number }) =>
    api<Device>("PUT", `/devices/${device.id}`, body).then(() => true),
  );

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const n = name().trim();
    const problem = n === "" || n.length > maxNameLength ? t("errors.invalid_device_name") : undefined;
    setNameCheck(problem);
    if (problem) return;
    const body: { name?: string; householdId?: number } = {};
    if (n !== device.name) body.name = n;
    const h = Number(household());
    if (h !== device.householdId) body.householdId = h;
    if (Object.keys(body).length === 0) {
      props.onClose();
      return;
    }
    if (await save.run(body)) {
      props.onChanged();
      props.onClose();
    }
  }

  // Name errors show at the name, household errors at the select, the rest below.
  const code = () => save.error()?.code;
  const nameError = () => nameCheck() ?? (code() === "invalid_device_name" ? errorText(save.error()!) : undefined);
  const householdError = () => (code() === "household_not_found" && props.households.length > 1 ? errorText(save.error()!) : undefined);
  const otherError = () => (save.error() && !nameError() && !householdError() ? errorText(save.error()!) : undefined);

  return (
    <Dialog
      open
      title={t("devices.dialogTitle")}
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
        <Field
          data-autofocus
          label={t("devices.name")}
          hint={t("devices.nameHint")}
          value={name()}
          maxlength={maxNameLength}
          autocomplete="off"
          error={nameError()}
          onInput={(e) => {
            setName(e.currentTarget.value);
            setNameCheck(undefined);
          }}
        />
        <Show when={props.households.length > 1}>
          <Select
            label={t("devices.household")}
            hint={t("devices.householdHint")}
            options={props.households.map((h) => ({ value: String(h.id), label: h.name }))}
            value={household()}
            onChange={setHousehold}
            error={householdError()}
          />
        </Show>
        <ErrorText>{otherError()}</ErrorText>
      </form>
      {guard.confirm}
    </Dialog>
  );
}
