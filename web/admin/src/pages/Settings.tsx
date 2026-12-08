// Settings: general (with the rating
// country), TMDB, transcoding and the address and pairing section share one
// Save that sends only the changed fields. Save and Discard sit in a bar at
// the bottom that only shows while something changed. The address applies
// at once (no restart); its section shows the Yomi Connect status from GET
// /status. A custom URL from YOMI_CUSTOM_URL wins over the setting and is
// shown read-only. Leaving the page with unsaved input asks first
// (DiscardGuard). At the top of General, outside the Save, the admin
// screen's language (per browser, applies at once).
import { createSignal, createUniqueId, onCleanup, onMount, Show } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { AddressMode, HardwareKind, HardwareResult, Settings as SettingsData, StatusConnect } from "../api/types";
import { setServerName } from "../auth";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import RadioCard from "../components/RadioCard";
import Select from "../components/Select";
import Switch from "../components/Switch";
import PageLoading from "../components/PageLoading";
import { hardwareName, longDate } from "../events";
import { createAction } from "../forms";
import { errorText, lang, setLang, t, type Lang } from "../i18n";
import { connectErrorText } from "../connectError";
import { metadataLanguageOptions, uiLanguages } from "../locale";
import { countryName, useRatingSystems } from "../ratings";
import { cachedSettings, loadSettings } from "../settings";
import { refreshStatus, useStatus } from "../status";
import AppPage from "./AppPage";
import InternetSection from "./InternetSection";
import SubtitleSettings from "./SubtitleSettings";

/** The PUT /settings body: only the fields that changed. */
export interface SettingsChanges {
  serverName?: string;
  metadataLanguage?: string;
  ratingCountry?: string;
  tmdbKey?: string;
  addressMode?: AddressMode;
  customUrl?: string;
  transcodeVideo?: boolean;
  updateCheck?: boolean;
  announceLan?: boolean;
  hardwareMode?: string;
  maxTranscodes?: number | null;
  uploadMbps?: number | null;
  openSubtitlesKey?: string;
  openSubtitlesUser?: string;
  openSubtitlesPassword?: string;
  subtitleLanguages?: string[];
  subtitleTimes?: string[];
}

/** Hardware test: allow its 2 minutes plus some slack before giving up. */
const hardwareTestTimeoutMs = 130_000;

/** How long "Settings saved." stays in the bar. */
export const savedNoticeMs = 4_000;

