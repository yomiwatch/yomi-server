// Settings → Transcoding: whether and how video is converted (the hardware
// mode, or off), how many conversions run at once, the upload speed at home
// and the temporary folder; and a new test of the hardware.
import { createSignal, createUniqueId, onCleanup, Show } from "solid-js";
import { api } from "../../api/client";
import type { HardwareKind, HardwareResult, Settings } from "../../api/types";
import Button from "../../components/Button";
import ErrorText from "../../components/ErrorText";
import Field from "../../components/Field";
import Select from "../../components/Select";
import { hardwareName } from "../../events";
import { createAction } from "../../forms";
import { errorText, t } from "../../i18n";
import { createSettingsForm } from "../../settingsForm";
import { refreshStatus, useStatus } from "../../status";
import SettingsPage, { createPageFocus, createSaveErrors } from "./SettingsPage";

/** The PUT /settings body of this page: only the fields that changed. */
interface TranscodingChanges {
  transcodeVideo?: boolean;
  hardwareMode?: string;
  maxTranscodes?: number | null;
  uploadMbps?: number | null;
}

/** Hardware test: allow its 2 minutes plus some slack before giving up. */
const hardwareTestTimeoutMs = 130_000;

// Errors of Save shown at their field; the rest in the save bar.
const fieldOf: Record<string, string> = {
  invalid_max_transcodes: "maxTranscodes",
  invalid_upload_speed: "uploadMbps",
};

/** Whether video may be converted (older servers don't say: yes). */
const savedTranscodeVideo = (s: Settings) => s.transcodeVideo !== false;

export default function Transcoding() {
  const status = useStatus();
  const [transcodeVideo, setTranscodeVideo] = createSignal(true);
  const [hardwareMode, setHardwareMode] = createSignal("auto");
  const [uploadText, setUploadText] = createSignal("");
  const [maxText, setMaxText] = createSignal("");
  const [useDocker, setUseDocker] = createSignal(false);
  const [maxError, setMaxError] = createSignal("");
  // Hardware test.
  const [testedKind, setTestedKind] = createSignal<HardwareKind>();
  const transcodeId = createUniqueId();
  const focus = createPageFocus();

  const form = createSettingsForm<TranscodingChanges>({
    fill(s) {
      setTranscodeVideo(savedTranscodeVideo(s));
      setHardwareMode(s.hardwareMode);
      setMaxText(String(s.maxTranscodes));
      setUploadText(s.uploadMbps > 0 ? String(s.uploadMbps) : "");
      setUseDocker(false);
      setMaxError("");
    },
    /** The changed fields, or undefined when the max field is invalid. */
    changes(s) {
      const c: TranscodingChanges = {};
      if (transcodeVideo() !== savedTranscodeVideo(s)) c.transcodeVideo = transcodeVideo();
      if (hardwareMode() !== s.hardwareMode) c.hardwareMode = hardwareMode();
      if (useDocker()) {
        c.maxTranscodes = null;
      } else if (maxText().trim() !== String(s.maxTranscodes)) {
        const v = maxText().trim();
        if (!/^[1-8]$/.test(v)) return undefined;
        c.maxTranscodes = Number(v);
      }
      const upload = uploadText().trim();
      if (upload !== (s.uploadMbps > 0 ? String(s.uploadMbps) : "")) {
        c.uploadMbps = upload === "" ? null : Number(upload);
      }
      return c;
    },
    onInvalid() {
      setMaxError(t("errors.invalid_max_transcodes"));
      focus.firstInvalid();
    },
    check() {
      setMaxError("");
      return true;
    },
    onSaved(_s, c) {
      if (c.hardwareMode !== undefined) void refreshStatus();
    },
    onError: () => {
      if (errors.atField()) focus.firstInvalid();
    },
    focusAfterDiscard: focus.afterDiscard,
  });
  const errors = createSaveErrors(form, fieldOf, () => maxError() !== "");
  const settings = form.settings;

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

  return (
    <SettingsPage section="transcoding" form={form} focus={focus} barError={errors.bar()}>
      {(s) => (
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
                error={maxError() || errors.field("maxTranscodes")}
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
              error={errors.field("uploadMbps")}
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
      )}
    </SettingsPage>
  );
}
