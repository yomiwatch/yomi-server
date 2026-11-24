// Libraries (canvas "BeheerBibliotheken"): a card per library with its scan
// state and Scan now / Stop, Edit and Delete; the unrecognised files
// (GET /unmatched) and the titles without an age rating
// (GET /items?unrated=true, 50 at a time) with the "Edit title" dialog; and
// the Unraid mapping hint. Scan progress comes from the shared GET /status
// poller; while a scan runs the list is reloaded with each status, and when
// a scan ends the two title lists are reloaded too (the unrated one also when
// a re-fetch of age ratings ends).
// Deep link from the Overview: /libraries?item=<id>#unmatched scrolls to the
// unrecognised files and opens "Edit title" for that item.
// A running scan shows its phase (ScanProgress); from the click on Scan now
// until the status lists the scan, the card shows it as queued.
import { useLocation, useNavigate, useSearchParams } from "@solidjs/router";
import { createEffect, createSignal, For, on, onCleanup, onMount, Show, type Accessor } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { Item, ItemPage, Library, UnmatchedItem } from "../api/types";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import ErrorText from "../components/ErrorText";
import Icon from "../components/Icon";
import LoadError from "../components/LoadError";
import Meta from "../components/Meta";
import { ProgressBar, scanFraction, scanOf, scanParts, type ScanView } from "../components/ScanProgress";
import Spinner from "../components/Spinner";
import AddLibraryDialog from "../dialogs/AddLibraryDialog";
import EditTitleDialog from "../dialogs/EditTitleDialog";
import { toServerTime } from "../clock";
import { libraryNamer, relativeTime } from "../events";
import { createAction } from "../forms";
import { errorText, hasKey, t, tParts } from "../i18n";
import { cachedQuery, fetchQuery, registerPrefetch } from "../queries";
import { useRatingSystem } from "../ratings";
import { refreshStatus, useStatus } from "../status";
import AppPage from "./AppPage";

/** Titles without a rating are loaded this many at a time. */
export const unratedPageSize = 50;
// The server's maximum page size.
const maxPageSize = 200;

const unratedPath = (offset: number, limit: number) => `/items?unrated=true&offset=${offset}&limit=${limit}`;

registerPrefetch("/libraries", ["/libraries", "/unmatched", unratedPath(0, unratedPageSize)]);

