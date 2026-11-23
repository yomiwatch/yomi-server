// Settings (canvas "BeheerInstellingen"): general, TMDB and transcoding
// share one Save that sends only the changed fields; the address and
// pairing service section saves on its own (it takes effect after a
// restart) and shows the Yomi Connect status from GET /status. A custom URL
// from YOMI_CUSTOM_URL wins over the setting and is shown read-only.
// Leaving the page with unsaved input asks first (DiscardGuard).
import { createEffect, createSignal, onCleanup, onMount, Show, type JSX } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { HardwareKind, HardwareResult, Settings as SettingsData, StatusConnect } from "../api/types";
import { setServerName } from "../auth";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Select from "../components/Select";
import Spinner from "../components/Spinner";
import { hardwareName, longDate } from "../events";
import { createAction } from "../forms";
import { errorText, hasKey, t } from "../i18n";
import { loadSettings, storeSettings } from "../settings";
import { refreshStatus, useStatus } from "../status";
import AppPage from "./AppPage";

/** The metadata languages offered (values as the server stores them). */
const languages = [
  { value: "nl-NL", key: "settings.languageNl" },
  { value: "en-US", key: "settings.languageEn" },
];

/** The PUT /settings body: only the fields that changed. */
export interface SettingsChanges {
  serverName?: string;
  language?: string;
  tmdbKey?: string;
  customUrl?: string;
  hardwareMode?: string;
  maxTranscodes?: number | null;
}

/** Hardware test: allow its 2 minutes plus some slack before giving up. */
const hardwareTestTimeoutMs = 130_000;

/** A radio choice with a title and a hint, as in the canvas. */
function RadioCard(props: {
  name: string;
  checked: boolean;
  title: string;
  hint: string;
  disabled?: boolean;
  onSelect: () => void;
}): JSX.Element {
  return (
    <label class="radio-row">
      <input
        type="radio"
        autocomplete="off"
        name={props.name}
        checked={props.checked}
        disabled={props.disabled}
        onChange={() => props.onSelect()}
      />
      <span class="radio-text">
        <span class="radio-title">{props.title}</span>
        <span class="radio-hint">{props.hint}</span>
      </span>
    </label>
  );
}

