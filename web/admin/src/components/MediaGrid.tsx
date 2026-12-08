// The Movies and Series pages: a list or a grid of titles, 60 at a time (GET /items?kind=…),
// with a debounced search, a sort, a library filter when the kind has more than
// one library, and a ⋯ menu per tile (Edit title, Scan library). More pages load
// when a sentinel below the grid scrolls into view; without IntersectionObserver
// the "Load more" button does it. A change of search, sort or library starts over
// and an answer for an older list (generation) is dropped. Search, sort and
// library live in the URL query, so Back from a title restores them. A saved
// Edit title patches its tile in place.
import { useSearchParams } from "@solidjs/router";
import { Dynamic } from "solid-js/web";
import { createEffect, createMemo, createSignal, For, on, onCleanup, Show } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import { languageShort } from "../titleFormat";
import type { BrowseItem, BrowsePage, ItemKind, Library, MediaFilter, MediaView, TitleDetail } from "../api/types";
import EditTitleDialog from "../dialogs/EditTitleDialog";
import { libraryNamer } from "../events";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { cachedQuery, fetchQuery, registerPrefetch } from "../queries";
import AppPage from "../pages/AppPage";
import type { NavKey } from "./Nav";
import ErrorText from "./ErrorText";
import Icon from "./Icon";
import MediaPosters from "./MediaPosters";
import MediaTable from "./MediaTable";
import LoadError from "./LoadError";
import PageLoading from "./PageLoading";
import Spinner from "./Spinner";
import Button from "./Button";

export type Sort = "recent" | "title" | "year";

export const pageSize = 60;
/** Typing pause before the search runs. */
export const searchDebounceMs = 300;

/** The GET path of one page of titles; `q`, `library` and `filter` only when set. */
export function browsePath(kind: ItemKind, q: string, sort: Sort, offset: number, limit: number, library?: number, filter?: MediaFilter): string {
  let path = `/items?kind=${kind}&sort=${sort}&offset=${offset}&limit=${limit}`;
  if (library !== undefined) path += `&library=${library}`;
  if (filter !== undefined && filter !== "all") path += `&filter=${filter}`;
  if (q !== "") path += `&q=${encodeURIComponent(q)}`;
  return path;
}

/** POST /items/{id}/scan */
export interface TitleScanResult {
  added: number;
  updated: number;
  removed: number;
  problems: number;
  /** The title had no files left and was removed. */
  gone: boolean;
}

/** "Dune scanned: 1 new, 2 updated", "Dune scanned: nothing changed" or "Dune was removed: …". */
export function titleScanText(title: string, r: TitleScanResult): string {
  if (r.gone) return t("media.titleScanGone", { title });
  const parts: string[] = [];
  if (r.added > 0) parts.push(t("media.titleScanAdded", { n: r.added }));
  if (r.updated > 0) parts.push(t("media.titleScanUpdated", { n: r.updated }));
  if (r.removed > 0) parts.push(t("media.titleScanRemoved", { n: r.removed }));
  if (r.problems > 0) parts.push(t("media.titleScanProblems", { n: r.problems }));
  return t("media.titleScanned", { title, changes: parts.length > 0 ? parts.join(", ") : t("media.titleScanNoChanges") });
}

/**
 * Scans the folders of one title: says so with onNotice while it runs, then
 * calls onDone with the result. Shared by the grid and the detail page.
 */
export function createTitleScanAction(onNotice: (message: string | undefined) => void, onDone: (item: { id: number }, r: TitleScanResult) => void) {
  return createAction(async (item: { id: number; title: string }) => {
    onNotice(t("media.titleScanning", { title: item.title }));
    try {
      const r = await api<TitleScanResult>("POST", `/items/${item.id}/scan`);
      onNotice(titleScanText(item.title, r));
      onDone(item, r);
    } catch (e) {
      onNotice(undefined);
      throw e;
    }
  });
}

registerPrefetch("/movies", ["/libraries", browsePath("movie", "", "recent", 0, pageSize)]);
registerPrefetch("/series", ["/libraries", browsePath("series", "", "recent", 0, pageSize)]);

/**
 * Starts a library scan for the library of an item (already scanning counts as
 * started) and reports it with onStarted. Shared by the grid and the detail page.
 */
