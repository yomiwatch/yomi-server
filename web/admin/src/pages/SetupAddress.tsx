// First start, step 3: how TVs reach the server. Automatic via Yomi Connect
// (pre-selected), an own https address, or later. Choosing an address saves
// it (PUT /settings addressMode, it applies at once) and goes on to the TV
// step; "Set up later" has no TV step, so it finishes the first start. An
// address from YOMI_CUSTOM_URL is shown read-only and can't be changed here.
import { useNavigate } from "@solidjs/router";
import { createSignal, onMount, Show } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { AddressMode, Internet, Settings } from "../api/types";
import { setOnboardingDone } from "../auth";
import AuthFrame from "../components/AuthFrame";
import Button from "../components/Button";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Spinner from "../components/Spinner";
import RadioCard from "../components/RadioCard";
import { loadSettings } from "../settings";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";

/** The PUT /settings body of this step. */
interface AddressChanges {
  addressMode?: AddressMode;
  customUrl?: string;
  onboardingDone?: boolean;
}

export default function SetupAddress() {
  const navigate = useNavigate();
  const [settings, setSettings] = createSignal<Settings>();
  const [mode, setMode] = createSignal<AddressMode>("connect");
  const [customUrl, setCustomUrl] = createSignal("");
  const [urlEmpty, setUrlEmpty] = createSignal(false);
  const [loadError, setLoadError] = createSignal<ApiError>();
  // A choice made before the settings arrived is kept.
  let touched = false;
  // On a VPS the address is fixed (automatic via Yomi Connect): no choice.
  const [vps, setVps] = createSignal(false);
  // Whether /internet has answered (or failed): until then the choices wait.
  const [vpsKnown, setVpsKnown] = createSignal(false);

  const fromEnv = () => settings()?.customUrlSource === "env";

  async function load() {
    setLoadError(undefined);
    try {
      // Fresh, or a request on its way (shared copy: settings.ts).
      const s = await loadSettings(0);
      setSettings(s);
      if (touched) return;
      if (s.customUrlSource === "env") {
        setMode("custom");
        setCustomUrl(s.customUrlEffective);
      } else if (s.addressMode === "custom" || s.addressMode === "connect") {
        setMode(s.addressMode);
        setCustomUrl(s.customUrl);
      }
    } catch (e) {
      // Going on works without them (the defaults stay), but say so.
      setLoadError(toApiError(e));
    }
  }
  onMount(() => {
    void load();
    // Best effort: without an answer the usual choices stay.
    api<Internet>("GET", "/internet")
      .then((i) => setVps(i.vps === true))
      .catch(() => {})
      .finally(() => setVpsKnown(true));
  });

  function choose(m: AddressMode) {
    touched = true;
    setMode(m);
    setUrlEmpty(false);
    save.reset();
  }

  const save = createAction((c: AddressChanges) => api<Settings>("PUT", "/settings", c));

  async function next() {
    if (!vpsKnown()) return;
    if (vps()) {
      navigate("/setup/tv");
      return;
    }
    const s = settings();
    const m = mode();
    if (m === "unset") {
      // Back to "not set up" only when an address was chosen before (or unknown).
      const c: AddressChanges = s?.addressMode === "unset" ? { onboardingDone: true } : { addressMode: "unset", onboardingDone: true };
      await save.run(c);
      if (save.error()) return;
      setOnboardingDone(true);
      navigate("/");
      return;
    }
    if (!fromEnv()) {
      const c: AddressChanges = { addressMode: m };
      if (m === "custom") {
        const url = customUrl().trim();
        if (url === "") {
          setUrlEmpty(true);
          save.reset();
          return;
        }
        c.customUrl = url;
      }
      const unchanged = s && s.addressMode === m && (m !== "custom" || s.customUrl === c.customUrl);
      if (!unchanged) {
        await save.run(c);
        if (save.error()) return;
      }
    }
    navigate("/setup/tv");
  }

  const urlError = () => {
    if (urlEmpty()) return t("address.customUrlEmpty");
    const e = save.error();
    return e?.code === "invalid_custom_url" ? errorText(e) : undefined;
  };
  // The server's English reason for an invalid URL (the translation alone
  // doesn't say what's wrong).
  const urlDetail = () => {
    const e = save.error();
    return e?.code === "invalid_custom_url" && e.message !== e.code ? e.message : undefined;
  };
  const otherError = () => {
    const e = save.error();
    return e && e.code !== "invalid_custom_url" ? errorText(e) : undefined;
  };

  // The step waits for /internet (a VPS has no choice to show); a failure
  // there shows the usual choices.
  return (
    <Show when={vpsKnown()} fallback={<Spinner size={20} />}>
    <AuthFrame
      step={3}
      tvStep={vps() || mode() !== "unset"}
      xwide
      title={t("setupAddress.title")}
      intro={t("setupAddress.intro")}
      footer={
        <>
          <Button variant="primary" class="btn-lg auth-footer-end" busy={save.pending()} onClick={() => void next()}>
            {!vps() && mode() === "unset" ? t("setupAddress.finish") : t("setupAddress.next")}
          </Button>
          <ErrorText class="auth-footer-error">{otherError()}</ErrorText>
        </>
      }
    >
      <form
        class="form"
        novalidate
        onSubmit={(e) => {
          e.preventDefault();
          void next();
        }}
      >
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
        <Show
          when={!vps()}
          fallback={<p class="settings-note">{t("onboarding.address.vps")}</p>}
        >
        <div class="radio-group" role="radiogroup" aria-label={t("setupAddress.title")}>
          <RadioCard
            name="address"
            checked={mode() === "connect"}
            title={t("address.connect")}
            hint={t("address.connectHint")}
            disabled={fromEnv()}
            onSelect={() => choose("connect")}
          />
          <RadioCard
            name="address"
            checked={mode() === "custom"}
            title={t("address.custom")}
            hint={t("address.customHint")}
            disabled={fromEnv()}
            onSelect={() => choose("custom")}
          />
          <Show when={mode() === "custom"}>
            <div class="radio-indent">
              <Field
                class="field-mono"
                type="url"
                autocomplete="off"
                label={t("address.customUrl")}
                placeholder={t("address.customUrlPlaceholder")}
                value={customUrl()}
                readOnly={fromEnv()}
                hint={fromEnv() ? t("address.customUrlFromEnv") : undefined}
                error={urlError()}
                onInput={(e) => {
                  setCustomUrl(e.currentTarget.value);
                  setUrlEmpty(false);
                  save.reset();
                }}
              />
              <Show when={urlDetail()}>
                <span class="settings-detail">{urlDetail()}</span>
              </Show>
            </div>
          </Show>
          <RadioCard
            name="address"
            checked={mode() === "unset"}
            title={t("setupAddress.later")}
            hint={t("setupAddress.laterHint")}
            disabled={fromEnv()}
            onSelect={() => choose("unset")}
          />
        </div>
        </Show>
      </form>
    </AuthFrame>
    </Show>
  );
}