// Fetches the first `want` items in pages of at most `maxPage`, de-duplicated
// by id. It stops early on a short page or when the total is reached, and
// returns undefined as soon as `stale()` says a newer load has started.
export async function fetchPages(
  want: number,
  maxPage: number,
  getPage: (offset: number, limit: number) => Promise<ItemPage>,
  stale: () => boolean = () => false,
): Promise<ItemPage | undefined> {
  const items: Item[] = [];
  const seen = new Set<number>();
  let offset = 0;
  let total = 0;
  for (;;) {
    const limit = Math.min(maxPage, want - offset);
    const page = await getPage(offset, limit);
    if (stale()) return undefined;
    for (const i of page.items) {
      if (!seen.has(i.id)) {
        seen.add(i.id);
        items.push(i);
      }
    }
    offset += page.items.length;
    total = page.total;
    if (page.items.length < limit || offset >= want || offset >= total) break;
  }
  return { items, total };
}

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
  // The rating labels, for the unrated list and the Edit title dialog.
  const ratingSystem = useRatingSystem();
  const location = useLocation();
  const navigate = useNavigate();
  const [params] = useSearchParams<{ item?: string }>();

  // Removes ?item from the URL, keeping the page, other parameters and the
  // hash. (setSearchParams would navigate to a bare "#unmatched" when item
  // is the only parameter, which the router takes as "/": the Overview.)
  function dropItemParam() {
    const search = new URLSearchParams(location.search);
    if (!search.has("item")) return;
    search.delete("item");
    const qs = search.toString();
    navigate(`${location.pathname}${qs ? `?${qs}` : ""}${location.hash}`, { replace: true, scroll: false, resolve: false });
  }

  // Kept from an earlier visit: shown at once, refreshed on mount.
  const [libraries, setLibraries] = createSignal<Library[] | undefined>(cachedQuery<Library[]>("/libraries"));
  const [librariesError, setLibrariesError] = createSignal<ApiError>();
  const [unmatched, setUnmatched] = createSignal<UnmatchedItem[] | undefined>(cachedQuery<UnmatchedItem[]>("/unmatched"));
  const [unmatchedError, setUnmatchedError] = createSignal<ApiError>();
  const [unrated, setUnrated] = createSignal<ItemPage | undefined>(cachedQuery<ItemPage>(unratedPath(0, unratedPageSize)));
  const [unratedError, setUnratedError] = createSignal<ApiError>();
  const [moreError, setMoreError] = createSignal<ApiError>();
  const [loadingMore, setLoadingMore] = createSignal(false);
  // Browser time, ticking; shown on the server's clock (toServerTime).
  const [now, setNow] = createSignal(Date.now());
  // A deep link to a title that could not be opened.
  const [notice, setNotice] = createSignal<string>();

  // Dialogs: "add" or the library to edit; the library to delete; the item to edit.
  const [libraryDialog, setLibraryDialog] = createSignal<{ existing?: Library }>();
  const [deleting, setDeleting] = createSignal<Library>();
  const [editing, setEditing] = createSignal<Item | UnmatchedItem>();

  let unmatchedSection: HTMLElement | undefined;
  // Bumped on every local change, so an older GET /libraries can't undo it.
  let version = 0;
  // Only the answer to the latest GET /libraries (and /unmatched) counts.
  let librariesSeq = 0;
  let unmatchedSeq = 0;
  // Bumped whenever the edited title changes (opened, closed, page left), so a
  // late GET /items/{id} for the deep link can't replace the title shown.
  let editingSeq = 0;
  // Bumped on every reload of the unrated list (a late "Show more" is dropped).
  let unratedVersion = 0;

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

  async function loadUnmatched(): Promise<UnmatchedItem[] | undefined> {
    const n = ++unmatchedSeq;
    try {
      const list = await fetchQuery<UnmatchedItem[]>("/unmatched");
      if (n !== unmatchedSeq) return list;
      setUnmatched(list);
      setUnmatchedError(undefined);
      return list;
    } catch (e) {
      if (n === unmatchedSeq) setUnmatchedError(toApiError(e));
      return undefined;
    }
  }

  // Reloads the unrated titles, as many as were shown (at least one page),
  // in pages of at most the server's maximum.
  async function loadUnrated() {
    const v = ++unratedVersion;
    const want = Math.max(unratedPageSize, unrated()?.items.length ?? 0);
    try {
      const result = await fetchPages(
        want,
        maxPageSize,
        (offset, limit) => fetchQuery<ItemPage>(unratedPath(offset, limit)),
        () => v !== unratedVersion,
      );
      if (!result) return;
      setUnrated(result);
      setUnratedError(undefined);
      setMoreError(undefined);
    } catch (e) {
      if (v === unratedVersion) setUnratedError(toApiError(e));
    }
  }

  async function showMore() {
    const cur = unrated();
    if (!cur || loadingMore()) return;
    const v = unratedVersion;
    setLoadingMore(true);
    setMoreError(undefined);
    try {
      const page = await api<ItemPage>("GET", unratedPath(cur.items.length, unratedPageSize));
      if (v === unratedVersion) {
        const seen = new Set(cur.items.map((i) => i.id));
        setUnrated({ items: [...cur.items, ...page.items.filter((i) => !seen.has(i.id))], total: page.total });
      }
    } catch (e) {
      if (v === unratedVersion) setMoreError(toApiError(e));
    } finally {
      setLoadingMore(false);
    }
  }

  function refreshTitles() {
    void loadUnmatched();
    void loadUnrated();
    void loadLibraries();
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

  // The deep link: scroll to the unrecognised files for #unmatched, and open
  // "Edit title" for ?item=<id>, from that list or else fetched by itself.
  // A title that is gone (or no movie or series) gets a notice instead, and
  // ?item is dropped so a reload doesn't try again.
  // `my`: editingSeq when the page opened; a title opened (or closed) since
  // then wins over the deep link.
  async function openDeepLink(list: UnmatchedItem[] | undefined, my: number) {
    if (location.hash === "#unmatched") unmatchedSection?.scrollIntoView?.({ block: "start" });
    if (params.item === undefined) return;
    const id = Number(params.item);
    let item: Item | UnmatchedItem | undefined;
    let failure: ApiError | undefined;
    if (Number.isInteger(id) && id > 0) {
      item = list?.find((i) => i.id === id);
      if (!item) {
        try {
          item = await api<Item>("GET", `/items/${id}`);
        } catch (e) {
          failure = toApiError(e);
        }
      }
    }
    // Another title was opened (or the page left) meanwhile: that one counts.
    if (my !== editingSeq) return;
    if (item) {
      openEditing(item);
      return;
    }
    setNotice(failure && failure.code !== "item_not_found" && failure.code !== "not_found" ? errorText(failure) : t("libraries.itemGone"));
    dropItemParam();
  }

  onMount(() => {
    void loadLibraries();
    void loadUnrated();
    const my = editingSeq;
    void loadUnmatched().then((list) => openDeepLink(list, my));
  });

  // Keep "last scanned 2 minutes ago" current while the tab is visible.
  const clock = setInterval(() => {
    if (document.visibilityState !== "hidden") setNow(Date.now());
  }, 30_000);
  onCleanup(() => {
    clearInterval(clock);
    editingSeq++;
  });

  // While a library scans, reload the list with each status (so a finished
  // scan shows its result); when a scan ends, reload the title lists too.
  // When a re-fetch of age ratings ends, the titles without one may have
  // changed; when a re-fetch of titles and descriptions ends, their titles.
  let lastScanIds: string | undefined;
  let lastRefetching: boolean | undefined;
  let lastMetadataRefetching: boolean | undefined;
  createEffect(
    on(status, (s) => {
      if (!s) return;
      const refetching = s.ratingRefetch?.running === true;
      const metadataRefetching = s.metadataRefetch?.running === true;
      if (lastMetadataRefetching === true && !metadataRefetching) refreshTitles();
      else if (lastRefetching === true && !refetching) void loadUnrated();
      lastRefetching = refetching;
      lastMetadataRefetching = metadataRefetching;
      const ids = (s.scans ?? []).map((x) => x.libraryId);
      const key = [...ids].sort((a, b) => a - b).join(",");
      const prev = lastScanIds;
      lastScanIds = key;
      if (prev !== undefined && prev !== key) {
        const ended = prev.split(",").some((id) => id !== "" && !ids.includes(Number(id)));
        if (ended) refreshTitles();
        else void loadLibraries();
        return;
      }
      if (libraries()?.some((l) => l.scanning)) void loadLibraries();
    }),
  );


  const statusScanning = (id: number): boolean | undefined => {
    const s = status();
    return s ? (s.scans ?? []).some((x) => x.libraryId === id) : undefined;
  };

  const libraryName = (id: number) => libraryNamer(libraries() ?? [])(id);

  function openEditing(item: Item | UnmatchedItem) {
    editingSeq++;
    setEditing(item);
  }

  function closeEditing() {
    editingSeq++;
    setEditing(undefined);
    dropItemParam();
  }

  const unratedTitle = (i: Item) => (i.year === null ? i.title : t("libraries.titleYear", { title: i.title, year: i.year }));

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
        <Spinner label />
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

      <section class="ov-section" id="unmatched" ref={unmatchedSection} aria-labelledby="lib-unmatched">
        <div class="section-head">
          <h2 id="lib-unmatched">{t("libraries.unmatchedTitle")}</h2>
          <p class="section-intro">{t("libraries.unmatchedIntro")}</p>
        </div>
        <Show when={notice()}>
          <p class="notice" role="status">
            <Icon name="alert" size={18} />
            <span>{notice()}</span>
          </p>
        </Show>
        <LoadError
          error={unmatchedError()}
          stale={unmatched() !== undefined}
          onRetry={() => {
            setUnmatchedError(undefined);
            void loadUnmatched();
          }}
        />
        <Show when={!unmatched() && !unmatchedError()}>
          <Spinner label />
        </Show>
        <Show when={unmatched()}>
          {(list) => (
            <Show when={list().length > 0} fallback={<p class="card-list lib-empty">{t("libraries.unmatchedEmpty")}</p>}>
              <ul class="card-list lib-list">
                <For each={list()}>
                  {(item) => (
                    <li class="row">
                      <code class="lib-row-path">{item.path}</code>
                      <button type="button" class="link-button lib-row-action" onClick={() => openEditing(item)}>
                        {t("libraries.matchManually")}
                      </button>
                    </li>
                  )}
                </For>
              </ul>
            </Show>
          )}
        </Show>
      </section>

      <section class="ov-section" aria-labelledby="lib-unrated">
        <div class="section-head">
          <h2 id="lib-unrated">{t("libraries.unratedTitle")}</h2>
          <p class="section-intro">
            {ratingSystem() ? t("libraries.unratedIntroSystem", { system: ratingSystem()!.name }) : t("libraries.unratedIntro")}
          </p>
        </div>
        <LoadError
          error={unratedError()}
          stale={unrated() !== undefined}
          onRetry={() => {
            setUnratedError(undefined);
            void loadUnrated();
          }}
        />
        <Show when={!unrated() && !unratedError()}>
          <Spinner label />
        </Show>
        <Show when={unrated()}>
          {(page) => (
            <Show when={page().items.length > 0} fallback={<p class="card-list lib-empty">{t("libraries.unratedEmpty")}</p>}>
              <ul class="card-list lib-list">
                <For each={page().items}>
                  {(item) => (
                    <li class="row">
                      <span class="row-main">
                        <span class="row-title">{unratedTitle(item)}</span>
                        <span class="row-sub">{t(`libraries.itemKind.${item.kind}`)}</span>
                      </span>
                      <button type="button" class="link-button lib-row-action" onClick={() => openEditing(item)}>
                        {t("libraries.setRating")}
                      </button>
                    </li>
                  )}
                </For>
              </ul>
              <ErrorText>{moreError() ? errorText(moreError()!) : undefined}</ErrorText>
              <Show when={page().items.length < page().total}>
                <div>
                  <Button size="sm" busy={loadingMore()} onClick={() => void showMore()}>
                    {t("libraries.showMore")}
                  </Button>
                </div>
              </Show>
            </Show>
          )}
        </Show>
      </section>

      <p class="hint-box">
        {tParts("libraries.unraidHint", {
          host: <code>{t("libraries.unraidHost")}</code>,
          container: <code>{t("libraries.unraidContainer")}</code>,
        })}
      </p>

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
              void loadUnmatched();
              void loadUnrated();
            }}
          />
        )}
      </Show>

      <Show when={editing()} keyed>
        {(item) => <EditTitleDialog item={item} onClose={closeEditing} onChanged={refreshTitles} />}
      </Show>
    </AppPage>
  );
}
