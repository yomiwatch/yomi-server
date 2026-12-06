// The "Subtitles" card of Settings: OpenSubtitles key and login (write-only:
// the server says only whether they are set), wanted languages and run
// times. The values and their Save belong to Settings (one Save for the
// page); this card adds the Test button and the day's download count, which
// use the saved settings, so they only appear once a key is saved.
import { createEffect, createSignal, createUniqueId, For, on, Show } from "solid-js";
import { api } from "../api/client";
import type { Settings, SubtitleQuota, SubtitleStatus } from "../api/types";
import Button from "../components/Button";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import { createAction } from "../forms";
import { errorText, lang, t } from "../i18n";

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

export interface SubtitleSettingsProps {
  settings: Settings;
  key: string;
  setKey: (v: string) => void;
  user: string;
  setUser: (v: string) => void;
  password: string;
  setPassword: (v: string) => void;
  languages: string[];
  setLanguages: (v: string[]) => void;
  times: string[];
  setTimes: (v: string[]) => void;
  /** Translated errors of Save for the key and login, languages and times. */
  keyError?: string;
  languagesError?: string;
  timesError?: string;
  /** The server's settings after the key was removed. */
  onSettings: (s: Settings) => void;
  /** Whether unsaved input is waiting (the Test button uses the saved values). */
  dirty: boolean;
}

