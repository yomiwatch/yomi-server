// Settings → Metadata: which TMDB key fetches covers and descriptions, the
// default one (Yomi Connect's or the build's) or an own key. Removing a
// saved own key asks first and applies at once (not with Save).
import { createSignal, Show } from "solid-js";
import { api } from "../../api/client";
import type { Settings } from "../../api/types";
import Button from "../../components/Button";
import ConfirmDialog from "../../components/ConfirmDialog";
import Field from "../../components/Field";
import RadioCard from "../../components/RadioCard";
import { createAction } from "../../forms";
import { errorText, t } from "../../i18n";
import { createSettingsForm } from "../../settingsForm";
import SettingsPage, { createPageFocus, createSaveErrors } from "./SettingsPage";

/** The PUT /settings body of this page: only the fields that changed. */
interface MetadataChanges {
  tmdbKey?: string;
}

// Errors of Save shown at their field; the rest in the save bar.
const fieldOf: Record<string, string> = {
  invalid_tmdb_key: "tmdbKey",
};

export default function Metadata() {
  const [tmdbChoice, setTmdbChoice] = createSignal<"default" | "own">("default");
  const [tmdbKey, setTmdbKey] = createSignal("");
  // "Own key" with an empty field (and none saved) is a mistake, not a no-op.
  const [tmdbKeyEmpty, setTmdbKeyEmpty] = createSignal(false);
  // TMDB own key removal.
  const [removeOpen, setRemoveOpen] = createSignal(false);
  const focus = createPageFocus();

  const form = createSettingsForm<MetadataChanges>({
    fill(s) {
      setTmdbChoice(s.hasOwnTmdbKey ? "own" : "default");
      setTmdbKey("");
      setTmdbKeyEmpty(false);
    },
    changes() {
      const c: MetadataChanges = {};
      const key = tmdbKey().trim();
      if (tmdbChoice() === "own" && key !== "") c.tmdbKey = key;
      return c;
    },
    alsoDirty: (s) => tmdbChoice() !== (s.hasOwnTmdbKey ? "own" : "default"),
    check(s) {
      if (tmdbChoice() === "own" && !s.hasOwnTmdbKey && tmdbKey().trim() === "") {
        setTmdbKeyEmpty(true);
        focus.firstInvalid();
        return false;
      }
      return true;
    },
    onError: () => {
      if (errors.atField()) focus.firstInvalid();
    },
    focusAfterDiscard: focus.afterDiscard,
  });
  const errors = createSaveErrors(form, fieldOf, tmdbKeyEmpty);
  const settings = form.settings;

  const removeKey = createAction(async () => {
    const s = await api<Settings>("PUT", "/settings", { tmdbKey: "" });
    form.fill(s);
    setRemoveOpen(false);
    return s;
  });

  function chooseTmdb(choice: "default" | "own") {
    setTmdbChoice(choice);
    // Going back from a saved own key deletes it: ask first.
    if (choice === "default" && settings()?.hasOwnTmdbKey) setRemoveOpen(true);
  }

  function closeRemove() {
    setRemoveOpen(false);
    removeKey.reset();
    if (settings()?.hasOwnTmdbKey) setTmdbChoice("own");
  }

  /** The non-own choice: the key Yomi Connect or the build provides, or none. */
  const tmdbDefault = () => {
    const s = settings();
    if (s?.tmdbKeySource === "connect") return { title: t("settings.tmdbConnect"), hint: t("settings.tmdbBuiltinHint") };
    if (s?.tmdbKeySource === "") return { title: t("settings.tmdbNone"), hint: t("settings.tmdbNoneHint") };
    // "builtin", or "own" (the fallback behind an own key isn't reported).
    return { title: t("settings.tmdbBuiltin"), hint: t("settings.tmdbBuiltinHint") };
  };

  const tmdbSourceText = () => {
    const src = settings()?.tmdbKeySource ?? "";
    return t(`settings.tmdbSource.${src === "" ? "none" : src}`);
  };

  return (
    <SettingsPage
      section="metadata"
      form={form}
      focus={focus}
      barError={errors.bar()}
      dialogs={
        <ConfirmDialog
          open={removeOpen()}
          title={t("settings.tmdbRemoveTitle")}
          message={t("settings.tmdbRemoveMessage")}
          confirmLabel={t("settings.tmdbRemove")}
          danger
          busy={removeKey.pending()}
          error={removeKey.error() && errorText(removeKey.error()!)}
          onConfirm={() => void removeKey.run()}
          onClose={closeRemove}
        />
      }
    >
      {(s) => (
        <section class="card" aria-labelledby="settings-tmdb">
          <h2 id="settings-tmdb">{t("settings.tmdbTitle")}</h2>
          <p class="settings-note">{tmdbSourceText()}</p>
          <div class="radio-group" role="radiogroup" aria-labelledby="settings-tmdb">
            <RadioCard
              name="tmdb"
              checked={tmdbChoice() === "default"}
              title={tmdbDefault().title}
              hint={tmdbDefault().hint}
              onSelect={() => chooseTmdb("default")}
            />
            <RadioCard
              name="tmdb"
              checked={tmdbChoice() === "own"}
              title={t("settings.tmdbOwn")}
              hint={t("settings.tmdbOwnHint")}
              onSelect={() => chooseTmdb("own")}
            />
          </div>
          <Show when={tmdbChoice() === "own"}>
            <div class="radio-indent">
              <Field
                class="field-mono"
                type="password"
                autocomplete="new-password"
                label={t("settings.tmdbKey")}
                hint={s().hasOwnTmdbKey ? t("settings.tmdbKeySaved") : undefined}
                value={tmdbKey()}
                error={tmdbKeyEmpty() ? t("settings.tmdbKeyEmpty") : errors.field("tmdbKey")}
                onInput={(e) => {
                  setTmdbKey(e.currentTarget.value);
                  setTmdbKeyEmpty(false);
                }}
              />
              <Show when={s().hasOwnTmdbKey}>
                <div>
                  <Button size="sm" variant="danger" onClick={() => setRemoveOpen(true)}>
                    {t("settings.tmdbRemove")}
                  </Button>
                </div>
              </Show>
            </div>
          </Show>
          <p class="settings-attribution">{t("settings.tmdbAttribution")}</p>
        </section>
      )}
    </SettingsPage>
  );
}
