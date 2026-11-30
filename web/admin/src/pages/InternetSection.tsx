// "Reachable via the internet" (Settings): a switch, the external port, the
// router rule to set up and a live check of the port. It saves by itself
// (PUT /internet), not with the Settings form. Turning it on or off, and
// changing the port, ask first; a failed NAT-loopback check only warns.
// While on, a line says whether Yomi Connect confirmed it (active, the
// public IP), what it said (lastError), or why it has not published the
// public address yet (publicCheck: it could not confirm this server answers
// there). Below it, in Connect mode and with an own address, the switch "Admin
// screen from outside" (PUT /internet/admin): off by itself, and not
// available while internet access is off. On a VPS (vps) both are fixed on:
// only a line says so, with no switches.
import { createSignal, For, onMount, Show } from "solid-js";
import { api, toApiError } from "../api/client";
import type { Internet, InternetCheck } from "../api/types";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Spinner from "../components/Spinner";
import Switch from "../components/Switch";
import { createAction } from "../forms";
import { errorText, hasKey, t } from "../i18n";

const titleId = "settings-internet";
const switchId = "settings-internet-switch";
const adminSwitchId = "settings-internet-admin";

/** The address links get once the external port is `port`. */
function addressFor(info: Internet, port: number): string {
  return `https://${info.hostname}${port === 443 ? "" : `:${port}`}`;
}