export default function Settings() {
  const status = useStatus();
  const [settings, setSettings] = createSignal<SettingsData>();
  const [loadError, setLoadError] = createSignal<ApiError>();

  // The main form.
  const [serverName, setServerNameInput] = createSignal("");
  const [metadataLanguage, setMetadataLanguage] = createSignal("");
  const [ratingCountry, setRatingCountry] = createSignal("");
  // The rating countries offered (shared with the rating labels, ratings.ts);
  // without them the current one stays.
  const ratings = useRatingSystems();
  const [tmdbChoice, setTmdbChoice] = createSignal<"default" | "own">("default");
  const [tmdbKey, setTmdbKey] = createSignal("");
  const [transcodeVideo, setTranscodeVideo] = createSignal(true);
  const [updateCheck, setUpdateCheck] = createSignal(true);
  const [announceLan, setAnnounceLan] = createSignal(true);
  const [hardwareMode, setHardwareMode] = createSignal("auto");
  const [uploadText, setUploadText] = createSignal("");
  const [maxText, setMaxText] = createSignal("");
  const [useDocker, setUseDocker] = createSignal(false);
  const [maxError, setMaxError] = createSignal("");
  const [tmdbKeyEmpty, setTmdbKeyEmpty] = createSignal(false);
  const [saved, setSaved] = createSignal(false);
  // Subtitles: key and password are write-only (empty = unchanged).
  const [osKey, setOsKey] = createSignal("");
  const [osUser, setOsUser] = createSignal("");
  const [osPassword, setOsPassword] = createSignal("");
  const [subLanguages, setSubLanguages] = createSignal<string[]>([]);
  const [subTimes, setSubTimes] = createSignal<string[]>([]);

  // TMDB own key removal.
  const [removeOpen, setRemoveOpen] = createSignal(false);

  // Hardware test.
  const [testedKind, setTestedKind] = createSignal<HardwareKind>();

  // The address section.
  const [addressMode, setAddressMode] = createSignal<AddressMode>("unset");
  const [customUrl, setCustomUrl] = createSignal("");
  // "Own address" with an empty field is a mistake, not "clear the address".
  const [addressEmpty, setAddressEmpty] = createSignal(false);
  // Switching to "Not set up": the choice to go back to on Cancel.
  const [unsetFrom, setUnsetFrom] = createSignal<AddressMode>();
  // On a VPS (from GET /internet, via InternetSection) "Not set up" would
  // lock everyone out, and a wrong own address makes the admin screen
  // unreachable: Save asks first (the changes waiting for that answer).
  const [vps, setVps] = createSignal(false);
  const [vpsAddress, setVpsAddress] = createSignal<SettingsChanges>();

  let heading: HTMLHeadingElement | undefined;
  let form: HTMLFormElement | undefined;
  // The control last changed: Discard gives it the focus back.
  let lastEdited: HTMLElement | undefined;
  let savedNotice: HTMLSpanElement | undefined;
  let bar: HTMLDivElement | undefined;
  const barTextId = createUniqueId();
  const transcodeId = createUniqueId();
  const updateCheckId = createUniqueId();
  const announceLanId = createUniqueId();
  let savedTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(savedTimer));

  /** Puts the server's settings in the form (after loading or saving). */
  function fill(s: SettingsData) {
    setSettings(s);
    setServerNameInput(s.serverName);
    setMetadataLanguage(s.metadataLanguage);
    setRatingCountry(s.ratingCountry ?? "");
    setTmdbChoice(s.hasOwnTmdbKey ? "own" : "default");
    setTmdbKey("");
    setTmdbKeyEmpty(false);
    setTranscodeVideo(savedTranscodeVideo(s));
    setUpdateCheck(s.updateCheck !== false);
    setAnnounceLan(s.announceLan !== false);
    setHardwareMode(s.hardwareMode);
    setMaxText(String(s.maxTranscodes));
    setUploadText(s.uploadMbps > 0 ? String(s.uploadMbps) : "");
    setUseDocker(false);
    setMaxError("");
    setOsKey("");
    setOsUser(s.openSubtitlesUser ?? "");
    setOsPassword("");
    setSubLanguages(s.subtitleLanguages ?? []);
    setSubTimes(s.subtitleTimes ?? []);
  }

  /** Whether video may be converted (older servers don't say: yes). */
  const savedTranscodeVideo = (s: SettingsData) => s.transcodeVideo !== false;

  /** Whether the custom URL comes from YOMI_CUSTOM_URL (not changeable here). */
  const addressFromEnv = () => settings()?.customUrlSource === "env";

  /** The address mode the server has (YOMI_CUSTOM_URL forces "custom"). */
  const savedMode = (s: SettingsData): AddressMode => {
    if (s.customUrlSource === "env") return "custom";
    // Older servers don't report it: an own address, else Yomi Connect.
    return s.addressMode ?? (s.customUrl !== "" ? "custom" : "connect");
  };

  /** Puts the address section's state in the form. */
  function fillAddress(s: SettingsData) {
    setAddressMode(savedMode(s));
    setCustomUrl(s.customUrlSource === "env" ? s.customUrlEffective : s.customUrl);
    setAddressEmpty(false);
  }

  /** The stored address was refused at startup as invalid: no restart will apply it. */
  const addressRejected = () => {
    const s = settings();
    return !!s && s.customUrlSource !== "env" && !!s.customUrlRejected;
  };

  /** A custom URL is in use, so Yomi Connect not being registered is expected. */
  const ownAddressInEffect = () => (settings()?.customUrlEffective ?? "") !== "";

  async function load() {
    setLoadError(undefined);
    try {
      // Fresh, or the request the navigation started on this page load.
      const s = await loadSettings(0);
      // Shown from an earlier visit and changed meanwhile: keep the input.
      if (dirty()) return;
      fill(s);
      fillAddress(s);
    } catch (e) {
      setLoadError(toApiError(e));
    }
  }
  // Settings known from an earlier visit show at once; load() refreshes them.
  const kept = cachedSettings();
  if (kept) {
    fill(kept);
    fillAddress(kept);
  }
  onMount(() => void load());

  /** The changed fields, or undefined when the max field is invalid. */
  function changes(s: SettingsData): SettingsChanges | undefined {
    const c: SettingsChanges = {};
    if (serverName() !== s.serverName) c.serverName = serverName();
    if (metadataLanguage() !== s.metadataLanguage) c.metadataLanguage = metadataLanguage();
    if (ratingCountry() !== (s.ratingCountry ?? "")) c.ratingCountry = ratingCountry();
    if (!addressFromEnv()) {
      const mode = addressMode();
      const url = customUrl().trim();
      if (mode !== savedMode(s) || (mode === "custom" && url !== s.customUrl)) {
        c.addressMode = mode;
        if (mode === "custom") c.customUrl = url;
      }
    }
    const key = tmdbKey().trim();
    if (tmdbChoice() === "own" && key !== "") c.tmdbKey = key;
    if (transcodeVideo() !== savedTranscodeVideo(s)) c.transcodeVideo = transcodeVideo();
    if (updateCheck() !== (s.updateCheck !== false)) c.updateCheck = updateCheck();
    if (announceLan() !== (s.announceLan !== false)) c.announceLan = announceLan();
    if (hardwareMode() !== s.hardwareMode) c.hardwareMode = hardwareMode();
    if (useDocker()) {
      c.maxTranscodes = null;
    } else if (maxText().trim() !== String(s.maxTranscodes)) {
      const v = maxText().trim();
      if (!/^[1-8]$/.test(v)) return undefined;
      c.maxTranscodes = Number(v);
    }
    if (osKey().trim() !== "") c.openSubtitlesKey = osKey().trim();
    if (osUser().trim() !== (s.openSubtitlesUser ?? "")) c.openSubtitlesUser = osUser().trim();
    if (osPassword() !== "") c.openSubtitlesPassword = osPassword();
    if (subLanguages().join() !== (s.subtitleLanguages ?? []).join()) c.subtitleLanguages = subLanguages();
    if (subTimes().join() !== (s.subtitleTimes ?? []).join()) c.subtitleTimes = subTimes();
    const upload = uploadText().trim();
    if (upload !== (s.uploadMbps > 0 ? String(s.uploadMbps) : "")) {
      c.uploadMbps = upload === "" ? null : Number(upload);
    }
    return c;
  }

  /** Input that Save would still send (the save bar shows while true). */
  const dirty = () => {
    const s = settings();
    if (!s) return false;
    const c = changes(s);
    if (!c || Object.keys(c).length > 0) return true;
    return tmdbChoice() !== (s.hasOwnTmdbKey ? "own" : "default");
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
    fillAddress(s);
    if (c.serverName !== undefined) setServerName(s.serverName);
    // The pairing status depends on the address.
    if (c.hardwareMode !== undefined || c.addressMode !== undefined) void refreshStatus();
    return s;
  });

  async function onSave(e: SubmitEvent) {
    e.preventDefault();
    const s = settings();
    if (!s) return;
    setSaved(false);
    const c = changes(s);
    if (!c) {
      setMaxError(t("errors.invalid_max_transcodes"));
      focusFirstInvalid();
      return;
    }
    setMaxError("");
    // "Own key" with an empty field (and none saved) is a mistake, not a no-op.
    if (tmdbChoice() === "own" && !s.hasOwnTmdbKey && tmdbKey().trim() === "") {
      setTmdbKeyEmpty(true);
      save.reset();
      focusFirstInvalid();
      return;
    }
    if (c.addressMode === "custom" && c.customUrl === "") {
      setAddressEmpty(true);
      save.reset();
      focusFirstInvalid();
      return;
    }
    if (Object.keys(c).length === 0) {
      showSaved();
      return;
    }
    if (vps() && c.addressMode === "custom") {
      save.reset();
      setVpsAddress(c);
      return;
    }
    await saveChanges(c);
  }

  /** Confirms the own address on a VPS and saves. */
  async function confirmVpsAddress() {
    const c = vpsAddress();
    setVpsAddress(undefined);
    if (c) await saveChanges(c);
  }

  async function saveChanges(c: SettingsChanges) {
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
    fillAddress(s);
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
    invalid_server_name: "serverName",
    invalid_tmdb_key: "tmdbKey",
    invalid_max_transcodes: "maxTranscodes",
    invalid_upload_speed: "uploadMbps",
    invalid_custom_url: "customUrl",
    invalid_metadata_language: "metadataLanguage",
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
    return !!(maxError() || tmdbKeyEmpty() || addressEmpty() || (e && fieldOf[e.code]));
  };

  const removeKey = createAction(async () => {
    const s = await api<SettingsData>("PUT", "/settings", { tmdbKey: "" });
    setSettings(s);
    setTmdbChoice(s.hasOwnTmdbKey ? "own" : "default");
    setTmdbKey("");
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

  // Leaving the page stops a hardware test that is still running.
  const hardwareAbort = new AbortController();
  onCleanup(() => hardwareAbort.abort());

  const hardwareTest = createAction(async () => {
    const r = await api<HardwareResult>("POST", "/hardware/test", undefined, {
      timeoutMs: hardwareTestTimeoutMs,
      signal: hardwareAbort.signal,
    });
    setTestedKind(r.kind);
    void refreshStatus();
    return r;
  });

  const currentKind = () => testedKind() ?? status()?.hardware?.kind;

  const hardwareOptions = () => {
    const kind = currentKind();
    return [
      { value: "auto", label: kind ? t("settings.hardwareAuto", { kind: hardwareName(kind) }) : t("settings.hardwareAutoUnknown") },
      { value: "cpu", label: t("settings.hardwareCpu") },
      { value: "off", label: t("settings.hardwareOff") },
    ];
  };

  const ratingOptions = () => {
    const opts = (ratings.systems() ?? []).map((r) => ({
      value: r.country,
      label: t("settings.ratingCountryOption", { country: countryName(r.country), system: r.name }),
    }));
    const cur = ratingCountry();
    if (cur && !opts.some((o) => o.value === cur)) opts.push({ value: cur, label: countryName(cur) });
    return opts;
  };

  const languageOptions = () => metadataLanguageOptions(metadataLanguage());

  // The Docker hint, when it shows, comes first; the remote hint (C10) always stays.
  const maxHint = () => {
    const remote = t("settings.maxTranscodesRemote");
    const withDocker = (hint: string) => `${/[.!?]$/.test(hint) ? hint : `${hint}.`} ${remote}`;
    if (useDocker()) return withDocker(t("settings.useDockerPending"));
    const s = settings();
    if (s?.maxTranscodesSource === "env" && maxText().trim() === String(s.maxTranscodes)) {
      return withDocker(t("settings.maxFromDocker"));
    }
    return remote;
  };

  const uploadHint = () => {
    const s = settings();
    const hint = t("settings.uploadMbpsHint");
    if (s && s.uploadMbps === 0 && uploadText().trim() === "") return `${hint} ${t("settings.uploadMbpsEmpty")}`;
    return hint;
  };

  function chooseAddress(mode: AddressMode) {
    const before = addressMode();
    setAddressMode(mode);
    setAddressEmpty(false);
    // Turning a saved address off cuts off the paired TVs: ask first.
    const s = settings();
    if (mode === "unset" && before !== "unset" && s && savedMode(s) !== "unset") setUnsetFrom(before);
  }

  function cancelUnset() {
    const before = unsetFrom();
    setUnsetFrom(undefined);
    if (before) setAddressMode(before);
  }

  // The server's English reason for an invalid custom URL (the translation
  // alone doesn't say what's wrong).
  const addressDetail = () => {
    const e = save.error();
    return e?.code === "invalid_custom_url" && e.message !== e.code ? e.message : undefined;
  };

  const addressError = () => {
    if (addressEmpty()) return t("address.customUrlEmpty");
    const e = fieldError("customUrl");
    if (e) return e;
    return addressRejected() && customUrl() === settings()?.customUrl ? t("settings.customUrlRejected") : undefined;
  };

  /** No address is chosen (saved): Yomi Connect isn't contacted. */
  const notSetUp = (c: StatusConnect | null) => {
    const s = settings();
    if (s && savedMode(s) === "unset") return true;
    return c?.state === "not_set_up" && !ownAddressInEffect();
  };

  /** Yomi Connect is off or unregistered while an own address is in use. */
  const connectUnused = (c: StatusConnect | null) => (!c || !c.registered) && ownAddressInEffect();

  const connectState = (c: StatusConnect | null): { text: string; problem: boolean } => {
    if (notSetUp(c)) return { text: t("settings.notSetUp"), problem: false };
    if (connectUnused(c)) return { text: t("settings.connectOwnAddress"), problem: false };
    if (!c) return { text: t("settings.notUsed"), problem: false };
    if (c.state === "starting") return { text: t("settings.connectStarting"), problem: false };
    if (c.state === "registered") return { text: t("settings.connected"), problem: false };
    if (c.lastError || c.state === "error") return { text: t("settings.connectProblem"), problem: true };
    return c.registered ? { text: t("settings.connected"), problem: false } : { text: t("settings.notRegistered"), problem: true };
  };

  return (
    <AppPage nav="settings">
      <header class="page-header">
        <h1 ref={heading} tabindex="-1">
          {t("settings.title")}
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
          <>
            <form
              class="settings-form"
              ref={form}
              onSubmit={(e) => void onSave(e)}
              onInput={(e) => (lastEdited = e.target as HTMLElement)}
              onChange={(e) => (lastEdited = e.target as HTMLElement)}
              novalidate
            >
              <section class="card" aria-labelledby="settings-general">
                <h2 id="settings-general">{t("settings.general")}</h2>
                <Field
                  label={t("settings.serverName")}
                  hint={t("settings.serverNameHint")}
                  value={serverName()}
                  maxLength={64}
                  error={fieldError("serverName")}
                  onInput={(e) => setServerNameInput(e.currentTarget.value)}
                />
                {/* Not a server setting: applies at once, in this browser (outside Save and the save bar). */}
                <Select
                  label={t("language.label")}
                  hint={t("language.hint")}
                  value={lang()}
                  options={uiLanguages.map((l) => ({ value: l.value, label: t(l.key), lang: l.value }))}
                  onChange={(v) => setLang(v as Lang)}
                />
                <Select
                  label={t("settings.metadataLanguage")}
                  hint={t("settings.metadataLanguageHint")}
                  value={metadataLanguage()}
                  options={languageOptions()}
                  error={fieldError("metadataLanguage")}
                  onChange={setMetadataLanguage}
                />
                <Show when={ratingOptions().length > 0}>
                  <Select
                    label={t("settings.ratingCountry")}
                    hint={t("settings.ratingCountryHint")}
                    value={ratingCountry()}
                    options={ratingOptions()}
                    onChange={setRatingCountry}
                  />
                </Show>
                <div class="settings-row">
                  <Switch
                    id={updateCheckId}
                    labelledBy={`${updateCheckId}-text`}
                    describedBy={`${updateCheckId}-hint`}
                    checked={updateCheck()}
                    onChange={setUpdateCheck}
                  />
                  <span id={`${updateCheckId}-text`}>{t("settings.updateCheck")}</span>
                </div>
                <p class="settings-note" id={`${updateCheckId}-hint`}>
                  {t("settings.updateCheckHint")}
                </p>
                {/* The server never announces on a VPS, so the switch would do nothing. */}
                <Show when={!vps()}>
                  <div class="settings-row">
                    <Switch
                      id={announceLanId}
                      labelledBy={`${announceLanId}-text`}
                      describedBy={`${announceLanId}-hint`}
                      checked={announceLan()}
                      onChange={setAnnounceLan}
                    />
                    <span id={`${announceLanId}-text`}>{t("settings.announceLan")}</span>
                  </div>
                  <p class="settings-note" id={`${announceLanId}-hint`}>
                    {t("settings.announceLanHint")}
                  </p>
                </Show>
                <Show when={ratings.failed()}>
                  <div class="form-actions">
                    <span class="field-hint">{t("settings.ratingSystemsFailed")}</span>
                    <Button size="sm" onClick={() => void ratings.reload()}>
                      {t("common.retry")}
                    </Button>
                  </div>
                </Show>
              </section>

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
                      error={tmdbKeyEmpty() ? t("settings.tmdbKeyEmpty") : fieldError("tmdbKey")}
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

              <section class="card" aria-labelledby="settings-transcoding">
                <h2 id="settings-transcoding">{t("settings.transcodingTitle")}</h2>
                {/* "off" is not a hardware mode: it switches video conversion off (transcodeVideo) and keeps the mode. */}
                <Select
                  id={transcodeId}
                  label={t("settings.transcodeVideo")}
                  hint={transcodeVideo() ? undefined : t("settings.transcodeVideoHint")}
                  value={transcodeVideo() ? hardwareMode() : "off"}
                  options={hardwareOptions()}
                  onChange={(v) => {
                    if (v === "off") {
                      setTranscodeVideo(false);
                    } else {
                      setTranscodeVideo(true);
                      setHardwareMode(v);
                    }
                  }}
                />
                <div class="form-row settings-row">
                  <div class="settings-max">
                    <Field
                      type="number"
                      inputmode="numeric"
                      min={1}
                      max={8}
                      label={t("settings.maxTranscodes")}
                      hint={maxHint()}
                      value={maxText()}
                      disabled={!transcodeVideo()}
                      error={maxError() || fieldError("maxTranscodes")}
                      onInput={(e) => {
                        setMaxText(e.currentTarget.value);
                        setUseDocker(false);
                      }}
                    />
                    <Show when={s().maxTranscodesSource === "setting" && !useDocker()}>
                      <div>
                        <Button
                          size="sm"
                          disabled={!transcodeVideo()}
                          onClick={() => {
                            setUseDocker(true);
                            setMaxText("");
                            setMaxError("");
                          }}
                        >
                          {t("settings.useDocker")}
                        </Button>
                      </div>
                    </Show>
                  </div>
                  <Field
                    type="number"
                    inputmode="numeric"
                    min={1}
                    max={10000}
                    label={t("settings.uploadMbps")}
                    hint={uploadHint()}
                    value={uploadText()}
                    error={fieldError("uploadMbps")}
                    onInput={(e) => setUploadText(e.currentTarget.value)}
                  />
                  <Field
                    class="field-mono"
                    label={t("settings.transcodeDir")}
                    hint={t("settings.transcodeDirHint")}
                    value={s().transcodeDir}
                    readOnly
                  />
                </div>
                <div class="form-actions">
                  <Button size="sm" busy={hardwareTest.pending()} onClick={() => void hardwareTest.run()}>
                    {t("settings.hardwareTest")}
                  </Button>
                  <Show when={hardwareTest.pending()}>
                    <span class="field-hint" role="status">
                      {t("settings.hardwareTesting")}
                    </span>
                  </Show>
                  <Show when={!hardwareTest.pending() && hardwareTest.error() === undefined && testedKind()}>
                    {(kind) => (
                      <span class="success-text" role="status">
                        {t("settings.hardwareTested", { kind: hardwareName(kind()) })}
                      </span>
                    )}
                  </Show>
                  <ErrorText>{hardwareTest.error() && errorText(hardwareTest.error()!)}</ErrorText>
                </div>
              </section>

              <section class="card" aria-labelledby="settings-address">
                <h2 id="settings-address">{t("settings.addressTitle")}</h2>
                <div class="radio-group" role="radiogroup" aria-labelledby="settings-address">
                  <RadioCard
                    name="address"
                    checked={addressMode() === "connect"}
                    title={t("address.connect")}
                    hint={t("address.connectHint")}
                    disabled={addressFromEnv()}
                    onSelect={() => chooseAddress("connect")}
                  />
                  <RadioCard
                    name="address"
                    checked={addressMode() === "custom"}
                    title={t("address.custom")}
                    hint={t("address.customHint")}
                    disabled={addressFromEnv()}
                    onSelect={() => chooseAddress("custom")}
                  />
                  <Show when={addressMode() === "custom"}>
                    <div class="radio-indent">
                      <Field
                        class="field-mono"
                        type="url"
                        autocomplete="off"
                        label={t("address.customUrl")}
                        placeholder={t("address.customUrlPlaceholder")}
                        value={customUrl()}
                        readOnly={addressFromEnv()}
                        hint={addressFromEnv() ? t("address.customUrlFromEnv") : undefined}
                        error={addressError()}
                        onInput={(e) => {
                          setCustomUrl(e.currentTarget.value);
                          setAddressEmpty(false);
                        }}
                      />
                      <Show when={addressDetail()}>
                        <span class="settings-detail">{addressDetail()}</span>
                      </Show>
                    </div>
                  </Show>
                  <Show when={!vps()}>
                    <RadioCard
                      name="address"
                      checked={addressMode() === "unset"}
                      title={t("settings.addressUnset")}
                      hint={t("settings.addressUnsetHint")}
                      disabled={addressFromEnv()}
                      onSelect={() => chooseAddress("unset")}
                    />
                  </Show>
                </div>
  
                <Show when={status()}>
                  {(st) => {
                    const c = () => st().connect;
                    const state = () => connectState(c());
                    const unused = () => connectUnused(c());
                    const address = () => {
                      const x = c();
                      if (notSetUp(x)) return "";
                      if (unused()) return settings()?.customUrlEffective ?? "";
                      return x ? x.hostname || x.address : "";
                    };
                    return (
                      <dl class="settings-status">
                        <dt>{t("settings.status")}</dt>
                        <dd class="settings-status-value">
                          <span class="dot" classList={{ "dot-problem": state().problem }} aria-hidden="true" />
                          {state().text}
                        </dd>
                        <Show when={address()}>
                          <dt>{t("settings.address")}</dt>
                          <dd>
                            <code class="settings-code">{address()}</code>
                          </dd>
                        </Show>
                        <Show when={!unused() && !notSetUp(c()) && c()}>
                          {(x) => (
                            <>
                              <dt>{t("settings.certificate")}</dt>
                              <dd>
                                {x().certificateExpiresAt
                                  ? t("settings.certificateUntil", { date: longDate(x().certificateExpiresAt!) })
                                  : x().state === "starting"
                                    ? t("settings.certificateRequesting")
                                    : t("settings.certificateWaiting")}
                              </dd>
                              <Show when={x().lastError}>
                                <dt>{t("settings.lastError")}</dt>
                                <dd class="settings-error">
                                  <span>{connectErrorText("settings", x())}</span>
                                  <Show when={x().lastErrorDetail}>
                                    <span class="settings-detail">{x().lastErrorDetail}</span>
                                  </Show>
                                </dd>
                              </Show>
                            </>
                          )}
                        </Show>
                      </dl>
                    );
                  }}
                </Show>
              </section>

              <InternetSection onInfo={(i) => setVps(i.vps === true)} />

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
          </>
        )}
      </Show>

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
      <ConfirmDialog
        open={unsetFrom() !== undefined}
        title={t("settings.addressUnsetTitle")}
        message={t("settings.addressUnsetMessage")}
        confirmLabel={t("settings.addressUnsetConfirm")}
        danger
        onConfirm={() => setUnsetFrom(undefined)}
        onClose={cancelUnset}
      />
      <ConfirmDialog
        open={vpsAddress() !== undefined}
        title={t("settings.customUrlVpsTitle")}
        message={t("settings.customUrlVpsMessage")}
        confirmLabel={t("settings.customUrlVpsConfirm")}
        danger
        onConfirm={() => void confirmVpsAddress()}
        onClose={() => setVpsAddress(undefined)}
      />
      {guard.confirm}
    </AppPage>
  );
}
