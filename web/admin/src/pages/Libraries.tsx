// Libraries: a card per library with its scan state and Scan now / Stop,
// Edit and Delete. Unrecognised titles and titles without an age rating are
// handled in Movies and Series (their filters). Scan progress comes from the
// shared GET /status poller; while a scan runs the list is reloaded with each
// status, and whenever the running scans change.
// A running scan shows its phase (ScanProgress); from the click on Scan now
// until the status lists the scan, the card shows it as queued.
import { createEffect, createSignal, For, on, onCleanup, onMount, Show, type Accessor } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { Library } from "../api/types";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import ErrorText from "../components/ErrorText";
import Icon from "../components/Icon";
import LoadError from "../components/LoadError";
import Meta from "../components/Meta";
import { ProgressBar, scanFraction, scanOf, scanParts, type ScanView } from "../components/ScanProgress";
import PageLoading from "../components/PageLoading";
import AddLibraryDialog from "../dialogs/AddLibraryDialog";
import { toServerTime } from "../clock";
import { libraryNamer, relativeTime } from "../events";
import { createAction } from "../forms";
import { errorText, hasKey, t } from "../i18n";
import { cachedQuery, fetchQuery, registerPrefetch } from "../queries";
import { refreshStatus, useStatus } from "../status";
import AppPage from "./AppPage";

registerPrefetch("/libraries", ["/libraries"]);

/** After Scan now / Stop, the button stays busy at most this long for the status to follow. */
export const scanSettleMs = 10_000;

/**
 * Waits for a state to follow an action: after `expect(v)`, `waiting()` is
 * true until `actual()` equals v (undefined: not known yet) or `timeoutMs`
 * passed. Call inside a component.
 */
export function createSettle(actual: Accessor<boolean | undefined>, timeoutMs = scanSettleMs) {
  const [target, setTarget] = createSignal<boolean>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  function done() {
    if (timer !== undefined) clearTimeout(timer);
    timer = undefined;
    setTarget(undefined);
  }
  createEffect(() => {
    const v = target();
    if (v !== undefined && actual() === v) done();
  });
  onCleanup(() => {
    if (timer !== undefined) clearTimeout(timer);
  });
  return {
    /** Waits for `actual()` to become `v`. */
    expect(v: boolean) {
      if (timer !== undefined) clearTimeout(timer);
      timer = setTimeout(done, timeoutMs);
      setTarget(v);
    },
    waiting: () => target() !== undefined,
    /** The state waited for (undefined: not waiting). */
    target,
  };
}

/** Shown from the click on Scan now until the status lists the scan. */
const starting: ScanView = { phase: "queued", done: 0, total: null };

interface CardProps {
  library: Library;
  name: string;
  /** The running scan (status, or the library while the status lags), undefined when none. */
  scan: ScanView | undefined;
  /** Whether the latest status lists a scan of this library (undefined: no status yet). */
  statusScanning: boolean | undefined;
  now: number;
  onScanStarted(): void;
  onStopped(): void;
  onEdit(): void;
  onDelete(): void;
}