export default function InternetSection(props: { onInfo?: (i: Internet) => void } = {}) {
  const [info, setInfo] = createSignal<Internet>();
  const [loadError, setLoadError] = createSignal<string>();
  const [port, setPort] = createSignal("");
  const [check, setCheck] = createSignal<InternetCheck>();
  // What the open dialog is for: turning on / changing the port, or turning off.
  const [asking, setAsking] = createSignal<"on" | "off">();

  function show(i: Internet) {
    setInfo(i);
    props.onInfo?.(i);
    setPort(String(i.enabled ? i.port : i.suggestedPort));
  }

  async function load() {
    try {
      show(await api<Internet>("GET", "/internet"));
      setLoadError(undefined);
    } catch (e) {
      setLoadError(errorText(toApiError(e)));
    }
  }
  onMount(() => void load());

  const portNumber = () => (/^\d+$/.test(port().trim()) ? Number(port()) : NaN);
  const portError = () => {
    const n = portNumber();
    return port() !== "" && !(n >= 1 && n <= 65535) ? t("errors.invalid_internet_port") : undefined;
  };
  const portChanged = () => info()?.enabled === true && portNumber() !== info()!.port;

  const doCheck = createAction(async () => {
    const r = await api<InternetCheck>("POST", "/internet/check", { port: portNumber() });
    setCheck(r);
  });
  const apply = createAction(async (enabled: boolean) => {
    const body = enabled ? { enabled, port: portNumber() } : { enabled };
    show(await api<Internet>("PUT", "/internet", body));
    setCheck(undefined);
    setAsking(undefined);
  });

  const setAdmin = createAction(async (enabled: boolean) => {
    show(await api<Internet>("PUT", "/internet/admin", { enabled }));
  });

  function edit(value: string) {
    setPort(value);
    setCheck(undefined);
    doCheck.reset();
  }
  function ask(which: "on" | "off") {
    if (which === "on" && !(portNumber() >= 1 && portNumber() <= 65535)) return;
    apply.reset();
    setAsking(which);
  }
  function close() {
    setAsking(undefined);
    apply.reset();
  }

  /** The confirm text for turning on / changing the port: warnings first. */
  const onMessage = () => {
    const i = info()!;
    const parts = [t("internet.confirmOn", { port: portNumber() })];
    if (check()?.loopback !== "ok") parts.push(t("internet.warnLoopback", { hostname: i.hostname }));
    if (addressFor(i, portNumber()) !== i.webUrl) {
      parts.push(t("internet.warnAddress", { address: addressFor(i, portNumber()) }));
      if (i.openInvitations > 0) parts.push(t("internet.shareInvitations", { count: i.openInvitations }));
      if (i.openPasswordLinks > 0) parts.push(t("internet.sharePasswordLinks", { count: i.openPasswordLinks }));
      parts.push(t("internet.shareIcons"));
    }
    return parts.join(" ");
  };

  /** What Yomi Connect made of it, in plain words; "" while off. */
  const stateLine = () => {
    const i = info()!;
    if (!i.enabled) return "";
    const key = `internet.reason.${i.lastError}`;
    const reason = hasKey(key) ? t(key) : t("internet.reason.unknown", { code: i.lastError });
    const where = { webUrl: i.webUrl, publicIp: i.publicIp };
    if (i.lastError === "address_failed") {
      // Not reached: Connect said nothing.
      return i.active ? t("internet.state.staleNotReached", where) : t("internet.state.notReached");
    }
    if (i.active) return i.lastError ? t("internet.state.stale", { ...where, reason }) : t("internet.state.active", where);
    if (i.lastError) return t("internet.state.refused", { reason });
    if (i.publicCheck && i.publicCheck !== "ok") {
      const checkKey = `internet.check.${i.publicCheck}`;
      const why = hasKey(checkKey) ? t(checkKey) : t("internet.reason.unknown", { code: i.publicCheck });
      return t("internet.state.unverified", { port: i.port, reason: why });
    }
    return t("internet.state.pending");
  };

  /** One plain-words line for a check result, "" when there is none. */
  const line = (kind: "outside" | "loopback", result: string) => {
    const key = `internet.${kind}.${result}`;
    const i = info()!;
    return hasKey(key)
      ? t(key, { publicIp: check()?.publicIp ?? "", port: portNumber(), lanIp: i.lanIp, internalPort: i.internalPort })
      : "";
  };

  /** The admin screen switch; it saves by itself. */
  const adminSwitch = (i: Internet) => (
    <>
      <div class="settings-row">
        <Switch
          id={adminSwitchId}
          labelledBy={`${adminSwitchId}-text`}
          describedBy={`${adminSwitchId}-hint`}
          checked={i.adminEnabled}
          disabled={!i.adminAvailable || !i.adminChangeable || setAdmin.pending()}
          onChange={(on) => {
            setAdmin.reset();
            void setAdmin.run(on);
          }}
        />
        <span id={`${adminSwitchId}-text`}>{t("internet.admin.label")}</span>
      </div>
      <p class="settings-note" id={`${adminSwitchId}-hint`}>
        {t("internet.admin.hint")}
      </p>
      <Show when={!i.adminAvailable}>
        <p class="settings-note">{t("internet.admin.needsInternet")}</p>
      </Show>
      <Show when={i.adminAvailable && !i.adminChangeable}>
        <p class="settings-note">{t("internet.admin.lanOnly")}</p>
      </Show>
      <ErrorText>{setAdmin.error() && errorText(setAdmin.error()!)}</ErrorText>
    </>
  );

  return (
    <section class="card" aria-labelledby={titleId}>
      <h2 id={titleId}>{t("internet.title")}</h2>
      <Show when={loadError()}>
        <ErrorText>{loadError()}</ErrorText>
      </Show>
      <Show when={info()} fallback={<Show when={!loadError()}><Spinner size={20} /></Show>}>
        {(i) => (
          <Show
            when={!i().vps}
            fallback={<p class="settings-note">{t("internet.vps")}</p>}
          >
          <Show
            when={i().available}
            fallback={
              <>
                <p class="settings-note">{t(`internet.unavailable.${i().reason}`)}</p>
                <Show when={i().adminAvailable}>{adminSwitch(i())}</Show>
              </>
            }
          >
            <div class="settings-row">
              <Switch
                id={switchId}
                labelledBy={`${titleId} ${switchId}-text`}
                checked={i().enabled}
                onChange={(on) => ask(on ? "on" : "off")}
              />
              <span id={`${switchId}-text`}>{i().enabled ? t("internet.on") : t("internet.off")}</span>
            </div>
            <Show when={stateLine()}>
              <p class="settings-note" role="status">
                {stateLine()}
              </p>
            </Show>
            <p class="settings-note">{t("internet.intro")}</p>
            <Field
              label={t("internet.port")}
              type="number"
              inputmode="numeric"
              min="1"
              max="65535"
              value={port()}
              hint={t("internet.portHint", { port: i().suggestedPort })}
              error={portError()}
              onInput={(e) => edit(e.currentTarget.value)}
            />
            <p class="settings-note">
              {t("internet.router", { port: portNumber() || i().suggestedPort, lanIp: i().lanIp, internalPort: i().internalPort })}
            </p>
            <div class="settings-row">
              <Button busy={doCheck.pending()} disabled={!!portError() || !(portNumber() >= 1)} onClick={() => void doCheck.run()}>
                {t("internet.check")}
              </Button>
              <Show when={portChanged() && !portError()}>
                <Button variant="primary" onClick={() => ask("on")}>
                  {t("internet.changePort")}
                </Button>
              </Show>
            </div>
            <ErrorText>{doCheck.error() && errorText(doCheck.error()!)}</ErrorText>
            <Show when={check()}>
              {(c) => (
                <div class="settings-note" role="status">
                  <For each={[line("outside", c().outside), line("loopback", c().loopback)].filter(Boolean)}>
                    {(text) => <p>{text}</p>}
                  </For>
                </div>
              )}
            </Show>
            {adminSwitch(i())}
          </Show>
          </Show>
        )}
      </Show>

      <ConfirmDialog
        open={asking() === "on"}
        title={t(info()?.enabled ? "internet.changePortTitle" : "internet.onTitle")}
        message={info() ? onMessage() : ""}
        confirmLabel={t(info()?.enabled ? "internet.changePort" : "internet.turnOn")}
        busy={apply.pending()}
        error={apply.error() && errorText(apply.error()!)}
        onConfirm={() => void apply.run(true)}
        onClose={close}
      />
      <ConfirmDialog
        open={asking() === "off"}
        title={t("internet.offTitle")}
        message={t("internet.confirmOff", { port: info()?.port ?? 0 })}
        confirmLabel={t("internet.turnOff")}
        danger
        busy={apply.pending()}
        error={apply.error() && errorText(apply.error()!)}
        onConfirm={() => void apply.run(false)}
        onClose={close}
      />
    </section>
  );
}
