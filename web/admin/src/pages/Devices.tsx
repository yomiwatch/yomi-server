// Devices (canvas "BeheerApparaten"): pair a TV (PairForm) and the paired
// TVs. A row shows the name, what it can play ("4K · HDR10 · H.265"), its
// household (hidden with one household), "Watching · <title>" from the status
// or when it was last active, the number of active playback problems with
// "Reset" (asks first) or "unknown" when they couldn't be loaded, "Change" (name, household) and "Unpair" (asks first).
// The list reloads after pairing, Change, Unpair and Reset.
import { createSignal, For, onMount, Show } from "solid-js";
import { api, toApiError, type ApiError } from "../api/client";
import type { Device, DeviceCapabilities, Failure, Household } from "../api/types";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import Icon from "../components/Icon";
import LoadError from "../components/LoadError";
import PairForm from "../components/PairForm";
import Spinner from "../components/Spinner";
import DeviceDialog from "../dialogs/DeviceDialog";
import { relativeTime } from "../events";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { useStatus } from "../status";
import AppPage from "./AppPage";

/**
 * What a TV can play in short: resolution, HDR formats and the best codec,
 * e.g. "4K · HDR10 · H.265". These are format names, the same in every
 * language; only "Capabilities unknown" (not reported yet) is translated.
 */
export function capabilitiesSummary(c: DeviceCapabilities | null): string {
  if (!c) return t("devices.capsUnknown");
  const video = (c.video ?? []).map((v) => v.toLowerCase());
  const parts: string[] = [];
  if (c.maxWidth >= 3840) parts.push("4K");
  else if (c.maxWidth >= 1920) parts.push("1080p");
  if (c.hdr10) parts.push("HDR10");
  if (c.dolbyVision) parts.push("Dolby Vision");
  if (video.includes("hevc")) parts.push("H.265");
  else if (video.includes("h264")) parts.push("H.264");
  return parts.length > 0 ? parts.join(" · ") : t("devices.capsUnknown");
}

interface Data {
  devices: Device[];
  households: Household[];
}