export default function SubtitleSettings(props: SubtitleSettingsProps) {
  const [newTime, setNewTime] = createSignal("");
  const [timeInvalid, setTimeInvalid] = createSignal(false);
  const [status, setStatus] = createSignal<SubtitleStatus>();
  const [quota, setQuota] = createSignal<SubtitleQuota>();
  const headingId = createUniqueId();
  const keySaved = () => props.settings.openSubtitlesKeySet === true;

  async function loadStatus() {
    if (!keySaved()) {
      setStatus(undefined);
      return;
    }
    try {
      setStatus(await api<SubtitleStatus>("GET", "/subtitles/status"));
    } catch {
      setStatus(undefined); // subtitles_off or no worker: the line stays away
    }
  }
  // Also when a key gets saved (or removed) after the page loaded.
  createEffect(on(keySaved, () => void loadStatus()));

  const test = createAction(async () => {
    setQuota(undefined);
    const q = await api<SubtitleQuota>("POST", "/subtitles/test");
    setQuota(q);
    void loadStatus();
    return q;
  });

  const removeKey = createAction(async () => {
    const s = await api<Settings>("PUT", "/settings", { openSubtitlesKey: "" });
    props.onSettings(s);
    setStatus(undefined);
    setQuota(undefined);
    return s;
  });

  const removePassword = createAction(async () => {
    const s = await api<Settings>("PUT", "/settings", { openSubtitlesPassword: "" });
    props.onSettings(s);
    return s;
  });

  function addLanguage(code: string) {
    if (code && !props.languages.includes(code)) props.setLanguages([...props.languages, code]);
  }

  function addTime() {
    const v = newTime().trim();
    if (!validTime(v)) {
      setTimeInvalid(true);
      return;
    }
    setTimeInvalid(false);
    if (!props.times.includes(v)) props.setTimes([...props.times, v].sort());
    setNewTime("");
  }

  const todayText = () => {
    const st = status();
    if (!st) return undefined;
    if (st.running) return t("settings.osRunning");
    return st.remaining === null
      ? t("settings.osTodayUnknown", { n: st.downloadedToday })
      : t("settings.osToday", { n: st.downloadedToday, max: st.downloadedToday + st.remaining });
  };

  const testText = () => {
    const q = quota();
    if (!q) return undefined;
    return q.remaining === null ? t("settings.osTestedUnknown") : t("settings.osTested", { n: q.remaining });
  };

  return (
    <section class="card" aria-labelledby={headingId}>
      <h2 id={headingId}>{t("settings.subtitlesTitle")}</h2>
      <p class="settings-note">{t("settings.subtitlesIntro")}</p>
      <Field
        class="field-mono"
        type="password"
        autocomplete="new-password"
        label={t("settings.osKey")}
        hint={keySaved() ? t("settings.osKeySaved") : undefined}
        value={props.key}
        error={props.keyError}
        onInput={(e) => props.setKey(e.currentTarget.value)}
      />
      <Show when={keySaved()}>
        <div>
          <Button size="sm" variant="danger" busy={removeKey.pending()} onClick={() => void removeKey.run()}>
            {t("settings.osKeyRemove")}
          </Button>
          <ErrorText>{removeKey.error() && errorText(removeKey.error()!)}</ErrorText>
        </div>
      </Show>
      <div class="form-row settings-row">
        <Field
          label={t("settings.osUser")}
          autocomplete="off"
          value={props.user}
          onInput={(e) => props.setUser(e.currentTarget.value)}
        />
        <Field
          type="password"
          autocomplete="new-password"
          label={t("settings.osPassword")}
          hint={props.settings.openSubtitlesPasswordSet ? t("settings.osPasswordSaved") : t("settings.osLoginHint")}
          value={props.password}
          onInput={(e) => props.setPassword(e.currentTarget.value)}
        />
      </div>
      <Show when={props.settings.openSubtitlesPasswordSet}>
        <div>
          <Button size="sm" variant="danger" busy={removePassword.pending()} onClick={() => void removePassword.run()}>
            {t("settings.osPasswordRemove")}
          </Button>
          <ErrorText>{removePassword.error() && errorText(removePassword.error()!)}</ErrorText>
        </div>
      </Show>
      <div class="form-actions">
        <Button size="sm" busy={test.pending()} disabled={!keySaved() || props.dirty} onClick={() => void test.run()}>
          {t("settings.osTest")}
        </Button>
        <Show when={props.dirty}>
          <span class="field-hint">{t("settings.osTestHint")}</span>
        </Show>
        <Show when={testText()}>
          {(txt) => (
            <span class="success-text" role="status">
              {txt()}
            </span>
          )}
        </Show>
        <ErrorText>{test.error() && errorText(test.error()!)}</ErrorText>
      </div>

      <div class="field" role="group" aria-labelledby={`${headingId}-languages`}>
        <span class="field-label" id={`${headingId}-languages`}>
          {t("settings.osLanguages")}
        </span>
        <div class="chip-row">
          <For each={props.languages} fallback={<span class="field-hint">{t("settings.osLanguagesNone")}</span>}>
            {(code) => (
              <span class="chip">
                {languageName(code)}
                <button
                  type="button"
                  class="chip-remove"
                  aria-label={t("settings.osRemove", { name: languageName(code) })}
                  onClick={() => props.setLanguages(props.languages.filter((l) => l !== code))}
                >
                  ✕
                </button>
              </span>
            )}
          </For>
        </div>
        <select
          class="input select"
          aria-label={t("settings.osAddLanguage")}
          value=""
          onChange={(e) => {
            addLanguage(e.currentTarget.value);
            e.currentTarget.value = "";
          }}
        >
          <option value="">{t("settings.osChooseLanguage")}</option>
          <For each={subtitleLanguageChoices.filter((c) => !props.languages.includes(c))}>
            {(c) => <option value={c}>{languageName(c)}</option>}
          </For>
        </select>
        <ErrorText>{props.languagesError}</ErrorText>
      </div>

      <div class="field" role="group" aria-labelledby={`${headingId}-times`}>
        <span class="field-label" id={`${headingId}-times`}>
          {t("settings.osTimes")}
        </span>
        <div class="chip-row">
          <For each={props.times}>
            {(time) => (
              <span class="chip">
                {time}
                <button
                  type="button"
                  class="chip-remove"
                  aria-label={t("settings.osRemove", { name: time })}
                  onClick={() => props.setTimes(props.times.filter((x) => x !== time))}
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
            aria-label={t("settings.osAddTime")}
            aria-invalid={timeInvalid() || props.timesError ? "true" : undefined}
            aria-describedby={timeInvalid() || props.timesError ? `${headingId}-times-error` : undefined}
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
            {t("settings.osAddTimeButton")}
          </Button>
        </div>
        <ErrorText id={`${headingId}-times-error`}>{timeInvalid() ? t("errors.invalid_subtitle_times") : props.timesError}</ErrorText>
      </div>

      <Show when={todayText()}>
        {(txt) => (
          <p class="settings-note" role="status">
            {txt()}
            <Show when={status()?.nextRun}>
              {(at) => <> · {t("settings.osNextRun", { when: new Date(at() * 1000).toLocaleString(lang()) })}</>}
            </Show>
          </p>
        )}
      </Show>
    </section>
  );
}