function LibraryCard(props: CardProps) {
  const headingId = `library-${props.library.id}`;

  const scan = createAction(async () => {
    try {
      await api("POST", `/libraries/${props.library.id}/scan`);
    } catch (e) {
      // Already scanning is as good as started.
      if (!(e instanceof ApiError && e.code === "library_scanning")) throw e;
    }
    return true;
  });

  const stop = createAction(async () => {
    try {
      await api("POST", `/libraries/${props.library.id}/scan/stop`);
    } catch (e) {
      // It ended by itself in the meantime.
      if (!(e instanceof ApiError && e.code === "scan_not_running")) throw e;
    }
    return true;
  });

  const scanning = () => props.scan !== undefined;

  // After Scan now / Stop the button stays busy until the status (and the
  // library list) show the new state, so it doesn't flicker back meanwhile.
  const settle = createSettle(() => {
    if (props.statusScanning === true && scanning()) return true;
    if (props.statusScanning === false && !props.library.scanning) return false;
    return undefined;
  });

  async function startScan() {
    if (await scan.run()) {
      settle.expect(true);
      props.onScanStarted();
    }
  }

  async function stopScan() {
    if (await stop.run()) {
      settle.expect(false);
      props.onStopped();
    }
  }

  // The scan shown: also from the click on Scan now until the status has it.
  const shownScan = () => props.scan ?? (scan.pending() || settle.target() === true ? starting : undefined);

  // What the button offers: while waiting, still the action that was clicked.
  const offersStop = () => {
    const target = settle.target();
    return target === undefined ? scanning() : !target;
  };

  const countText = () => t(`libraries.count.${props.library.kind}`, { count: props.library.itemCount });

  /** The count and the last scan, shown as separate elements. */
  const lastScanParts = (): string[] => {
    const lib = props.library;
    const r = lib.lastScanResult;
    if (r && "error" in r) {
      const reason =
        r.error === "scan_stopped" ? t("library.scanStopped") : r.error !== "scan_failed" && hasKey(`errors.${r.error}`) ? t(`errors.${r.error}`) : t("library.scanFailed");
      return [countText(), reason];
    }
    if (!lib.lastScanAt) return [countText(), t("library.notScanned")];
    return [countText(), t("libraries.lastScanned", { time: relativeTime(lib.lastScanAt, props.now) })];
  };

  const error = () => scan.error() ?? stop.error();

  return (
    <section class="lib-card" aria-labelledby={headingId}>
      <Icon name={props.library.kind === "series" ? "series" : "film"} size={36} strokeWidth={1.8} class="lib-card-icon" />
      <div class="lib-card-main">
        <h2 id={headingId} class="lib-card-name">
          {props.name}
        </h2>
        <code class="lib-card-path">{props.library.path}</code>
        <Show when={shownScan()} fallback={<Meta class="lib-card-state" parts={lastScanParts()} />}>
          {(s) => (
            <div class="lib-card-progress">
              <ProgressBar class="lib-card-bar" fraction={scanFraction(s())} />
              <Meta class="lib-card-state" parts={scanParts(s())} />
            </div>
          )}
        </Show>
        <Show when={error()}>{(e) => <ErrorText>{errorText(e())}</ErrorText>}</Show>
      </div>
      <div class="row-actions">
        {/* One button for both, so it keeps the focus when the scan starts or ends. */}
        <Button
          size="sm"
          busy={settle.waiting() || (offersStop() ? stop.pending() : scan.pending())}
          onClick={() => void (offersStop() ? stopScan() : startScan())}
        >
          {offersStop() ? t("libraries.stop") : t("libraries.scanNow")}
        </Button>
        <Button size="sm" onClick={() => props.onEdit()}>
          {t("libraries.edit")}
        </Button>
        <Button size="sm" variant="danger" onClick={() => props.onDelete()}>
          {t("libraries.delete")}
        </Button>
      </div>
    </section>
  );
}

function DeleteLibraryDialog(props: { library: Library; onClose(): void; onDeleted(): void }) {
  const remove = createAction(() => api("DELETE", `/libraries/${props.library.id}`).then(() => true));
  return (
    <ConfirmDialog
      open
      danger
      title={t("libraries.deleteTitle")}
      message={t("libraries.deleteMessage", { path: props.library.path })}
      confirmLabel={t("libraries.delete")}
      busy={remove.pending()}
      error={remove.error() ? errorText(remove.error()!) : undefined}
      onClose={() => props.onClose()}
      onConfirm={() => {
        void remove.run().then((ok) => {
          if (ok) props.onDeleted();
        });
      }}
    />
  );
}