export default function Devices() {
  const status = useStatus();
  const [data, setData] = createSignal<Data>();
  const [loadError, setLoadError] = createSignal<ApiError>();
  // Active playback problems per device id (null: couldn't be loaded;
  // missing: not loaded yet).
  const [problems, setProblems] = createSignal<Record<number, number | null>>({});
  const [editing, setEditing] = createSignal<Device>();
  const [confirmUnpair, setConfirmUnpair] = createSignal<Device>();
  const [confirmReset, setConfirmReset] = createSignal<Device>();
  // Errors belong to the confirmation they happened in, not the next one.
  const [unpairFailed, setUnpairFailed] = createSignal(false);
  const [resetFailed, setResetFailed] = createSignal(false);
  let seq = 0;

  /** The number of active playback problems of a device; null when unknown. */
  function problemCount(d: Device): Promise<number | null> {
    return api<Failure[]>("GET", `/devices/${d.id}/failures`).then(
      (fs) => fs.filter((f) => f.active).length,
      () => null,
    );
  }

  async function loadProblems(devices: Device[], n: number) {
    const counts = await Promise.all(devices.map(problemCount));
    if (n !== seq) return;
    setProblems(Object.fromEntries(devices.map((d, i) => [d.id, counts[i]])));
  }

  async function load() {
    const n = ++seq;
    try {
      const [devices, households] = await Promise.all([api<Device[]>("GET", "/devices"), api<Household[]>("GET", "/households")]);
      if (n !== seq) return;
      setData({ devices, households });
      setLoadError(undefined);
      void loadProblems(devices, n);
    } catch (e) {
      if (n === seq) setLoadError(toApiError(e));
    }
  }
  onMount(() => void load());

  const unpair = createAction((id: number) => api<void>("DELETE", `/devices/${id}`));
  const reset = createAction((id: number) => api<void>("DELETE", `/devices/${id}/failures`));

  async function confirmUnpairNow() {
    const d = confirmUnpair();
    if (!d) return;
    await unpair.run(d.id);
    // Already gone counts as done.
    if (unpair.error() && unpair.error()!.code !== "device_not_found") {
      setUnpairFailed(true);
      return;
    }
    setConfirmUnpair(undefined);
    void load();
  }

  async function confirmResetNow() {
    const d = confirmReset();
    if (!d) return;
    await reset.run(d.id);
    if (reset.error() && reset.error()!.code !== "device_not_found") {
      setResetFailed(true);
      return;
    }
    setConfirmReset(undefined);
    void load();
  }

  const households = () => data()?.households ?? [];
  const householdName = (id: number) => households().find((h) => h.id === id)?.name ?? "";
  const byId = (id: number) => data()?.devices.find((d) => d.id === id);
  const watching = (id: number) => status()?.watching?.find((w) => w.deviceId === id);

  return (
    <AppPage nav="devices">
      <header class="page-header">
        <div class="page-header-text">
          <h1>{t("nav.devices")}</h1>
          <p class="page-intro">{t("devices.intro")}</p>
        </div>
      </header>

      <section class="card" aria-labelledby="devices-pair">
        <div class="section-head">
          <h2 id="devices-pair">{t("devices.pairTitle")}</h2>
          <p class="section-intro">{t("devices.pairIntro")}</p>
        </div>
        <PairForm onPaired={() => void load()} />
      </section>

      <section class="ov-section" aria-labelledby="devices-list">
        <h2 id="devices-list">{t("devices.listTitle")}</h2>

        <LoadError
          error={loadError()}
          stale={data() !== undefined}
          onRetry={() => {
            setLoadError(undefined);
            void load();
          }}
        />
        <Show when={!data() && !loadError()}>
          <Spinner label />
        </Show>

        <Show when={data()}>
          <Show when={data()!.devices.length > 0} fallback={<p class="card-list profiles-empty">{t("devices.empty")}</p>}>
            <ul class="card-list device-list" aria-label={t("devices.listTitle")}>
              <For each={data()!.devices.map((d) => d.id)}>
                {(id) => (
                  <Show when={byId(id)}>
                    {(d) => (
                      <li class="row device-row">
                        <Icon name="tv" class="device-icon" />
                        <span class="row-main">
                          <span class="row-title">{d().name}</span>
                          <span class="row-sub">{capabilitiesSummary(d().capabilities)}</span>
                          <Show when={households().length > 1}>
                            <span class="chip">{householdName(d().householdId)}</span>
                          </Show>
                        </span>
                        <span class="device-state">
                          <Show
                            when={watching(id)}
                            fallback={<span class="row-sub">{t("devices.lastActive", { time: relativeTime(d().lastSeen, Date.now()) })}</span>}
                          >
                            {(w) => (
                              <span class="device-watching">
                                <span class="dot" aria-hidden="true" />
                                {t("devices.watching", { title: w().title })}
                              </span>
                            )}
                          </Show>
                          <Show when={problems()[id] === null}>
                            <span class="device-problems">
                              <Icon name="alert" size={16} />
                              <span>{t("devices.problemsUnknown")}</span>
                            </span>
                          </Show>
                          <Show when={(problems()[id] ?? 0) > 0}>
                            <span class="device-problems">
                              <Icon name="alert" size={16} />
                              <span>{t("devices.problems", { count: problems()[id] ?? 0 })}</span>
                              <Button
                                size="sm"
                                variant="ghost"
                                aria-label={t("devices.resetNamed", { name: d().name })}
                                onClick={() => {
                                  setResetFailed(false);
                                  setConfirmReset(d());
                                }}
                              >
                                {t("devices.reset")}
                              </Button>
                            </span>
                          </Show>
                        </span>
                        <span class="row-actions">
                          <Button size="sm" aria-label={t("devices.changeNamed", { name: d().name })} onClick={() => setEditing(d())}>
                            {t("devices.change")}
                          </Button>
                          <Button
                            size="sm"
                            variant="danger"
                            aria-label={t("devices.unpairNamed", { name: d().name })}
                            onClick={() => {
                              setUnpairFailed(false);
                              setConfirmUnpair(d());
                            }}
                          >
                            {t("devices.unpair")}
                          </Button>
                        </span>
                      </li>
                    )}
                  </Show>
                )}
              </For>
            </ul>
          </Show>
        </Show>
      </section>

      <Show when={editing()} keyed>
        {(d) => (
          <DeviceDialog device={d} households={households()} onClose={() => setEditing(undefined)} onChanged={() => void load()} />
        )}
      </Show>

      <ConfirmDialog
        open={confirmUnpair() !== undefined}
        title={t("devices.unpairTitle", { name: confirmUnpair()?.name ?? "" })}
        message={t("devices.unpairMessage", { name: confirmUnpair()?.name ?? "" })}
        confirmLabel={t("devices.unpair")}
        danger
        busy={unpair.pending()}
        error={unpairFailed() && unpair.error() ? errorText(unpair.error()!) : undefined}
        onClose={() => setConfirmUnpair(undefined)}
        onConfirm={() => void confirmUnpairNow()}
      />

      <ConfirmDialog
        open={confirmReset() !== undefined}
        title={t("devices.resetTitle")}
        message={t("devices.resetMessage", { name: confirmReset()?.name ?? "" })}
        confirmLabel={t("devices.reset")}
        busy={reset.pending()}
        error={resetFailed() && reset.error() ? errorText(reset.error()!) : undefined}
        onClose={() => setConfirmReset(undefined)}
        onConfirm={() => void confirmResetNow()}
      />
    </AppPage>
  );
}
