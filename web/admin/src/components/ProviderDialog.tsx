// "Set up" of a provider: its fields (labels from i18n
// subprovider.<id>.<field>, else the field name), a Test of what is typed
// when the provider has one (nothing is saved; shows the downloads left
// today) and Save, which sends only the changed fields with PUT /providers/{id}. A secret field
// starts empty ("Saved" when it has a value) and is only sent when typed;
// Remove clears a saved one at once. Closing with typed input asks first.
import { createSignal, For, Show } from "solid-js";
import { api } from "../api/client";
import type { Provider, ProviderField, ProviderTest } from "../api/types";
import { createAction } from "../forms";
import { errorText, hasKey, t } from "../i18n";
import Button from "./Button";
import Dialog from "./Dialog";
import { createDiscardGuard } from "./DiscardGuard";
import ErrorText from "./ErrorText";
import Field from "./Field";

export interface ProviderDialogProps {
  provider: Provider;
  onClose: () => void;
  /** The fields were saved: the provider as the server has it now (the dialog is done). */
  onSaved: (provider: Provider) => void;
  /** A saved secret was removed: the provider as the server has it now (the dialog stays). */
  onChanged: (provider: Provider) => void;
}

/** The label of a provider's field; the field name when not translated. */
export function fieldLabel(providerId: string, field: string): string {
  const key = `subprovider.${providerId}.${field}`;
  return hasKey(key) ? t(key) : field;
}

export default function ProviderDialog(props: ProviderDialogProps) {
  const p = () => props.provider;
  const formId = `provider-form-${props.provider.id}`;
  const [values, setValues] = createSignal<Record<string, string>>(
    Object.fromEntries(props.provider.fields.map((f) => [f.name, f.secret ? "" : (f.value ?? "")])),
  );
  const value = (f: ProviderField) => values()[f.name] ?? "";

  /** The typed fields: a secret one only when typed, the others trimmed. */
  function typed(onlyChanged: boolean): Record<string, string> {
    const out: Record<string, string> = {};
    for (const f of p().fields) {
      const v = f.secret ? value(f) : value(f).trim();
      if (f.secret ? v !== "" : !onlyChanged || v !== (f.value ?? "")) out[f.name] = v;
    }
    return out;
  }

  /** The hint under a field: "Saved", else what the provider says about it, else "Optional". */
  const fieldHint = (f: ProviderField) => {
    if (f.secret && f.set) return t("subprovider.saved");
    if (hasKey(`subprovider.${p().id}.${f.name}.hint`)) return t(`subprovider.${p().id}.${f.name}.hint`);
    return f.optional ? t("subprovider.optional") : undefined;
  };

  const dirty = () => Object.keys(typed(true)).length > 0;
  const guard = createDiscardGuard(dirty, () => props.onClose());

  const remove = createAction(async (name: string) => {
    const updated = await api<Provider>("PUT", `/providers/${p().id}`, { fields: { [name]: "" } });
    props.onChanged(updated);
    return updated;
  });

  const [tested, setTested] = createSignal<ProviderTest>();
  const test = createAction(async () => {
    setTested(undefined);
    const r = await api<ProviderTest>("POST", `/providers/${p().id}/test`, { fields: typed(false) });
    setTested(r);
    return r;
  });

  const save = createAction(async (fields: Record<string, string>) => {
    const updated = await api<Provider>("PUT", `/providers/${p().id}`, { fields });
    props.onSaved(updated);
    return updated;
  });

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const fields = typed(true);
    if (Object.keys(fields).length === 0) {
      props.onClose();
      return;
    }
    void save.run(fields);
  }

  const testText = () => {
    const r = tested();
    if (!r) return undefined;
    return r.remaining === null ? t("subprovider.testedUnknown") : t("subprovider.tested", { n: r.remaining });
  };

  return (
    <Dialog
      open
      title={t("subprovider.dialogTitle", { name: p().name })}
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
      <form id={formId} class="form" onSubmit={submit} novalidate>
        <Show when={hasKey(`subprovider.${p().id}.note`)}>
          <p class="field-hint">{t(`subprovider.${p().id}.note`)}</p>
        </Show>
        <For each={p().fields}>
          {(f, i) => (
            <Field
              data-autofocus={i() === 0 ? true : undefined}
              type={f.secret ? "password" : "text"}
              autocomplete={f.secret ? "new-password" : "off"}
              label={fieldLabel(p().id, f.name)}
              hint={fieldHint(f)}
              maxLength={f.max > 0 ? f.max : undefined}
              value={value(f)}
              onInput={(e) => setValues({ ...values(), [f.name]: e.currentTarget.value })}
              action={
                f.secret && f.set ? (
                  <Button
                    variant="danger"
                    aria-label={t("settings.subRemove", { name: fieldLabel(p().id, f.name) })}
                    busy={remove.pending()}
                    onClick={() => void remove.run(f.name)}
                  >
                    {t("subprovider.removeSecret")}
                  </Button>
                ) : undefined
              }
            />
          )}
        </For>
        <ErrorText>{remove.error() && errorText(remove.error()!)}</ErrorText>
        <Show when={p().testable}>
          <div class="form-actions">
            <Button size="sm" busy={test.pending()} onClick={() => void test.run()}>
              {t("subprovider.test")}
            </Button>
            <Show when={testText()}>
              {(txt) => (
                <span class="success-text" role="status">
                  {txt()}
                </span>
              )}
            </Show>
            <ErrorText>{test.error() && errorText(test.error()!)}</ErrorText>
          </div>
        </Show>
        <ErrorText>{save.error() && errorText(save.error()!)}</ErrorText>
      </form>
      {guard.confirm}
    </Dialog>
  );
}
