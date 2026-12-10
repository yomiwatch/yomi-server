// Devices: pair a TV (PairForm, with a profile
// lock) and the paired TVs. A row shows the name, what it can play ("4K",
// "HDR10", "H.265"), its household (hidden with one household), the profile
// it is locked to and who paired it (an administrator or a user), "Watching <title>" from the status
// or when it was last active, the number of active playback problems with
// "Reset" (asks first; from the device's activeFailures) or "unknown" while
// the list couldn't be refreshed, "Change" (name, household) and "Unpair" (asks first).
// The list reloads after pairing, Change, Unpair and Reset.
import { createSignal, For, onMount, Show } from "solid-js";
import { api, toApiError, type ApiError } from "../api/client";
import type { Device, DeviceCapabilities, Household, Profile } from "../api/types";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import Icon from "../components/Icon";
import LoadError from "../components/LoadError";
import Meta from "../components/Meta";
import PairForm from "../components/PairForm";
import PageLoading from "../components/PageLoading";
import DeviceDialog from "../dialogs/DeviceDialog";
import { serverNow } from "../clock";
import { relativeTime } from "../events";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { cachedQuery, fetchQuery, registerPrefetch } from "../queries";
import { useStatus } from "../status";
import AppPage from "./AppPage";

/**
 * What a TV can play in short: resolution, HDR formats and the best codec,
 * e.g. ["4K", "HDR10", "H.265"] (shown as separate elements, Meta). These
 * are format names, the same in every language; only "Capabilities unknown"
 * (not reported yet) is translated.
 */
export function capabilitiesSummary(c: DeviceCapabilities | null): string[] {
  if (!c) return [t("devices.capsUnknown")];
  const video = (c.video ?? []).map((v) => v.toLowerCase());
  const parts: string[] = [];
  if (c.maxWidth >= 3840) parts.push("4K");
  else if (c.maxWidth >= 1920) parts.push("1080p");
  if (c.hdr10) parts.push("HDR10");
  if (c.dolbyVision) parts.push("Dolby Vision");
  if (video.includes("hevc")) parts.push("H.265");
  else if (video.includes("h264")) parts.push("H.264");
  return parts.length > 0 ? parts : [t("devices.capsUnknown")];
}

registerPrefetch("/devices", ["/devices", "/households", "/profiles"]);

