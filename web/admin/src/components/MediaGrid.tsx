// The Movies and Series pages: a grid of posters, 60 at a time (GET /items?kind=…),
// with a debounced search, a sort, a library filter when the kind has more than
// one library, and a ⋯ menu per tile (Edit title, Scan library). More pages load
// when a sentinel below the grid scrolls into view; without IntersectionObserver
// the "Load more" button does it. A change of search, sort or library starts over
// and an answer for an older list (generation) is dropped.
import { A } from "@solidjs/router";
import { createEffect, createMemo, createSignal, For, on, onCleanup, Show } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { BrowseItem, BrowsePage, ItemKind, Library } from "../api/types";
import EditTitleDialog from "../dialogs/EditTitleDialog";
import { libraryNamer } from "../events";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { cachedQuery, fetchQuery, registerPrefetch } from "../queries";
import AppPage from "../pages/AppPage";
import type { NavKey } from "./Nav";
import ErrorText from "./ErrorText";
import Field from "./Field";
import LoadError from "./LoadError";
import MenuButton, { type MenuItem } from "./MenuButton";
import PageLoading from "./PageLoading";
import Select from "./Select";
import Spinner from "./Spinner";
import Button from "./Button";

export type Sort = "recent" | "title" | "year";

export const pageSize = 60;
/** Typing pause before the search runs. */
export const searchDebounceMs = 300;

/** The GET path of one page of titles; `q` and `library` only when set. */
export function browsePath(kind: ItemKind, q: string, sort: Sort, offset: number, limit: number, library?: number): string {
  let path = `/items?kind=${kind}&sort=${sort}&offset=${offset}&limit=${limit}`;
  if (library !== undefined) path += `&library=${library}`;
  if (q !== "") path += `&q=${encodeURIComponent(q)}`;
  return path;
}

registerPrefetch("/movies", ["/libraries", browsePath("movie", "", "recent", 0, pageSize)]);
registerPrefetch("/series", ["/libraries", browsePath("series", "", "recent", 0, pageSize)]);

/** The options menu of a title: the actions a grid tile and the detail page share. */
export function titleMenuItems(actions: { onEdit: () => void; onScan: () => void }): MenuItem[] {
  return [
    { label: t("media.editTitle"), onSelect: actions.onEdit },
    { label: t("media.scanLibrary"), onSelect: actions.onScan },
  ];
}

export interface MediaGridProps {
  kind: ItemKind;
}

