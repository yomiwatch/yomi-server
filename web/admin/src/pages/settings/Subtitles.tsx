// Settings → Subtitles: the wanted languages, the subtitle providers (on or
// off, in the order they are tried) and the times of day the server
// searches, with today's downloads. One Save bar for the page: languages
// and times go with PUT /settings, the providers' order and switches with
// PUT /subtitles/providers. A provider's own fields are saved in its Set up
// dialog.
import { createSignal, createUniqueId, For, onMount, Show } from "solid-js";
import { api, ApiError, toApiError } from "../../api/client";
import type { Provider, SubtitleProvider, SubtitleStatus } from "../../api/types";
import Button from "../../components/Button";
import ErrorText from "../../components/ErrorText";
import ProviderDialog from "../../components/ProviderDialog";
import ProviderList from "../../components/ProviderList";
import Switch from "../../components/Switch";
import { errorText, lang, t } from "../../i18n";
import { createSettingsForm } from "../../settingsForm";
import SettingsPage, { createPageFocus, createSaveErrors } from "./SettingsPage";

/** The languages offered (the server takes any ISO 639-1 code). */
export const subtitleLanguageChoices = [
  "nl", "en", "de", "fr", "es", "it", "pt", "sv", "da", "no", "fi", "pl", "cs", "hu", "el", "tr", "ru", "uk", "ar", "he", "ja", "ko", "zh",
];

/** The language's name in the admin screen's language ("Dutch"); the code if unknown. */
export function languageName(code: string): string {
  try {
    return new Intl.DisplayNames([lang()], { type: "language" }).of(code) ?? code;
  } catch {
    return code;
  }
}

/** A time of day the server accepts: HH:MM, 24 hours. */
export const validTime = (v: string) => /^([01]\d|2[0-3]):[0-5]\d$/.test(v);

/** The PUT /settings body of this page: only the fields that changed. */
interface SubtitleChanges {
  subtitleLanguages?: string[];
  subtitleTimes?: string[];
  subtitleAudioSync?: boolean;
}

// Errors of Save shown at their field; the rest in the save bar.
const fieldOf: Record<string, string> = {
  invalid_subtitle_languages: "languages",
  invalid_subtitle_times: "times",
};