export function createScanAction(libraries: () => Library[], onStarted: (message: string) => void) {
  return createAction(async (item: { libraryId: number }) => {
    try {
      await api("POST", `/libraries/${item.libraryId}/scan`);
    } catch (e) {
      // Already scanning is as good as started.
      if (!(e instanceof ApiError && e.code === "library_scanning")) throw e;
    }
    onStarted(t("media.scanStarted", { library: libraryNamer(libraries())(item.libraryId) }));
  });
}

/** The filter chips: "Without NL subtitles" only while a subtitle language is wanted (or the filter is on). */
function filters(p: BrowsePage): MediaFilter[] {
  const all: MediaFilter[] = ["all", "unrecognized", "unrated"];
  return (p.subtitleLanguages ?? []).length > 0 ? [...all, "nosubs"] : all;
}

function count(p: BrowsePage, f: MediaFilter): number {
  return f === "nosubs" ? (p.counts.noSubs ?? 0) : p.counts[f === "all" ? "all" : f];
}

const viewKey = "yomi.admin.mediaView";

function savedView(): MediaView {
  try {
    return localStorage.getItem(viewKey) === "grid" ? "grid" : "list";
  } catch {
    return "list";
  }
}

export interface MediaGridProps {
  kind: ItemKind;
}

export default function MediaGrid(props: MediaGridProps) {
  const kind = props.kind;
  const nav: NavKey = kind === "movie" ? "movies" : "series";
  const [params, setParams] = useSearchParams<{ q?: string; sort?: string; library?: string; filter?: string; view?: string }>();
  const q = () => (params.q ?? "").trim();
  const sort = (): Sort => (params.sort === "title" || params.sort === "year" ? params.sort : "recent");
  const library = () => {
    const n = Number(params.library);
    return params.library && Number.isInteger(n) ? n : undefined;
  };
  const filter = (): MediaFilter => (params.filter === "unrecognized" || params.filter === "unrated" || params.filter === "nosubs" ? params.filter : "all");
  const view = (): MediaView => (params.view === "grid" || params.view === "list" ? params.view : savedView());
  function chooseView(v: MediaView) {
    try {
      localStorage.setItem(viewKey, v);
    } catch {
      // Not remembered; the URL still carries it.
    }
    setParams({ view: v }, { replace: true });
  }
  const [text, setText] = createSignal(params.q ?? "");
  const [libraries, setLibraries] = createSignal<Library[]>(cachedQuery<Library[]>("/libraries") ?? []);
  const path = (offset: number) => browsePath(kind, q(), sort(), offset, pageSize, library(), filter());

  const [page, setPage] = createSignal<BrowsePage | undefined>(cachedQuery<BrowsePage>(path(0)));
  const [error, setError] = createSignal<ApiError>();
  const [more, setMore] = createSignal<BrowseItem[]>([]);
  const [moreError, setMoreError] = createSignal<ApiError>();
  const [loadingMore, setLoadingMore] = createSignal(false);
  const [loadingFirst, setLoadingFirst] = createSignal(false);
  const [editing, setEditing] = createSignal<BrowseItem>();
  const [notice, setNotice] = createSignal<string>();
  const [reload, setReload] = createSignal(0);
  let generation = 0;

  let debounce: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(debounce));
  function onSearch(value: string) {
    setText(value);
    clearTimeout(debounce);
    debounce = setTimeout(() => setParams({ q: value.trim() || undefined }, { replace: true }), searchDebounceMs);
  }

  const [librariesKnown, setLibrariesKnown] = createSignal(cachedQuery<Library[]>("/libraries") !== undefined);
  void fetchQuery<Library[]>("/libraries").then(
    (l) => {
      setLibraries(l);
      setLibrariesKnown(true);
    },
    () => {},
  );
  const ofKind = () => libraries().filter((l) => l.kind === (kind === "movie" ? "movies" : "series"));

  // (Re)loads the first page; the older answer of a superseded list is dropped.
  createEffect(
    on([q, sort, library, filter, reload], () => {
      const mine = ++generation;
      setMore([]);
      setMoreError(undefined);
      setLoadingMore(false);
      setError(undefined);
      setLoadingFirst(true);
      fetchQuery<BrowsePage>(path(0)).then(
        (p) => {
          if (mine !== generation) return;
          setPage(p);
          setLoadingFirst(false);
        },
        (e: unknown) => {
          if (mine !== generation) return;
          setLoadingFirst(false);
          setPage(undefined);
          setError(toApiError(e));
        },
      );
    }),
  );

  const items = () => [...(page()?.items ?? []), ...more()];
  const hasMore = () => page() !== undefined && items().length < page()!.total;

  async function loadMore() {
    if (loadingMore() || loadingFirst() || !hasMore()) return;
    const mine = generation;
    setLoadingMore(true);
    setMoreError(undefined);
    try {
      const next = await fetchQuery<BrowsePage>(path(items().length));
      if (mine !== generation) return;
      setMore((m) => [...m, ...next.items]);
    } catch (e) {
      if (mine === generation) setMoreError(toApiError(e));
    } finally {
      if (mine === generation) setLoadingMore(false);
    }
  }

  const canObserve = typeof IntersectionObserver !== "undefined";
  const [sentinel, setSentinel] = createSignal<HTMLElement>();
  // The observer only reports changes, so a sentinel that is still within reach
  // after a page arrived would never fire again: a fresh observer (which reports
  // the current state on observe) is made whenever the items or the loading state
  // change.
  createEffect(() => {
    const el = sentinel();
    page();
    items().length;
    loadingMore();
    loadingFirst();
    if (!el || !canObserve) return;
    const io = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting) && moreError() === undefined) void loadMore();
      },
      { rootMargin: "600px" },
    );
    io.observe(el);
    onCleanup(() => io.disconnect());
  });

  const scan = createScanAction(libraries, setNotice);
  const titleScan = createTitleScanAction(setNotice, (item, r) => {
    if (r.gone) setReload((n) => n + 1);
    else void refreshItem(item.id);
  });

  // Re-reads an edited item and patches it into the loaded pages, keeping the list and its scroll.
  // A movie that became a version of another one (survivor) leaves the list; the survivor is re-read.
  async function refreshItem(edited: number, survivor = edited) {
    const id = survivor;
    if (survivor !== edited) {
      const keep = (b: BrowseItem) => b.id !== edited;
      setPage((p) => p && { ...p, items: p.items.filter(keep), total: Math.max(0, p.total - 1) });
      setMore((m) => m.filter(keep));
    }
    // The chips' counts may have changed (recognized, rated); a failure keeps the old ones.
    void api<BrowsePage>("GET", browsePath(kind, q(), sort(), 0, 1, library(), filter())).then(
      (fresh) => setPage((p) => p && { ...p, counts: fresh.counts }),
      () => {},
    );
    try {
      const d = await api<TitleDetail>("GET", `/items/${id}`);
      const patch = (b: BrowseItem): BrowseItem => {
        if (b.id !== id) return b;
        const { suggestedQuery: _q, suggestedYear: _y, ...rest } = b;
        return {
          ...rest,
          title: d.title,
          year: d.year,
          path: d.path,
          tmdbId: d.tmdbId,
          rating: d.rating,
          ratingSource: d.ratingSource,
          status: d.status,
          poster: d.poster,
          ...(d.suggestedQuery !== undefined ? { suggestedQuery: d.suggestedQuery, suggestedYear: d.suggestedYear ?? null } : {}),
        };
      };
      setPage((p) => p && { ...p, items: p.items.map(patch) });
      setMore((m) => m.map(patch));
    } catch {
      setReload((n) => n + 1);
    }
  }

  const sortOptions = () => [
    { value: "recent", label: t("media.sort.recent") },
    { value: "title", label: t("media.sort.title") },
    { value: "year", label: t("media.sort.year") },
  ];
  // Equal options keep their elements, so a refreshed library list doesn't replace the <option>s under the user.
  const libraryOptions = createMemo(
    () => [{ value: "", label: t("media.library") }, ...ofKind().map((l) => ({ value: String(l.id), label: libraryNamer(libraries())(l.id) }))],
    undefined,
    { equals: (a, b) => JSON.stringify(a) === JSON.stringify(b) },
  );

  return (
    <AppPage nav={nav}>
      <header class="media-header">
        <div class="media-header-text">
          <h1>{t(`nav.${nav}`)}</h1>
          <Show when={page() && librariesKnown()}>
            <p class="media-count">
              {t(kind === "movie" ? "media.countMovies" : "media.countSeries", { count: page()!.counts.kindTotal })} ·{" "}
              {t("media.libraryCount", { count: ofKind().length })}
            </p>
          </Show>
        </div>
        <div class="media-views" role="group" aria-label={t("media.view")}>
          <For each={["list", "grid"] as const}>
            {(v) => (
              <button type="button" class="media-view" aria-pressed={view() === v} onClick={() => chooseView(v)}>
                <Icon name={v} size={16} />
                {t(`media.view.${v}`)}
              </button>
            )}
          </For>
        </div>
      </header>
      <div class="media-toolbar">
        <label class="media-search">
          <Icon name="search" size={18} />
          <span class="sr-only">{t(kind === "movie" ? "media.searchMovies" : "media.searchSeries")}</span>
          <input type="search" autocomplete="off" placeholder={t(kind === "movie" ? "media.searchMovies" : "media.searchSeries")} value={text()} onInput={(e) => onSearch(e.currentTarget.value)} />
        </label>
        <label class="media-select">
          {t("media.sort")}
          <select autocomplete="off" onChange={(e) => setParams({ sort: e.currentTarget.value === "recent" ? undefined : e.currentTarget.value }, { replace: true })}>
            <For each={sortOptions()}>{(o) => <option value={o.value} selected={o.value === sort()}>{o.label}</option>}</For>
          </select>
        </label>
        <Show when={ofKind().length > 1}>
          <label class="media-select">
            {t("media.library")}
            <select autocomplete="off" onChange={(e) => setParams({ library: e.currentTarget.value === "" ? undefined : e.currentTarget.value }, { replace: true })}>
              <For each={libraryOptions()}>{(o) => <option value={o.value} selected={o.value === (library() === undefined ? "" : String(library()))}>{o.label}</option>}</For>
            </select>
          </label>
        </Show>
      </div>
      <Show when={page()}>
        {(p) => (
          <div class="media-chips" role="group" aria-label={t("media.filter")}>
            <For each={filters(p())}>
              {(f) => (
                <button type="button" class="media-chip" aria-pressed={filter() === f} onClick={() => setParams({ filter: f === "all" ? undefined : f }, { replace: true })}>
                  {f === "nosubs" ? t("media.filter.nosubs", { lang: languageShort(p().subtitleLanguages![0]) }) : t(`media.filter.${f}`)}{" "}
                  <span class={f === "unrecognized" && count(p(), f) > 0 ? "media-chip-count media-chip-alert" : "media-chip-count"}>{count(p(), f)}</span>
                </button>
              )}
            </For>
          </div>
        )}
      </Show>
      <Show when={notice()}>{(n) => <p class="media-notice" role="status">{n()}</p>}</Show>
      <ErrorText>{scan.error() ? errorText(scan.error()!) : titleScan.error() ? errorText(titleScan.error()!) : undefined}</ErrorText>
      <LoadError error={error()} onRetry={() => setReload((n) => n + 1)} />
      <Show when={error() === undefined}>
        <Show when={page()} fallback={<PageLoading />}>
          <Show
            when={items().length > 0}
            fallback={
              <p class="media-empty">
                {q() !== ""
                  ? t("media.noResults", { q: q() })
                  : library() !== undefined || filter() !== "all"
                    ? t("media.noMatches")
                    : kind === "movie"
                      ? t("media.emptyMovies")
                      : t("media.emptySeries")}
              </p>
            }
          >
            <Dynamic
              component={view() === "grid" ? MediaPosters : MediaTable}
              kind={kind}
              items={items()}
              languages={page()?.subtitleLanguages ?? []}
              busy={loadingFirst()}
              onEdit={setEditing}
              onScanTitle={(item: BrowseItem) => void titleScan.run(item)}
              onScan={(item: BrowseItem) => void scan.run(item)}
            />
          </Show>
          <Show when={loadingFirst()}>
            <Spinner label />
          </Show>
          <Show when={items().length > 0}>
            <p class="media-shown">{t("media.shown", { shown: items().length, total: page()!.total })}</p>
          </Show>
          <Show when={moreError() !== undefined}>
            <LoadError error={moreError()} onRetry={() => void loadMore()} />
          </Show>
          <Show when={hasMore() && moreError() === undefined}>
            <div class="media-more" ref={setSentinel}>
              <Show when={loadingMore()} fallback={!canObserve && <Button onClick={() => void loadMore()}>{t("media.loadMore")}</Button>}>
                <Spinner label />
              </Show>
            </div>
          </Show>
        </Show>
      </Show>
      <Show when={editing()} keyed>
        {(item) => <EditTitleDialog item={item} onClose={() => setEditing(undefined)} onChanged={(id) => void refreshItem(item.id, id)} />}
      </Show>
    </AppPage>
  );
}