export default function Settings() {
  const status = useStatus();
  const [settings, setSettings] = createSignal<SettingsData>();
  const [loadError, setLoadError] = createSignal<ApiError>();

  // The main form.
  const [serverName, setServerNameInput] = createSignal("");
  const [language, setLanguage] = createSignal("");
  const [tmdbChoice, setTmdbChoice] = createSignal<"default" | "own">("default");
  const [tmdbKey, setTmdbKey] = createSignal("");
  const [hardwareMode, setHardwareMode] = createSignal("auto");
  const [maxText, setMaxText] = createSignal("");
  const [useDocker, setUseDocker] = createSignal(false);
  const [maxError, setMaxError] = createSignal("");
  const [tmdbKeyEmpty, setTmdbKeyEmpty] = createSignal(false);
  const [saved, setSaved] = createSignal(false);

  // TMDB own key removal.
  const [removeOpen, setRemoveOpen] = createSignal(false);

  // Hardware test.
  const [testedKind, setTestedKind] = createSignal<HardwareKind>();

  // The address section.
  const [ownAddress, setOwnAddress] = createSignal(false);
  const [customUrl, setCustomUrl] = createSignal("");
  const [addressSaved, setAddressSaved] = createSignal(false);

  /** Puts the server's settings in the form (after loading or saving). */
  function fill(s: SettingsData) {
    setSettings(s);
    setServerNameInput(s.serverName);
    setLanguage(s.language);
    setTmdbChoice(s.hasOwnTmdbKey ? "own" : "default");
    setTmdbKey("");
    setTmdbKeyEmpty(false);
    setHardwareMode(s.hardwareMode);
    setMaxText(String(s.maxTranscodes));
    setUseDocker(false);
    setMaxError("");
  }

  /** Whether the custom URL comes from YOMI_CUSTOM_URL (not changeable here). */
  const addressFromEnv = () => settings()?.customUrlSource === "env";

  /** Puts the address section's state in the form. */
  function fillAddress(s: SettingsData) {
    const url = s.customUrlSource === "env" ? s.customUrlEffective : s.customUrl;
    setOwnAddress(url !== "");
    setCustomUrl(url);
  }

  /** The stored address was refused at startup as invalid: no restart will apply it. */
  const addressRejected = () => {
    const s = settings();
    return !!s && s.customUrlSource !== "env" && !!s.customUrlRejected;
  };

  /** The stored address differs from the one in use: a restart is pending. */
  const restartPending = () => {
    const s = settings();
    return !!s && s.customUrlSource !== "env" && !s.customUrlRejected && s.customUrl !== s.customUrlEffective;
  };

  /** A custom URL is in use, so Yomi Connect not being registered is expected. */
  const ownAddressInEffect = () => (settings()?.customUrlEffective ?? "") !== "";

  async function load() {
    setLoadError(undefined);
    try {
      // Fresh, or the request the navigation started on this page load.
      const s = await loadSettings(0);
      fill(s);
      fillAddress(s);
    } catch (e) {
      setLoadError(toApiError(e));
    }
  }
  onMount(() => void load());
  // What this page loaded or saved is what other pages should see.
  createEffect(() => {
    const s = settings();
    if (s) storeSettings(s);
  });

  /** The changed fields, or undefined when the max field is invalid. */
  function changes(s: SettingsData): SettingsChanges | undefined {
    const c: SettingsChanges = {};
    if (serverName() !== s.serverName) c.serverName = serverName();
    if (language() !== s.language) c.language = language();
    const key = tmdbKey().trim();
    if (tmdbChoice() === "own" && key !== "") c.tmdbKey = key;
    if (hardwareMode() !== s.hardwareMode) c.hardwareMode = hardwareMode();
    if (useDocker()) {
      c.maxTranscodes = null;
    } else if (maxText().trim() !== String(s.maxTranscodes)) {
      const v = maxText().trim();
      if (!/^[1-8]$/.test(v)) return undefined;
      c.maxTranscodes = Number(v);
    }
    return c;
  }

  /** Input that Save or Save address would still send. */
  const dirty = () => {
    const s = settings();
    if (!s) return false;
    const c = changes(s);
    if (!c || Object.keys(c).length > 0) return true;
    if (tmdbChoice() !== (s.hasOwnTmdbKey ? "own" : "default")) return true;
    if (addressFromEnv()) return false;
    return (ownAddress() ? customUrl().trim() : "") !== s.customUrl;
  };
  const guard = createDiscardGuard(dirty);

  const save = createAction(async (c: SettingsChanges) => {
    const s = await api<SettingsData>("PUT", "/settings", c);
    fill(s);
    if (c.serverName !== undefined) setServerName(s.serverName);
    if (c.hardwareMode !== undefined) void refreshStatus();
    setSaved(true);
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
      return;
    }
    setMaxError("");
    // "Own key" with an empty field (and none saved) is a mistake, not a no-op.
    if (tmdbChoice() === "own" && !s.hasOwnTmdbKey && tmdbKey().trim() === "") {
      setTmdbKeyEmpty(true);
      save.reset();
      return;
    }
    if (Object.keys(c).length === 0) {
      setSaved(true);
      return;
    }
    await save.run(c);
  }

  // Errors of the main Save shown at their field; the rest at the button.
  const fieldOf: Record<string, string> = {
    invalid_server_name: "serverName",
    invalid_tmdb_key: "tmdbKey",
    invalid_max_transcodes: "maxTranscodes",
  };
  const fieldError = (field: string) => {
    const e = save.error();
    return e && fieldOf[e.code] === field ? errorText(e) : undefined;
  };
  const generalError = () => {
    const e = save.error();
    return e && !fieldOf[e.code] ? errorText(e) : undefined;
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
    ];
  };

  const languageOptions = () => {
    const opts = languages.map((l) => ({ value: l.value, label: t(l.key) }));
    const cur = language();
    if (cur && !opts.some((o) => o.value === cur)) opts.push({ value: cur, label: cur });
    return opts;
  };

  const maxHint = () => {
    if (useDocker()) return t("settings.useDockerPending");
    const s = settings();
    if (s?.maxTranscodesSource === "env" && maxText().trim() === String(s.maxTranscodes)) return t("settings.maxFromDocker");
    return undefined;
  };

  const saveAddress = createAction(async (url: string) => {
    const s = await api<SettingsData>("PUT", "/settings", { customUrl: url });
    setSettings(s);
    fillAddress(s);
    setAddressSaved(true);
    // The pairing status below depends on the address.
    void refreshStatus();
    return s;
  });

  // "Own address" with an empty field is a mistake, not "clear the address".
  const [addressEmpty, setAddressEmpty] = createSignal(false);

  async function onSaveAddress(e: SubmitEvent) {
    e.preventDefault();
    if (addressFromEnv()) return;
    setAddressSaved(false);
    const url = ownAddress() ? customUrl().trim() : "";
    setAddressEmpty(ownAddress() && url === "");
    if (addressEmpty()) {
      saveAddress.reset();
      return;
    }
    await saveAddress.run(url);
  }

  // The server's English reason for an invalid custom URL (the translation
  // alone doesn't say what's wrong).
  const addressDetail = () => {
    const e = saveAddress.error();
    return e?.code === "invalid_custom_url" && e.message !== e.code ? e.message : undefined;
  };

  /** Yomi Connect is off or unregistered while an own address is in use. */
  const connectUnused = (c: StatusConnect | null) => (!c || !c.registered) && ownAddressInEffect();

  const connectState = (c: StatusConnect | null): { text: string; problem: boolean } => {
    if (connectUnused(c)) return { text: t("settings.connectOwnAddress"), problem: false };
    if (!c) return { text: t("settings.notUsed"), problem: false };
    if (c.lastError) return { text: t("settings.connectProblem"), problem: true };
    return c.registered ? { text: t("settings.connected"), problem: false } : { text: t("settings.notRegistered"), problem: true };
  };

  const connectErrorText = (code: string) => {
    const key = `settings.connectError.${code}`;
    return hasKey(key) ? t(key) : t("settings.connectError.other");
  };

  return (
    <AppPage nav="settings">
      <header class="page-header">
        <h1>{t("settings.title")}</h1>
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
        <Spinner label />
      </Show>

      <Show when={settings()}>
        {(s) => (
          <>
            <form class="settings-form" onSubmit={(e) => void onSave(e)} novalidate>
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
                <Select
                  label={t("settings.language")}
                  value={language()}
                  options={languageOptions()}
                  onChange={setLanguage}
                />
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
                      autocomplete="off"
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

              <section class="card" aria-labelledby="settings-transcoding">
                <h2 id="settings-transcoding">{t("settings.transcodingTitle")}</h2>
                <Select
                  label={t("settings.hardwareMode")}
                  value={hardwareMode()}
                  options={hardwareOptions()}
                  onChange={setHardwareMode}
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

              <div class="form-actions settings-save">
                <Show when={saved() && !save.pending()}>
                  <span class="success-text" role="status">
                    {t("settings.saved")}
                  </span>
                </Show>
                <ErrorText>{generalError()}</ErrorText>
                <Button type="submit" variant="primary" busy={save.pending()}>
                  {t("common.save")}
                </Button>
              </div>
            </form>

            <form class="card" aria-labelledby="settings-address" onSubmit={(e) => void onSaveAddress(e)} novalidate>
              <h2 id="settings-address">{t("settings.addressTitle")}</h2>
              <div class="radio-group" role="radiogroup" aria-labelledby="settings-address">
                <RadioCard
                  name="address"
                  checked={!ownAddress()}
                  title={t("settings.addressAuto")}
                  hint={t("settings.addressAutoHint")}
                  disabled={addressFromEnv()}
                  onSelect={() => {
                    setOwnAddress(false);
                    setAddressEmpty(false);
                  }}
                />
                <RadioCard
                  name="address"
                  checked={ownAddress()}
                  title={t("settings.addressOwn")}
                  hint={t("settings.addressOwnHint")}
                  disabled={addressFromEnv()}
                  onSelect={() => setOwnAddress(true)}
                />
              </div>
              <div class="radio-indent">
                <Field
                  class="field-mono"
                  type="url"
                  label={t("settings.customUrl")}
                  placeholder={t("settings.customUrlPlaceholder")}
                  value={customUrl()}
                  disabled={!ownAddress()}
                  readOnly={addressFromEnv()}
                  hint={addressFromEnv() ? t("settings.customUrlFromEnv") : undefined}
                  error={
                    addressEmpty()
                      ? t("settings.customUrlEmpty")
                      : saveAddress.error()
                        ? errorText(saveAddress.error()!)
                        : addressRejected() && customUrl() === settings()?.customUrl
                          ? t("settings.customUrlRejected")
                          : undefined
                  }
                  onInput={(e) => {
                    setCustomUrl(e.currentTarget.value);
                    setAddressEmpty(false);
                  }}
                />
                <Show when={addressDetail()}>
                  <span class="settings-detail">{addressDetail()}</span>
                </Show>
              </div>
              <div class="form-actions">
                <Button type="submit" busy={saveAddress.pending()} disabled={addressFromEnv()}>
                  {t("settings.saveAddress")}
                </Button>
                <Show when={!saveAddress.pending() && restartPending()}>
                  <span class="field-hint" role="status">
                    {t("settings.addressRestart")}
                  </span>
                </Show>
                <Show when={addressSaved() && !saveAddress.pending() && !restartPending()}>
                  <span class="success-text" role="status">
                    {t("settings.saved")}
                  </span>
                </Show>
              </div>

              <Show when={status()}>
                {(st) => {
                  const c = () => st().connect;
                  const state = () => connectState(c());
                  const unused = () => connectUnused(c());
                  const address = () => {
                    const x = c();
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
                      <Show when={!unused() && c()}>
                        {(x) => (
                          <>
                            <dt>{t("settings.certificate")}</dt>
                            <dd>
                              {x().certificateExpiresAt
                                ? t("settings.certificateUntil", { date: longDate(x().certificateExpiresAt!) })
                                : t("settings.certificateWaiting")}
                            </dd>
                            <Show when={x().lastError}>
                              <dt>{t("settings.lastError")}</dt>
                              <dd class="settings-error">
                                <span>{connectErrorText(x().lastError)}</span>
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
      {guard.confirm}
    </AppPage>
  );
}
