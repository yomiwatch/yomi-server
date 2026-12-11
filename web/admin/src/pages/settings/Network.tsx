// Settings → Network: the address and pairing (Yomi Connect, an own address
// or none), with the Yomi Connect status from GET /status, and "Reachable
// via the internet" (InternetSection, which saves by itself). The address
// applies at once (no restart). A custom URL from YOMI_CUSTOM_URL wins over
// the setting and is shown read-only.
import { createSignal, Show } from "solid-js";
import type { AddressMode, Settings, StatusConnect } from "../../api/types";
import ConfirmDialog from "../../components/ConfirmDialog";
import Field from "../../components/Field";
import RadioCard from "../../components/RadioCard";
import { connectErrorText } from "../../connectError";
import { longDate } from "../../events";
import { t } from "../../i18n";
import { createSettingsForm } from "../../settingsForm";
import { refreshStatus, useStatus } from "../../status";
import { nav } from "../../webApp";
import InternetSection from "../InternetSection";
import SettingsPage, { createPageFocus, createSaveErrors } from "./SettingsPage";

/** The PUT /settings body of this page: only the fields that changed. */
interface NetworkChanges {
  addressMode?: AddressMode;
  customUrl?: string;
}

// Errors of Save shown at their field; the rest in the save bar.
const fieldOf: Record<string, string> = {
  invalid_custom_url: "customUrl",
};

/** Whether this page was loaded through an SSH tunnel (loopback), where the admin screen always answers. */
function onLoopback(host: string): boolean {
  const name = host.replace(/:\d+$/, "");
  return name === "localhost" || name === "[::1]" || name.startsWith("127.");
}

/** The address mode the server has (YOMI_CUSTOM_URL forces "custom"). */
function savedMode(s: Settings): AddressMode {
  if (s.customUrlSource === "env") return "custom";
  // Older servers don't report it: an own address, else Yomi Connect.
  return s.addressMode ?? (s.customUrl !== "" ? "custom" : "connect");
}

export default function Network() {
  const status = useStatus();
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
  // The server's port on a VPS (GET /internet): the port of <id>.yomi.direct.
  const [vpsPort, setVpsPort] = createSignal(0);
  const [vpsAddress, setVpsAddress] = createSignal<NetworkChanges>();
  const focus = createPageFocus();

  const form = createSettingsForm<NetworkChanges>({
    fill(s) {
      setAddressMode(savedMode(s));
      setCustomUrl(s.customUrlSource === "env" ? s.customUrlEffective : s.customUrl);
      setAddressEmpty(false);
    },
    changes(s) {
      const c: NetworkChanges = {};
      if (s.customUrlSource === "env") return c;
      const mode = addressMode();
      const url = customUrl().trim();
      if (mode !== savedMode(s) || (mode === "custom" && url !== s.customUrl)) {
        c.addressMode = mode;
        if (mode === "custom") c.customUrl = url;
      }
      return c;
    },
    check(_s, c) {
      if (c.addressMode === "custom" && c.customUrl === "") {
        setAddressEmpty(true);
        focus.firstInvalid();
        return false;
      }
      if (vps() && c.addressMode === "custom") {
        setVpsAddress(c);
        return false;
      }
      return true;
    },
    // The pairing status depends on the address. On a VPS the admin
    // screen only answers on the address in use: go there.
    onSaved(s, c) {
      if (c.addressMode === undefined) return;
      if (vps()) {
        const origin = adminOrigin(s);
        const here = nav.host();
        if (origin && new URL(origin).host !== here && !onLoopback(here)) {
          nav.assign(`${origin}/admin/settings/network`);
          return;
        }
      }
      void refreshStatus();
    },
    onError: () => {
      if (errors.atField()) focus.firstInvalid();
    },
    focusAfterDiscard: focus.afterDiscard,
  });
  const errors = createSaveErrors(form, fieldOf, addressEmpty);
  const settings = form.settings;

  /** Where the admin screen answers on a VPS with settings s: the own address, else <id>.yomi.direct on the server's port. */
  function adminOrigin(s: Settings): string | undefined {
    if (s.customUrlEffective) {
      try {
        return new URL(s.customUrlEffective).origin;
      } catch {
        return undefined;
      }
    }
    const host = status()?.connect?.hostname;
    return host && vpsPort() ? `https://${host}:${vpsPort()}` : undefined;
  }

  /** Confirms the own address on a VPS and saves. */
  async function confirmVpsAddress() {
    const c = vpsAddress();
    setVpsAddress(undefined);
    if (c) await form.saveChanges(c);
  }

  /** Whether the custom URL comes from YOMI_CUSTOM_URL (not changeable here). */
  const addressFromEnv = () => settings()?.customUrlSource === "env";

  /** The stored address was refused at startup as invalid: no restart will apply it. */
  const addressRejected = () => {
    const s = settings();
    return !!s && s.customUrlSource !== "env" && !!s.customUrlRejected;
  };

  /** A custom URL is in use, so Yomi Connect not being registered is expected. */
  const ownAddressInEffect = () => (settings()?.customUrlEffective ?? "") !== "";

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
    const e = form.save.error();
    return e?.code === "invalid_custom_url" && e.message !== e.code ? e.message : undefined;
  };

  const addressError = () => {
    if (addressEmpty()) return t("address.customUrlEmpty");
    const e = errors.field("customUrl");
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
    <SettingsPage
      section="network"
      form={form}
      focus={focus}
      barError={errors.bar()}
      dialogs={
        <>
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
        </>
      }
    >
      {() => (
        <>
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
                  // With an own address TVs get that address; Yomi Connect
                  // only handles pairing then and requests no certificate.
                  if (ownAddressInEffect()) return settings()?.customUrlEffective ?? "";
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
                          <Show when={!ownAddressInEffect()}>
                            <dt>{t("settings.certificate")}</dt>
                            <dd>
                              {x().certificateExpiresAt
                                ? t("settings.certificateUntil", { date: longDate(x().certificateExpiresAt!) })
                                : x().state === "starting"
                                  ? t("settings.certificateRequesting")
                                  : t("settings.certificateWaiting")}
                            </dd>
                          </Show>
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

          <InternetSection
            onInfo={(i) => {
              setVps(i.vps === true);
              setVpsPort(i.port ?? 0);
            }}
          />
        </>
      )}
    </SettingsPage>
  );
}