export default function Subtitles() {
  const [languages, setLanguages] = createSignal<string[]>([]);
  const [times, setTimes] = createSignal<string[]>([]);
  const [audioSync, setAudioSync] = createSignal(true);
  const audioSyncId = createUniqueId();
  const [newTime, setNewTime] = createSignal("");
  const [timeInvalid, setTimeInvalid] = createSignal(false);
  // The providers as saved, and the page's input: their order and switches.
  const [providers, setProviders] = createSignal<SubtitleProvider[]>();
  const [providersError, setProvidersError] = createSignal<ApiError>();
  const [order, setOrder] = createSignal<string[]>([]);
  const [enabled, setEnabled] = createSignal<Record<string, boolean>>({});
  // The provider whose Set up dialog is open, with its fields (from GET /providers).
  const [setUp, setSetUp] = createSignal<Provider>();
  const [status, setStatus] = createSignal<SubtitleStatus>();
  const focus = createPageFocus();

  /** Puts the saved order and switches back in the input. */
  function resetProviders() {
    const list = providers() ?? [];
    setOrder(list.map((p) => p.id));
    setEnabled(Object.fromEntries(list.map((p) => [p.id, p.enabled])));
  }

  /** The switches that differ from the saved ones. */
  function changedSwitches(): Record<string, boolean> {
    const out: Record<string, boolean> = {};
    for (const p of providers() ?? []) {
      const on = enabled()[p.id] ?? p.enabled;
      if (on !== p.enabled) out[p.id] = on;
    }
    return out;
  }

  const providersDirty = () => {
    const list = providers();
    if (!list) return false;
    return order().join() !== list.map((p) => p.id).join() || Object.keys(changedSwitches()).length > 0;
  };

  const form = createSettingsForm<SubtitleChanges>({
    fill(s) {
      setLanguages(s.subtitleLanguages ?? []);
      setTimes(s.subtitleTimes ?? []);
      setAudioSync(s.subtitleAudioSync !== false);
      setTimeInvalid(false);
    },
    changes(s) {
      const c: SubtitleChanges = {};
      if (languages().join() !== (s.subtitleLanguages ?? []).join()) c.subtitleLanguages = languages();
      if (times().join() !== (s.subtitleTimes ?? []).join()) c.subtitleTimes = times();
      if (audioSync() !== (s.subtitleAudioSync !== false)) c.subtitleAudioSync = audioSync();
      return c;
    },
    onError: () => {
      if (errors.atField()) focus.firstInvalid();
    },
    focusAfterDiscard: focus.afterDiscard,
    extra: {
      dirty: providersDirty,
      async save() {
        const list = await api<SubtitleProvider[]>("PUT", "/subtitles/providers", { order: order(), enabled: changedSwitches() });
        setProviders(list);
        resetProviders();
        void loadStatus();
      },
      discard: resetProviders,
    },
  });
  const errors = createSaveErrors(form, fieldOf, () => false);

  async function loadProviders() {
    setProvidersError(undefined);
    try {
      setProviders(await api<SubtitleProvider[]>("GET", "/subtitles/providers"));
      resetProviders();
    } catch (e) {
      setProvidersError(toApiError(e));
    }
  }

  /** Opens the Set up dialog of a provider (the list of this page has no fields). */
  async function openSetUp(id: string) {
    try {
      const p = (await api<Provider[]>("GET", "/providers")).find((x) => x.id === id);
      if (p) setSetUp(p);
    } catch (e) {
      setProvidersError(toApiError(e));
    }
  }

  /** The rows as the server has them now; the page's order and switches stay. */
  async function refreshProviders() {
    try {
      setProviders(await api<SubtitleProvider[]>("GET", "/subtitles/providers"));
    } catch (e) {
      setProvidersError(toApiError(e));
    }
    void loadStatus(); // a new login can change today's downloads
  }

  async function loadStatus() {
    try {
      const st = await api<SubtitleStatus>("GET", "/subtitles/status");
      setStatus(st.enabled ? st : undefined); // no active provider: the line stays away
    } catch {
      setStatus(undefined); // subtitles_off (no subtitle worker): the line stays away
    }
  }

  onMount(() => {
    void loadProviders();
    void loadStatus();
  });

  /** The provider of an id, with the switch as typed. */
  const provider = (id: string): SubtitleProvider => {
    const p = providers()!.find((x) => x.id === id)!;
    return { ...p, enabled: enabled()[id] ?? p.enabled };
  };

  function move(id: string, by: -1 | 1) {
    const ids = [...order()];
    const i = ids.indexOf(id);
    const j = i + by;
    if (i < 0 || j < 0 || j >= ids.length) return;
    [ids[i], ids[j]] = [ids[j], ids[i]];
    setOrder(ids);
  }

  function addLanguage(code: string) {
    if (code && !languages().includes(code)) setLanguages([...languages(), code]);
  }

  function addTime() {
    const v = newTime().trim();
    if (!validTime(v)) {
      setTimeInvalid(true);
      return;
    }
    setTimeInvalid(false);
    if (!times().includes(v)) setTimes([...times(), v].sort());
    setNewTime("");
  }

  const todayText = () => {
    const st = status();
    if (!st) return undefined;
    if (st.running) return t("settings.subRunning");
    return st.remaining === null
      ? t("settings.subTodayUnknown", { n: st.downloadedToday })
      : t("settings.subToday", { n: st.downloadedToday, max: st.downloadedToday + st.remaining });
  };

  const timesError = () => (timeInvalid() ? t("errors.invalid_subtitle_times") : errors.field("times"));

  return (
    <SettingsPage
      section="subtitles"
      form={form}
      focus={focus}
      barError={errors.bar()}
      dialogs={
        <Show when={setUp()}>
          {(p) => (
            <ProviderDialog
              provider={p()}
              onClose={() => setSetUp(undefined)}
              onSaved={() => {
                setSetUp(undefined);
                void refreshProviders();
              }}
              onChanged={(updated) => {
                setSetUp(updated);
                void refreshProviders();
              }}
            />
          )}
        </Show>
      }
    >
      {() => (
        <>
          <section class="card" aria-labelledby="settings-sub-languages">
            <h2 id="settings-sub-languages">{t("settings.subLanguages")}</h2>
            <p class="settings-note">{t("settings.subLanguagesIntro")}</p>
            <div class="chip-row">
              <For each={languages()} fallback={<span class="field-hint">{t("settings.subLanguagesNone")}</span>}>
                {(code) => (
                  <span class="chip">
                    {languageName(code)}
                    <button
                      type="button"
                      class="chip-remove"
                      aria-label={t("settings.subRemove", { name: languageName(code) })}
                      onClick={() => setLanguages(languages().filter((l) => l !== code))}
                    >
                      ✕
                    </button>
                  </span>
                )}
              </For>
            </div>
            <select
              class="input select"
              aria-label={t("settings.subAddLanguage")}
              aria-invalid={errors.field("languages") ? "true" : undefined}
              aria-describedby={errors.field("languages") ? "settings-sub-languages-error" : undefined}
              value=""
              onChange={(e) => {
                addLanguage(e.currentTarget.value);
                e.currentTarget.value = "";
              }}
            >
              <option value="">{t("settings.subChooseLanguage")}</option>
              <For each={subtitleLanguageChoices.filter((c) => !languages().includes(c))}>
                {(c) => <option value={c}>{languageName(c)}</option>}
              </For>
            </select>
            <ErrorText id="settings-sub-languages-error">{errors.field("languages")}</ErrorText>
          </section>

          <section class="card" aria-labelledby="settings-sub-providers">
            <h2 id="settings-sub-providers">{t("settings.subProviders")}</h2>
            <p class="settings-note">{t("settings.subProvidersIntro")}</p>
            <Show when={providersError()}>
              {(e) => (
                <div class="form-actions">
                  <ErrorText>{errorText(e())}</ErrorText>
                  <Button size="sm" onClick={() => void loadProviders()}>
                    {t("common.retry")}
                  </Button>
                </div>
              )}
            </Show>
            <Show when={providers()}>
              <ProviderList
                order={order()}
                provider={provider}
                onToggle={(id, on) => setEnabled({ ...enabled(), [id]: on })}
                onMove={move}
                onSetUp={(p) => void openSetUp(p.id)}
              />
            </Show>
          </section>

          <section class="card" aria-labelledby="settings-sub-times">
            <h2 id="settings-sub-times">{t("settings.subTimes")}</h2>
            <div class="chip-row">
              <For each={times()}>
                {(time) => (
                  <span class="chip">
                    {time}
                    <button
                      type="button"
                      class="chip-remove"
                      aria-label={t("settings.subRemove", { name: time })}
                      onClick={() => setTimes(times().filter((x) => x !== time))}
                    >
                      ✕
                    </button>
                  </span>
                )}
              </For>
            </div>
            <div class="input-group">
              <input
                class="input"
                type="time"
                aria-label={t("settings.subAddTime")}
                aria-invalid={timesError() ? "true" : undefined}
                aria-describedby={timesError() ? "settings-sub-times-error" : undefined}
                value={newTime()}
                onInput={(e) => setNewTime(e.currentTarget.value)}
                onKeyDown={(e) => {
                  // Enter adds the time instead of saving the whole form.
                  if (e.key === "Enter") {
                    e.preventDefault();
                    addTime();
                  }
                }}
              />
              <Button size="sm" onClick={addTime}>
                {t("settings.subAddTimeButton")}
              </Button>
            </div>
            <ErrorText id="settings-sub-times-error">{timesError()}</ErrorText>
            <Show when={todayText()}>
              {(txt) => (
                <p class="settings-note" role="status">
                  {txt()}
                  <Show when={status()?.nextRun}>
                    {(at) => <> · {t("settings.subNextRun", { when: new Date(at() * 1000).toLocaleString(lang()) })}</>}
                  </Show>
                </p>
              )}
            </Show>
          </section>

          <section class="card" aria-label={t("settings.subtitleAudioSync")}>
            <div class="settings-row">
              <Switch
                id={audioSyncId}
                labelledBy={`${audioSyncId}-text`}
                describedBy={`${audioSyncId}-hint`}
                checked={audioSync()}
                onChange={setAudioSync}
              />
              <span id={`${audioSyncId}-text`}>{t("settings.subtitleAudioSync")}</span>
            </div>
            <p class="settings-note" id={`${audioSyncId}-hint`}>
              {t("settings.subtitleAudioSyncHint")}
            </p>
          </section>
        </>
      )}
    </SettingsPage>
  );
}