export default function Devices() {
  const status = useStatus();
  // The lists kept from an earlier visit show at once, refreshed below.
  const [devices, setDevices] = createSignal<Device[] | undefined>(cachedQuery<Device[]>("/devices"));
  const [households, setHouseholds] = createSignal<Household[]>(cachedQuery<Household[]>("/households") ?? []);
  // Each list fails on its own: a failed GET /households doesn't hide the
  // devices, nor make their problem counts unknown.
  const [devicesError, setDevicesError] = createSignal<ApiError>();
  const [householdsError, setHouseholdsError] = createSignal<ApiError>();
  // Only for the names of the lock profiles; without them a lock still shows.
  const [profiles, setProfiles] = createSignal<Profile[]>(cachedQuery<Profile[]>("/profiles") ?? []);
  const loadError = () => devicesError() ?? householdsError();
  const [editing, setEditing] = createSignal<Device>();
  const [confirmUnpair, setConfirmUnpair] = createSignal<Device>();
  const [confirmReset, setConfirmReset] = createSignal<Device>();
  // Errors belong to the confirmation they happened in, not the next one.
  const [unpairFailed, setUnpairFailed] = createSignal(false);
  const [resetFailed, setResetFailed] = createSignal(false);
  let seq = 0;

  // The list shows as soon as GET /devices answers; the households (only
  // for the chip and the Change dialog) follow when they come.
  function load() {
    const n = ++seq;
    fetchQuery<Device[]>("/devices").then(
      (list) => {
        if (n !== seq) return;
        setDevices(list);
        setDevicesError(undefined);
      },
      (e: unknown) => {
        if (n === seq) setDevicesError(toApiError(e));
      },
    );
    fetchQuery<Household[]>("/households").then(
      (list) => {
        if (n !== seq) return;
        setHouseholds(list);
        setHouseholdsError(undefined);
      },
      (e: unknown) => {
        if (n === seq) setHouseholdsError(toApiError(e));
      },
    );
    fetchQuery<Profile[]>("/profiles").then(
      (list) => {
        if (n === seq) setProfiles(list);
      },
      () => {},
    );
  }
  onMount(load);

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
    load();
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
    load();
  }

  const householdName = (id: number) => households().find((h) => h.id === id)?.name ?? "";
  const lockText = (d: Device) => {
    if (d.lockedProfileId === null) return undefined;
    const p = profiles().find((p) => p.id === d.lockedProfileId);
    return p ? t("devices.lockedTo", { name: p.name }) : t("devices.lockedToUnknown");
  };
  const pairedByText = (d: Device) =>
    !d.pairedBy
      ? t("devices.pairedByAdmin")
      : d.pairedBy.username === null
        ? t("devices.pairedByRemoved")
        : t("devices.pairedByUser", { name: d.pairedBy.username });
  const byId = (id: number) => devices()?.find((d) => d.id === id);
  /**
   * The active playback problems of a device; null (unknown) while the
   * device list couldn't be refreshed, as the counts may be outdated.
   */
  const problems = (d: Device): number | null => (devicesError() ? null : d.activeFailures ?? 0);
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
        <PairForm chooseProfile onPaired={() => load()} />
      </section>

      <section class="ov-section" aria-labelledby="devices-list">
        <h2 id="devices-list">{t("devices.listTitle")}</h2>

        <LoadError
          error={loadError()}
          stale={devices() !== undefined}
          onRetry={() => {
            setDevicesError(undefined);
            setHouseholdsError(undefined);
            load();
          }}
        />
        <Show when={!devices() && !devicesError()}>
          <PageLoading />
        </Show>

        <Show when={devices()}>
          <Show when={devices()!.length > 0} fallback={<p class="card-list profiles-empty">{t("devices.empty")}</p>}>
            <ul class="card-list device-list" aria-label={t("devices.listTitle")}>
              <For each={devices()!.map((d) => d.id)}>
                {(id) => (
                  <Show when={byId(id)}>
                    {(d) => (
                      <li class="row device-row">
                        <Icon name="tv" class="device-icon" />
                        <span class="row-main">
                          <span class="row-title" title={d().name}>
                            {d().name}
                          </span>
                          <Meta class="row-sub" parts={capabilitiesSummary(d().capabilities)} />
                          <Meta class="row-sub" parts={[lockText(d()), pairedByText(d())]} />
                          <Show when={households().length > 1}>
                            <span class="chip">{householdName(d().householdId)}</span>
                          </Show>
                        </span>
                        <span class="device-state">
                          <Show
                            when={watching(id)}
                            fallback={<span class="row-sub">{t("devices.lastActive", { time: relativeTime(d().lastSeen, serverNow()) })}</span>}
                          >
                            {(w) => (
                              <span class="device-watching">
                                <span class="dot" aria-hidden="true" />
                                {t("devices.watching", { title: w().title })}
                              </span>
                            )}
                          </Show>
                          <Show when={problems(d()) === null}>
                            <span class="device-problems">
                              <Icon name="alert" size={16} />
                              <span>{t("devices.problemsUnknown")}</span>
                            </span>
                          </Show>
                          <Show when={(problems(d()) ?? 0) > 0}>
                            <span class="device-problems">
                              <Icon name="alert" size={16} />
                              <span>{t("devices.problems", { count: problems(d()) ?? 0 })}</span>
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
          <DeviceDialog device={d} households={households()} onClose={() => setEditing(undefined)} onChanged={() => load()} />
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