export default function Libraries() {
  const status = useStatus();

  // Kept from an earlier visit: shown at once, refreshed on mount.
  const [libraries, setLibraries] = createSignal<Library[] | undefined>(cachedQuery<Library[]>("/libraries"));
  const [librariesError, setLibrariesError] = createSignal<ApiError>();
  // Browser time, ticking; shown on the server's clock (toServerTime).
  const [now, setNow] = createSignal(Date.now());

  // Dialogs: "add" or the library to edit; the library to delete.
  const [libraryDialog, setLibraryDialog] = createSignal<{ existing?: Library }>();
  const [deleting, setDeleting] = createSignal<Library>();

  // Bumped on every local change, so an older GET /libraries can't undo it.
  let version = 0;
  // Only the answer to the latest GET /libraries counts.
  let librariesSeq = 0;

  async function loadLibraries() {
    const v = version;
    const n = ++librariesSeq;
    try {
      const ls = await fetchQuery<Library[]>("/libraries");
      if (n !== librariesSeq) return;
      if (v === version) setLibraries(ls);
      setLibrariesError(undefined);
    } catch (e) {
      if (n === librariesSeq) setLibrariesError(toApiError(e));
    }
    setNow(Date.now());
  }

  function upsert(lib: Library) {
    version++;
    setLibraries((ls) => {
      const list = ls ?? [];
      return list.some((l) => l.id === lib.id) ? list.map((l) => (l.id === lib.id ? lib : l)) : [...list, lib];
    });
  }

  function markScanning(id: number) {
    const lib = libraries()?.find((l) => l.id === id);
    if (lib) upsert({ ...lib, scanning: true, progress: null });
    void refreshStatus();
  }

  onMount(() => void loadLibraries());

  // Keep "last scanned 2 minutes ago" current while the tab is visible.
  const clock = setInterval(() => {
    if (document.visibilityState !== "hidden") setNow(Date.now());
  }, 30_000);
  onCleanup(() => clearInterval(clock));

  // While a library scans, reload the list with each status (so a finished
  // scan shows its result), and whenever the running scans change.
  let lastScanIds: string | undefined;
  createEffect(
    on(status, (s) => {
      if (!s) return;
      const ids = (s.scans ?? []).map((x) => x.libraryId);
      const key = [...ids].sort((a, b) => a - b).join(",");
      const prev = lastScanIds;
      lastScanIds = key;
      if ((prev !== undefined && prev !== key) || libraries()?.some((l) => l.scanning)) void loadLibraries();
    }),
  );

  const statusScanning = (id: number): boolean | undefined => {
    const s = status();
    return s ? (s.scans ?? []).some((x) => x.libraryId === id) : undefined;
  };

  const libraryName = (id: number) => libraryNamer(libraries() ?? [])(id);

  return (
    <AppPage nav="libraries">
      <header class="page-header">
        <div class="page-header-text">
          <h1>{t("nav.libraries")}</h1>
          <p class="page-intro">{t("libraries.intro")}</p>
        </div>
        <Button variant="primary" onClick={() => setLibraryDialog({})}>
          {t("libraries.add")}
        </Button>
      </header>

      <LoadError
        error={librariesError()}
        stale={libraries() !== undefined}
        onRetry={() => {
          setLibrariesError(undefined);
          void loadLibraries();
        }}
      />
      <Show when={!libraries() && !librariesError()}>
        <PageLoading />
      </Show>
      <Show when={libraries()}>
        {(list) => (
          <Show when={list().length > 0} fallback={<p class="card-list lib-empty">{t("libraries.empty")}</p>}>
            <div class="lib-cards">
              {/* By id, so a reload while scanning keeps the cards (and the focus). */}
              <For each={list().map((l) => l.id)}>
                {(id) => (
                  <Show when={list().find((l) => l.id === id)}>
                    {(lib) => (
                      <LibraryCard
                        library={lib()}
                        name={libraryName(id)}
                        scan={scanOf(status(), lib())}
                        statusScanning={statusScanning(id)}
                        now={toServerTime(now())}
                        onScanStarted={() => markScanning(id)}
                        onStopped={() => {
                          void loadLibraries();
                          void refreshStatus();
                        }}
                        onEdit={() => setLibraryDialog({ existing: lib() })}
                        onDelete={() => setDeleting(lib())}
                      />
                    )}
                  </Show>
                )}
              </For>
            </div>
          </Show>
        )}
      </Show>

      <Show when={libraryDialog()} keyed>
        {(d) => (
          <AddLibraryDialog
            open
            existing={d.existing}
            onClose={() => setLibraryDialog(undefined)}
            onSaved={(lib) => upsert(lib)}
            onDone={(lib) => {
              upsert({ ...lib, scanning: true, progress: null });
              setLibraryDialog(undefined);
              void refreshStatus();
            }}
          />
        )}
      </Show>

      <Show when={deleting()} keyed>
        {(lib) => (
          <DeleteLibraryDialog
            library={lib}
            onClose={() => setDeleting(undefined)}
            onDeleted={() => {
              version++;
              setLibraries((ls) => ls?.filter((l) => l.id !== lib.id));
              setDeleting(undefined);
            }}
          />
        )}
      </Show>
    </AppPage>
  );
}
