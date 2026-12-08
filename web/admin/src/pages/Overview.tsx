// Overview: the status pill, four cards
// (library, now watching, transcoding, pairing service), what is busy (a
// scan with its phase, see ScanProgress; the TMDB enrichment unless a scan
// shows it as its matching phase; the re-fetch of age ratings) and the
// recent events. Everything comes from the shared GET /status poller; the
// Recent list is reloaded when the status changes (at most every 15 s)
// and every minute while the tab is visible. While scans run, the libraries
// are reloaded with each status, so the Busy list names them as they are now.
import { A } from "@solidjs/router";
import { createEffect, createSignal, For, on, onCleanup, onMount, Show, type JSX } from "solid-js";
import { ApiError, toApiError } from "../api/client";
import type { AddressMode, Event, EventsResponse, Library, Status } from "../api/types";
import { noteServerTime, toServerTime } from "../clock";
import Button from "../components/Button";
import ErrorText from "../components/ErrorText";
import Icon from "../components/Icon";
import Meta from "../components/Meta";
import { ProgressBar, scanFraction, scanParts } from "../components/ScanProgress";
import PageLoading from "../components/PageLoading";
import UpdateBanner, { ServerTooOldNotice } from "../components/UpdateBanner";
import { eventsOf, eventText, hardwareName, libraryNamer, longDate, relativeTime } from "../events";
import { errorText, hasKey, lang, t, tParts } from "../i18n";
import { connectErrorText } from "../connectError";
import { cachedQuery, fetchQuery, registerPrefetch } from "../queries";
import { loadSettings } from "../settings";
import { refreshStatus, statusError, useStatus } from "../status";
import AppPage from "./AppPage";

/** How many events the Recent list shows. */
export const recentLimit = 20;
/** The Recent list is reloaded at most this often. */
export const recentMinIntervalMs = 15_000;
/** The Recent list is reloaded at least this often while the tab is visible. */
export const recentRefreshMs = 60_000;

const recentPath = `/events?limit=${recentLimit}`;

registerPrefetch("/", ["/libraries", recentPath]);

// What, in a status, means the Recent list may have news.
function signature(s: Status): string {
  return JSON.stringify([
    s.scans?.map((x) => x.libraryId),
    s.enrichment?.running,
    s.ratingRefetch?.running,
    s.metadataRefetch?.running,
    s.counts,
    s.problems,
    s.hardware?.kind,
    s.hardwareTesting,
    s.connect?.registered,
    s.connect?.state,
    s.connect?.certificateExpiresAt,
  ]);
}

/** A plain date ("2027-01-15") as a long date, whatever the browser's time zone. */
function noticeDate(d: string): string {
  return longDate(/^\d{4}-\d{2}-\d{2}$/.test(d) ? `${d}T12:00:00` : d);
}

function Card(props: { id: string; title: string; value: string; children?: JSX.Element }) {
  return (
    <section class="ov-card" aria-labelledby={props.id}>
      <h2 id={props.id} class="ov-card-title">
        {props.title}
      </h2>
      <div class="ov-card-value">{props.value}</div>
      {props.children}
    </section>
  );
}

/** A busy task: what, a bar (null: indeterminate) and how far. */
function BusyRow(props: { label: JSX.Element; fraction: number | null; value: string | string[] }) {
  return (
    <li class="ov-busy-row">
      <span class="ov-busy-label">{props.label}</span>
      <ProgressBar class="ov-busy-bar" fraction={props.fraction} />
      <Meta class="ov-busy-value" parts={typeof props.value === "string" ? [props.value] : props.value} />
    </li>
  );
}