export default function MediaGrid(props: MediaGridProps) {
  const kind = props.kind;
  const nav: NavKey = kind === "movie" ? "movies" : "series";
  const [text, setText] = createSignal("");
  const [q, setQ] = createSignal("");
  const [sort, setSort] = createSignal<Sort>("recent");
  const [library, setLibrary] = createSignal<number>();
  const [libraries, setLibraries] = createSignal<Library[]>(cachedQuery<Library[]>("/libraries") ?? []);
  const path = (offset: number) => browsePath(kind, q(), sort(), offset, pageSize, library());

  const [page, setPage] = createSignal<BrowsePage | undefined>(cachedQuery<BrowsePage>(browsePath(kind, "", "recent", 0, pageSize)));
  const [error, setError] = createSignal<ApiError>();
  const [more, setMore] = createSignal<BrowseItem[]>([]);
  const [moreError, setMoreError] = createSignal<ApiError>();
  const [loadingMore, setLoadingMore] = createSignal(false);
  const [editing, setEditing] = createSignal<BrowseItem>();
  const [notice, setNotice] = createSignal<string>();
  const [reload, setReload] = createSignal(0);
  let generation = 0;

  let debounce: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(debounce));
  function onSearch(value: string) {
    setText(value);
    clearTimeout(debounce);
    debounce = setTimeout(() => setQ(value.trim()), searchDebounceMs);
  }

  void fetchQuery<Library[]>("/libraries").then(setLibraries, () => {});
  const ofKind = () => libraries().filter((l) => l.kind === (kind === "movie" ? "movies" : "series"));

  // (Re)loads the first page; the older answer of a superseded list is dropped.
  createEffect(
    on([q, sort, library, reload], () => {
      const mine = ++generation;
      setMore([]);
      setMoreError(undefined);
      setLoadingMore(false);
      setError(undefined);
      fetchQuery<BrowsePage>(path(0)).then(
        (p) => mine === generation && setPage(p),
        (e: unknown) => {
          if (mine !== generation) return;
          setPage(undefined);
          setError(toApiError(e));
        },
      );
    }),
  );

  const items = () => [...(page()?.items ?? []), ...more()];
  const hasMore = () => page() !== undefined && items().length < page()!.total;

  async function loadMore() {
    if (loadingMore() || !hasMore()) return;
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
  createEffect(() => {
    const el = sentinel();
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

  const scan = createAction(async (item: BrowseItem) => {
    try {
      await api("POST", `/libraries/${item.libraryId}/scan`);
    } catch (e) {
      // Already scanning is as good as started.
      if (!(e instanceof ApiError && e.code === "library_scanning")) throw e;
    }
    setNotice(t("media.scanStarted", { library: libraryNamer(libraries())(item.libraryId) }));
  });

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
      <header class="page-header">
        <h1>{t(`nav.${nav}`)}</h1>
      </header>
      <div class="media-controls">
        <Field
          class="media-search"
          type="search"
          label={t("media.search")}
          value={text()}
          onInput={(e) => onSearch(e.currentTarget.value)}
        />
        <Select label={t("media.sort")} options={sortOptions()} value={sort()} onChange={(v) => setSort(v as Sort)} />
        <Show when={ofKind().length > 1}>
          <Select
            label={t("media.library")}
            options={libraryOptions()}
            value={library() === undefined ? "" : String(library())}
            onChange={(v) => setLibrary(v === "" ? undefined : Number(v))}
          />
        </Show>
      </div>
      <Show when={notice()}>{(n) => <p class="media-notice" role="status">{n()}</p>}</Show>
      <ErrorText>{scan.error() ? errorText(scan.error()!) : undefined}</ErrorText>
      <LoadError error={error()} onRetry={() => setReload((n) => n + 1)} />
      <Show when={error() === undefined}>
        <Show when={page()} fallback={<PageLoading />}>
          <Show
            when={items().length > 0}
            fallback={
              <p class="media-empty">
                {q() !== "" ? t("media.noResults", { q: q() }) : kind === "movie" ? t("media.emptyMovies") : t("media.emptySeries")}
              </p>
            }
          >
            <ul class="poster-grid">
              <For each={items()}>
                {(item) => (
                  <li class="poster-tile">
                    <A class="poster" href={`/titles/${item.id}`}>
                      <span class="poster-image">
                        <Show when={item.poster} fallback={<span class="poster-fallback">{item.title}</span>}>
                          <img src={`${item.poster}?w=300`} alt="" loading="lazy" decoding="async" />
                        </Show>
                      </span>
                      <span class="poster-text">
                        <span class="poster-title">{item.title}</span>
                        <Show when={item.year}>
                          <span class="poster-caption">{item.year}</span>
                        </Show>
                        <Show when={kind === "series"}>
                          <span class="poster-caption">{t("media.episodes", { count: item.episodeCount, n: item.episodeCount })}</span>
                        </Show>
                      </span>
                    </A>
                    <Show when={item.status === "unrecognized"}>
                      <span class="poster-badge">{t("media.unrecognized")}</span>
                    </Show>
                    <MenuButton
                      class="poster-menu"
                      label={t("media.options", { title: item.title })}
                      icon="more"
                      ariaLabel={t("media.options", { title: item.title })}
                      items={titleMenuItems({ onEdit: () => setEditing(item), onScan: () => void scan.run(item) })}
                    />
                  </li>
                )}
              </For>
            </ul>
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
        {(item) => <EditTitleDialog item={item} onClose={() => setEditing(undefined)} onChanged={() => setReload((n) => n + 1)} />}
      </Show>
    </AppPage>
  );
}
