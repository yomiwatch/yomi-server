// "Set up" of a subtitle provider: its fields (labels from i18n
// subprovider.<id>.<field>, else the field name), a Test of what is typed
// (nothing is saved; shows the downloads left today) and Save, which sends
// only the changed fields with PUT /subtitles/providers. A secret field
// starts empty ("Saved" when it has a value) and is only sent when typed;
// Remove clears a saved one at once. Closing with typed input asks first.
import { createSignal, For, Show } from "solid-js";
import { api } from "../api/client";
import type { SubtitleProvider, SubtitleProviderField, SubtitleProviderTest } from "../api/types";
import { createAction } from "../forms";
import { errorText, hasKey, t } from "../i18n";
import Button from "./Button";
import Dialog from "./Dialog";
import { createDiscardGuard } from "./DiscardGuard";
import ErrorText from "./ErrorText";
import Field from "./Field";

export interface ProviderDialogProps {
  provider: SubtitleProvider;
  onClose: () => void;
  /** The fields were saved: the providers as the server has them now (the dialog is done). */
  onSaved: (providers: SubtitleProvider[]) => void;
  /** A saved secret was removed: the providers as the server has them now (the dialog stays). */
  onChanged: (providers: SubtitleProvider[]) => void;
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
  const value = (f: SubtitleProviderField) => values()[f.name] ?? "";

  /** The typed fields: a secret one only when typed, the others trimmed. */
  function typed(onlyChanged: boolean): Record<string, string> {
    const out: Record<string, string> = {};
    for (const f of p().fields) {
      const v = f.secret ? value(f) : value(f).trim();
      if (f.secret ? v !== "" : !onlyChanged || v !== (f.value ?? "")) out[f.name] = v;
    }
    return out;
  }

  const dirty = () => Object.keys(typed(true)).length > 0;
  const guard = createDiscardGuard(dirty, () => props.onClose());

  const remove = createAction(async (name: string) => {
    const list = await api<SubtitleProvider[]>("PUT", "/subtitles/providers", { fields: { [p().id]: { [name]: "" } } });
    props.onChanged(list);
    return list;
  });

  const [tested, setTested] = createSignal<SubtitleProviderTest>();
  const test = createAction(async () => {
    setTested(undefined);
    const r = await api<SubtitleProviderTest>("POST", `/subtitles/providers/${p().id}/test`, { fields: typed(false) });
    setTested(r);
    return r;
  });

  const save = createAction(async (fields: Record<string, string>) => {
    const list = await api<SubtitleProvider[]>("PUT", "/subtitles/providers", { fields: { [p().id]: fields } });
    props.onSaved(list);
    return list;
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
              hint={f.secret && f.set ? t("subprovider.saved") : f.optional ? t("subprovider.optional") : undefined}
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
        <ErrorText>{save.error() && errorText(save.error()!)}</ErrorText>
      </form>
      {guard.confirm}
    </Dialog>
  );
}
