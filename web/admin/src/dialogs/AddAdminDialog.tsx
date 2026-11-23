// "Add administrator" (canvas "BeheerBeheerdersToevoegen"): the username →
// POST /admins. The server makes the temporary password; onAdded hands it to
// the page, which shows it once in TempPasswordDialog. Errors
// (invalid_username, username_taken…) show at the field; the input stays.
// Mount it while it should be open.
import { createSignal, createUniqueId } from "solid-js";
import { api } from "../api/client";
import type { AdminCreated } from "../api/types";
import Button from "../components/Button";
import Dialog from "../components/Dialog";
import Field from "../components/Field";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";

export interface AddAdminDialogProps {
  onClose(): void;
  onAdded(created: AdminCreated): void;
}

export default function AddAdminDialog(props: AddAdminDialogProps) {
  const [username, setUsername] = createSignal("");
  const [check, setCheck] = createSignal<string>();
  const formId = createUniqueId();
  const add = createAction((name: string) => api<AdminCreated>("POST", "/admins", { username: name }));

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const name = username().trim();
    setCheck(name === "" ? t("errors.invalid_username") : undefined);
    if (name === "") return;
    const created = await add.run(name);
    if (created) props.onAdded(created);
  }

  const error = () => check() ?? (add.error() ? errorText(add.error()!) : undefined);

  return (
    <Dialog
      open
      title={t("administrators.add")}
      onClose={() => props.onClose()}
      footer={
        <>
          <Button variant="secondary" onClick={() => props.onClose()}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" type="submit" form={formId} busy={add.pending()}>
            {t("administrators.addSubmit")}
          </Button>
        </>
      }
    >
      <form id={formId} class="form" onSubmit={(e) => void submit(e)} novalidate>
        <p class="dialog-message">{t("administrators.addIntro")}</p>
        <Field
          data-autofocus
          label={t("administrators.username")}
          hint={t("administrators.usernameHint")}
          value={username()}
          maxlength={32}
          autocomplete="off"
          autocapitalize="none"
          spellcheck={false}
          error={error()}
          onInput={(e) => {
            setUsername(e.currentTarget.value);
            setCheck(undefined);
          }}
        />
      </form>
    </Dialog>
  );
}
