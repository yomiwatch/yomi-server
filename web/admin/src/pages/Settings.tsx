// Settings → Subtitles (for now; the other sections have pages of their own
// under pages/settings): one Save that sends only the changed fields, in a
// bar at the bottom that only shows while something changed. Leaving the
// page with unsaved input asks first (DiscardGuard).
import { createSignal, createUniqueId, onCleanup, onMount, Show } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { Settings as SettingsData } from "../api/types";
import Button from "../components/Button";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import PageLoading from "../components/PageLoading";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { cachedSettings, loadSettings } from "../settings";
import { savedNoticeMs } from "../settingsForm";
import AppPage from "./AppPage";
import SubtitleSettings from "./SubtitleSettings";

/** The PUT /settings body: only the fields that changed. */
export interface SettingsChanges {
  openSubtitlesKey?: string;
  openSubtitlesUser?: string;
  openSubtitlesPassword?: string;
  subtitleLanguages?: string[];
  subtitleTimes?: string[];
}

export default function Settings() {
  const [settings, setSettings] = createSignal<SettingsData>();
  const [loadError, setLoadError] = createSignal<ApiError>();
  const [saved, setSaved] = createSignal(false);
  // Subtitles: key and password are write-only (empty = unchanged).
  const [osKey, setOsKey] = createSignal("");
  const [osUser, setOsUser] = createSignal("");
  const [osPassword, setOsPassword] = createSignal("");
  const [subLanguages, setSubLanguages] = createSignal<string[]>([]);
  const [subTimes, setSubTimes] = createSignal<string[]>([]);

  let heading: HTMLHeadingElement | undefined;
  let form: HTMLFormElement | undefined;
  // The control last changed: Discard gives it the focus back.
  let lastEdited: HTMLElement | undefined;
  let savedNotice: HTMLSpanElement | undefined;
  let bar: HTMLDivElement | undefined;
  const barTextId = createUniqueId();
  let savedTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(savedTimer));

  /** Puts the server's settings in the form (after loading or saving). */
  function fill(s: SettingsData) {
    setSettings(s);
    setOsKey("");
    setOsUser(s.openSubtitlesUser ?? "");
    setOsPassword("");
    setSubLanguages(s.subtitleLanguages ?? []);
    setSubTimes(s.subtitleTimes ?? []);
  }

  async function load() {
    setLoadError(undefined);
    try {
      // Fresh, or the request the navigation started on this page load.
      const s = await loadSettings(0);
      // Shown from an earlier visit and changed meanwhile: keep the input.
      if (dirty()) return;
      fill(s);
    } catch (e) {
      setLoadError(toApiError(e));
    }
  }
  // Settings known from an earlier visit show at once; load() refreshes them.
  const kept = cachedSettings();
  if (kept) fill(kept);
  onMount(() => void load());

  /** The changed fields. */
  function changes(s: SettingsData): SettingsChanges {
    const c: SettingsChanges = {};
    if (osKey().trim() !== "") c.openSubtitlesKey = osKey().trim();
    if (osUser().trim() !== (s.openSubtitlesUser ?? "")) c.openSubtitlesUser = osUser().trim();
    if (osPassword() !== "") c.openSubtitlesPassword = osPassword();
    if (subLanguages().join() !== (s.subtitleLanguages ?? []).join()) c.subtitleLanguages = subLanguages();
    if (subTimes().join() !== (s.subtitleTimes ?? []).join()) c.subtitleTimes = subTimes();
    return c;
  }

  /** Input that Save would still send (the save bar shows while true). */
  const dirty = () => {
    const s = settings();
    return !!s && Object.keys(changes(s)).length > 0;
  };
  const guard = createDiscardGuard(dirty);

  function showSaved() {
    setSaved(true);
    clearTimeout(savedTimer);
    savedTimer = setTimeout(() => setSaved(false), savedNoticeMs);
  }

  const save = createAction(async (c: SettingsChanges) => {
    const s = await api<SettingsData>("PUT", "/settings", c);
    fill(s);
    return s;
  });

  async function onSave(e: SubmitEvent) {
    e.preventDefault();
    const s = settings();
    if (!s) return;
    setSaved(false);
    const c = changes(s);
    if (Object.keys(c).length === 0) {
      showSaved();
      return;
    }
    // Save disappears with the bar: the focus goes on to "Settings saved.".
    const focusInBar = !!bar && bar.contains(document.activeElement);
    await save.run(c);
    if (save.error()) {
      if (hasFieldError()) focusFirstInvalid();
      return;
    }
    showSaved();
    if (focusInBar) savedNotice?.focus();
  }

  /** Puts the saved settings back in the form. */
  function discard() {
    const s = settings();
    if (!s) return;
    fill(s);
    save.reset();
    setSaved(false);
    // Discard goes with the bar: the focus goes back to where the change
    // was, without scrolling.
    const target = lastEdited?.isConnected ? lastEdited : heading;
    target?.focus({ preventScroll: true });
  }

  /** Moves the focus (and the view) to the first field marked invalid. */
  function focusFirstInvalid() {
    const el = form?.querySelector<HTMLElement>('[aria-invalid="true"]');
    if (!el) return;
    el.focus({ preventScroll: true });
    el.scrollIntoView?.({ block: "center" });
  }

  // Errors of Save shown at their field; the rest in the save bar.
  const fieldOf: Record<string, string> = {
    invalid_opensubtitles_credentials: "osKey",
    invalid_subtitle_languages: "subLanguages",
    invalid_subtitle_times: "subTimes",
  };
  const fieldError = (field: string) => {
    const e = save.error();
    return e && fieldOf[e.code] === field ? errorText(e) : undefined;
  };
  const generalError = () => {
    const e = save.error();
    return e && !fieldOf[e.code] ? errorText(e) : undefined;
  };
  /** An error of Save is shown at a field (the bar points there). */
  const hasFieldError = () => {
    const e = save.error();
    return !!(e && fieldOf[e.code]);
  };

  return (
    <AppPage nav="settings" section="subtitles">
      <header class="page-header">
        <h1 ref={heading} tabindex="-1">
          {t("nav.settings.subtitles")}
        </h1>
      </header>

      <Show when={loadError()}>
        {(e) => (
          <div class="form-actions">
            <ErrorText>{errorText(e())}</ErrorText>
            <Button size="sm" onClick={() => void load()}>
              {t("common.retry")}
            </Button>
          </div>
        )}
      </Show>
      <Show when={!settings() && !loadError()}>
        <PageLoading />
      </Show>

      <Show when={settings()}>
        {(s) => (
          <form
            class="settings-form"
            ref={form}
            onSubmit={(e) => void onSave(e)}
            onInput={(e) => (lastEdited = e.target as HTMLElement)}
            onChange={(e) => (lastEdited = e.target as HTMLElement)}
            novalidate
          >
            <SubtitleSettings
              settings={s()}
              key={osKey()}
              setKey={setOsKey}
              user={osUser()}
              setUser={setOsUser}
              password={osPassword()}
              setPassword={setOsPassword}
              languages={subLanguages()}
              setLanguages={setSubLanguages}
              times={subTimes()}
              setTimes={setSubTimes}
              keyError={fieldError("osKey")}
              languagesError={fieldError("subLanguages")}
              timesError={fieldError("subTimes")}
              onSettings={setSettings}
              dirty={dirty()}
            />

            <Show when={dirty() || save.pending() || saved()}>
              <div
                class="save-bar"
                classList={{ "save-bar-dirty": dirty() || save.pending() }}
                ref={bar}
                role="region"
                aria-labelledby={barTextId}
              >
                <Show
                  when={dirty() || save.pending()}
                  fallback={
                    <span class="save-bar-text success-text" id={barTextId} ref={savedNotice} tabindex="-1" role="status">
                      {t("settings.saved")}
                    </span>
                  }
                >
                  <span class="save-bar-text" id={barTextId}>
                    {t("settings.unsaved")}
                  </span>
                  <ErrorText class="save-bar-error">{generalError() ?? (hasFieldError() ? t("settings.checkFields") : undefined)}</ErrorText>
                  <div class="save-bar-actions">
                    <Button disabled={save.pending()} onClick={discard}>
                      {t("settings.discard")}
                    </Button>
                    <Button type="submit" variant="primary" busy={save.pending()}>
                      {t("common.save")}
                    </Button>
                  </div>
                </Show>
              </div>
            </Show>
          </form>
        )}
      </Show>
      {guard.confirm}
    </AppPage>
  );
}