export default function Overview() {
  const status = useStatus();
  // Kept from an earlier visit: shown at once, refreshed on mount.
  const keptEvents = cachedQuery<EventsResponse>(recentPath);
  const [libraries, setLibraries] = createSignal<Library[]>(cachedQuery<Library[]>("/libraries") ?? []);
  const [events, setEvents] = createSignal<Event[] | undefined>(keptEvents && eventsOf(keptEvents).events.slice(0, recentLimit));
  const [eventsError, setEventsError] = createSignal<ApiError>();
  const [customHost, setCustomHost] = createSignal("");
  // From GET /settings, with the custom host; undefined from older servers.
  const [addressMode, setAddressMode] = createSignal<AddressMode>();
  // Whether GET /settings has answered (or failed) at least once.
  const [settingsSettled, setSettingsSettled] = createSignal(false);
  // Browser time, ticking; shown on the server's clock (toServerTime).
  const [now, setNow] = createSignal(Date.now());

  let lastLoad = 0;
  let pending: ReturnType<typeof setTimeout> | undefined;
  let lastSignature: string | undefined;
  let settingsAsked = false;
  // Only the answer to the latest GET /libraries counts.
  let librariesSeq = 0;

  /** Reloads the libraries (for their names); a failure keeps the last list. */
  async function loadLibraries() {
    const n = ++librariesSeq;
    try {
      const libs = await fetchQuery<Library[]>("/libraries");
      if (n === librariesSeq) setLibraries(libs);
    } catch {
      // The names stay as they were; the next status or reload tries again.
    }
  }

  async function loadRecent() {
    lastLoad = Date.now();
    const [, evs] = await Promise.allSettled([loadLibraries(), fetchQuery<EventsResponse>(recentPath)]);
    if (evs.status === "fulfilled") {
      const r = eventsOf(evs.value);
      noteServerTime(r.now);
      setEvents(r.events.slice(0, recentLimit));
      setEventsError(undefined);
    } else if (!events()) {
      setEventsError(toApiError(evs.reason));
    }
    setNow(Date.now());
  }

  function retry() {
    setEventsError(undefined);
    void loadRecent();
  }

  // Reload soon, but not more often than every 15 s.
  function scheduleRecent() {
    if (pending !== undefined) return;
    const wait = Math.max(0, lastLoad + recentMinIntervalMs - Date.now());
    pending = setTimeout(() => {
      pending = undefined;
      void loadRecent();
    }, wait);
  }

  onMount(() => void loadRecent());

  const visible = () => document.visibilityState !== "hidden";

  // Events that don't change the status (a TV paired, a title edited) still
  // show up within a minute; a tab coming back after a while reloads at once.
  const refresh = setInterval(() => {
    if (visible()) scheduleRecent();
  }, recentRefreshMs);
  function onVisibilityChange() {
    if (visible() && Date.now() - lastLoad >= recentRefreshMs) scheduleRecent();
  }
  document.addEventListener("visibilitychange", onVisibilityChange);

  const clock = setInterval(() => setNow(Date.now()), 30_000);
  onCleanup(() => {
    clearInterval(clock);
    clearInterval(refresh);
    document.removeEventListener("visibilitychange", onVisibilityChange);
    if (pending !== undefined) clearTimeout(pending);
  });

  createEffect(
    on(status, (s) => {
      if (!s) return;
      const sig = signature(s);
      if (lastSignature !== undefined && sig !== lastSignature) scheduleRecent();
      // Busy names the scanning libraries: keep their names current (a
      // library renamed or added meanwhile). The first status comes with the
      // first loadRecent.
      if (lastSignature !== undefined && (s.scans?.length ?? 0) > 0) void loadLibraries();
      lastSignature = sig;
      // Without (a registered) Yomi Connect the pairing card shows the host
      // of the custom URL in effect, if any, or that no address is set up.
      if (!s.connect?.registered && !settingsAsked) {
        settingsAsked = true;
        loadSettings().then(
          (st) => {
            setAddressMode(st.addressMode);
            setSettingsSettled(true);
            try {
              setCustomHost(st.customUrlEffective ? new URL(st.customUrlEffective).host : "");
            } catch {
              setCustomHost("");
            }
          },
          // Ask again with the next status.
          () => {
            settingsAsked = false;
            setSettingsSettled(true);
          },
        );
      }
    }),
  );

  const libraryName = (id: number | null) => libraryNamer(libraries())(id);

  // --- the pill ---
  const problems = (s: Status) => s.problems ?? [];
  /**
   * The problems the pill names. connect_server_too_old has its own notice
   * with the step right below, so the pill does not repeat it; as the only
   * problem the pill just says an update is needed.
   */
  const pillProblems = (s: Status) => problems(s).filter((p) => p !== "connect_server_too_old");
  const problemText = (s: Status) => {
    const first = pillProblems(s)[0];
    if (first === undefined) return t("overview.connectError.server_too_old");
    return hasKey(`status.problems.${first}`) ? t(`status.problems.${first}`) : first;
  };

  // --- the cards ---
  const watchingLine = (s: Status): string[] => {
    const w = s.watching?.[0];
    if (!w) return [t("overview.nothingPlaying")];
    const method = hasKey(`overview.method.${w.method}`) ? t(`overview.method.${w.method}`) : w.method;
    const parts = [w.deviceName, w.title, method];
    if (w.remote) {
      parts.push(t("overview.remote"));
      if (w.quality) parts.push(t("overview.quality", { height: w.quality.height }));
    }
    return parts;
  };

  const hardwareValue = (s: Status) => {
    if (s.hardwareTesting) return t("overview.hardwareTesting");
    const kind = s.hardware?.kind;
    return kind ? hardwareName(kind) : t("hardware.unknown");
  };

  const hardwareLine = (s: Status): string[] => {
    const speed = s.hardware?.speed4K ?? 0;
    const n = new Intl.NumberFormat(lang(), { maximumFractionDigits: 1 }).format(speed);
    const speedText =
      speed <= 0 ? t("overview.speedUnknown") : speed >= 1 ? t("overview.speedPossible", { speed: n }) : t("overview.speedTooSlow", { speed: n });
    const mode = s.hardware?.mode === "cpu" ? t("overview.modeCpu") : t("overview.modeAuto");
    return [speedText, mode];
  };

  /** Yomi Connect is off or unregistered while an own address is in use: not a problem. */
  const connectUnused = (s: Status) => (!s.connect || !s.connect.registered) && customHost() !== "";

  /**
   * No address chosen yet: Yomi Connect isn't contacted and TVs can't pair.
   * The live state wins; the settings (read once) only count without it.
   */
  const notSetUp = (s: Status) => {
    if (customHost() !== "") return false;
    const state = s.connect?.state;
    return state !== undefined ? state === "not_set_up" : addressMode() === "unset";
  };

  /**
   * An older server (no state) without a registration: what to show depends
   * on the settings (own address or not), so wait for them.
   */
  const waitingForSettings = (s: Status) => s.connect?.state === undefined && !s.connect?.registered && !settingsSettled();

  const connectValue = (s: Status) => {
    const c = s.connect;
    if (waitingForSettings(s)) return t("common.loading");
    if (notSetUp(s)) return t("overview.notSetUp");
    if (connectUnused(s)) return t("overview.notUsedOwnAddress");
    if (!c) return t("overview.notUsed");
    if (c.state === "starting") return t("overview.connectStarting");
    if (c.state === "registered") return t("overview.connected");
    if (c.lastError || c.state === "error") return t("overview.connectProblem");
    return c.registered ? t("overview.connected") : t("overview.notRegistered");
  };

  const connectLines = (s: Status): string[] => {
    const c = s.connect;
    if (waitingForSettings(s) || notSetUp(s)) return [];
    if (connectUnused(s)) return [customHost()];
    if (!c) return [];
    const lines: string[] = [];
    if (c.lastError) {
      lines.push(connectErrorText("overview", c));
    }
    if (c.hostname || c.address) lines.push(c.hostname || c.address);
    const until = c.certificateExpiresAt ? longDate(c.certificateExpiresAt) : "";
    if (until) lines.push(t("overview.certificateUntil", { date: until }));
    else if (c.state === "starting") lines.push(t("overview.certificateRequesting"));
    else if (problems(s).includes("certificate_missing")) lines.push(t("overview.certificateWaiting"));
    return lines;
  };

  /**
   * The enrichment as its own row: not while a scan is in its matching
   * phase, whose row shows that same round.
   */
  const enrichmentRow = (s: Status) => s.enrichment?.running === true && !(s.scans ?? []).some((x) => x.phase === "matching");

  type Refetch = { running: boolean; done: number; total: number };
  const refetchText = (r: Refetch) => {
    if (r.total <= 0) return "";
    const n = new Intl.NumberFormat(lang());
    return t("scan.of", { done: n.format(r.done), total: n.format(r.total) });
  };
  const refetchFraction = (r: Refetch) => (r.total > 0 ? Math.min(1, r.done / r.total) : null);

  const busy = (s: Status) =>
    (s.scans?.length ?? 0) > 0 ||
    s.enrichment?.running === true ||
    s.ratingRefetch?.running === true ||
    s.metadataRefetch?.running === true;

  return (
    <AppPage nav="overview">
      <header class="page-header">
        <h1>{t("nav.overview")}</h1>
        <span role="status" class="ov-pill-live">
          <Show when={status()}>
            {(s) => (
              <span class="ov-pill">
                <span class="dot" classList={{ "dot-problem": problems(s()).length > 0 }} />
                <Show when={problems(s()).length === 0} fallback={<span>{problemText(s())}</span>}>
                  <span>{t("overview.allGood")}</span>
                </Show>
                <Show when={pillProblems(s()).length > 1}>
                  <span class="ov-pill-more">{t("overview.moreProblems", { count: pillProblems(s()).length - 1 })}</span>
                </Show>
              </span>
            )}
          </Show>
        </span>
      </header>

      <Show
        when={status()}
        fallback={
          <Show when={statusError()} fallback={<PageLoading />}>
            {(e) => (
              <div class="form-actions">
                <ErrorText>{errorText(e())}</ErrorText>
                <Button size="sm" onClick={() => void refreshStatus()}>
                  {t("common.retry")}
                </Button>
              </div>
            )}
          </Show>
        }
      >
        {(s) => (
          <>
            <div class="ov-notices">
              <Show when={s().update}>{(u) => <UpdateBanner update={u()} install={s().install ?? "docker"} />}</Show>
              <Show when={problems(s()).includes("connect_server_too_old")}>
                <ServerTooOldNotice install={s().install ?? "docker"} />
              </Show>
              <Show when={s().compatNotice}>
                {(c) => (
                  <p class="notice">
                    <Icon name="alert" size={18} />
                    {t(`update.compat.${c().component}`, { date: noticeDate(c().date) })}
                  </p>
                )}
              </Show>
              <For each={s().deprecatedEnv ?? []}>
                {(d) => (
                  <p class="notice">
                    <Icon name="alert" size={18} />
                    {t("update.deprecatedEnv", { old: d.old, new: d.new })}
                  </p>
                )}
              </For>
            </div>
            <div class="ov-cards">
              <Card id="ov-library" title={t("overview.library")} value={t("overview.movies", { count: s().counts?.movies ?? 0 })}>
                <div class="ov-card-sub">
                  <Meta parts={[t("overview.series", { count: s().counts?.series ?? 0 }), t("overview.episodes", { count: s().counts?.episodes ?? 0 })]} />
                </div>
              </Card>
              <Card id="ov-watching" title={t("overview.watching")} value={t("common.devices", { count: s().watching?.length ?? 0 })}>
                <Meta class="ov-card-sub" parts={watchingLine(s())} />
              </Card>
              <Card id="ov-hardware" title={t("overview.transcoding")} value={hardwareValue(s())}>
                <Show when={s().hardware}>
                  <Meta class="ov-card-sub" parts={hardwareLine(s())} />
                </Show>
              </Card>
              <Card id="ov-connect" title={t("overview.pairing")} value={connectValue(s())}>
                <For each={connectLines(s())}>{(line) => <div class="ov-card-sub">{line}</div>}</For>
                <Show when={notSetUp(s())}>
                  <div class="ov-card-sub">
                    <A href="/settings/network">{t("overview.setUpInSettings")}</A>
                  </div>
                </Show>
              </Card>
            </div>

            <Show when={busy(s())}>
              <section class="ov-section" aria-labelledby="ov-busy">
                <h2 id="ov-busy">{t("overview.busy")}</h2>
                <ul class="card-list ov-busy-list">
                  <For each={s().scans ?? []}>
                    {(scan) => (
                      <BusyRow
                        label={tParts("overview.scanning", { library: <strong class="text-strong">{libraryName(scan.libraryId)}</strong> })}
                        fraction={scanFraction(scan)}
                        value={scanParts(scan)}
                      />
                    )}
                  </For>
                  <Show when={enrichmentRow(s())}>
                    <BusyRow
                      label={t("overview.enrichment")}
                      fraction={s().enrichment.total > 0 ? s().enrichment.done / s().enrichment.total : 0}
                      value={`${s().enrichment.done}/${s().enrichment.total}`}
                    />
                  </Show>
                  <Show when={s().ratingRefetch?.running && s().ratingRefetch}>
                    {(r) => <BusyRow label={t("overview.ratingRefetch")} fraction={refetchFraction(r())} value={refetchText(r())} />}
                  </Show>
                  <Show when={s().metadataRefetch?.running && s().metadataRefetch}>
                    {(r) => <BusyRow label={t("overview.metadataRefetch")} fraction={refetchFraction(r())} value={refetchText(r())} />}
                  </Show>
                </ul>
              </section>
            </Show>
          </>
        )}
      </Show>

      <section class="ov-section" aria-labelledby="ov-recent">
        <h2 id="ov-recent">{t("overview.recent")}</h2>
        <Show when={eventsError()}>
          {(e) => (
            <div class="form-actions">
              <ErrorText>{errorText(e())}</ErrorText>
              <Button size="sm" onClick={retry}>
                {t("common.retry")}
              </Button>
            </div>
          )}
        </Show>
        <Show when={!events() && !eventsError()}>
          <PageLoading compact />
        </Show>
        <Show when={events()}>
          {(list) => (
            <Show when={list().length > 0} fallback={<p class="card-list ov-empty">{t("overview.recentEmpty")}</p>}>
              <ul class="card-list ov-recent-list">
                <For each={list()}>
                  {(e) => {
                    const r = () => eventText(e, { libraryName });
                    return (
                      <li class="ov-recent-row">
                        <time class="ov-time" datetime={e.at}>
                          {relativeTime(e.at, toServerTime(now()))}
                        </time>
                        <span class="ov-recent-text meta">
                          <span>{r().text}</span>
                          <Show when={r().action}>{(a) => <A href={a().href}>{a().label}</A>}</Show>
                        </span>
                      </li>
                    );
                  }}
                </For>
              </ul>
            </Show>
          )}
        </Show>
      </section>
    </AppPage>
  );
}
