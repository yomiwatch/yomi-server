// Films and Series: a grid of posters, a page of 60 at a time.
import { createEffect, createSignal, For, on, onCleanup, Show, type JSX } from "solid-js";
import type { Item, ListQuery } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { createLoad } from "./load";
import { LoadError } from "./LoadError";
import { PosterCard } from "./PosterCard";
import { watchedVersion } from "./watched";
import { SkeletonGrid, SkeletonPoster } from "../ui/Skeletons";

const PAGE = 60;

export default function Grid(props: { kind: "movie" | "series" }): JSX.Element {
  const session = useSession();
  const [sort, setSort] = createSignal<ListQuery["sort"]>("recent");
  const [filter, setFilter] = createSignal<ListQuery["filter"]>("all");
  const query = (offset: number): ListQuery => ({ kind: props.kind, filter: filter(), sort: sort(), offset, limit: PAGE });

  const first = createLoad(() => session.tv.items(query(0)));

  // Pages after the first. A change of sort or filter starts over. So does
  // marking something (un)watched under the Unwatched filter: the first page
  // reloads (load.ts) and later pages have shifted. Under All they stay, with
  // the scroll; their cards show their own change. An answer for an older
  // list (generation) is dropped.
  const [more, setMore] = createSignal<Item[]>([]);
  const [moreError, setMoreError] = createSignal<unknown>();
  const [loadingMore, setLoadingMore] = createSignal(false);
  let generation = 0;
  function startOver() {
    generation++;
    setMore([]);
    setMoreError(undefined);
    setLoadingMore(false);
  }
  createEffect(on([sort, filter], startOver));
  createEffect(
    on(
      watchedVersion,
      () => {
        if (filter() === "unwatched") startOver();
      },
      { defer: true },
    ),
  );

  const items = () => [...(first.data()?.items ?? []), ...more()];
  const hasMore = () => first.data() !== undefined && items().length < first.data()!.total;

  async function loadMore() {
    if (loadingMore() || !hasMore()) return;
    const mine = generation;
    setLoadingMore(true);
    setMoreError(undefined);
    try {
      const page = await session.tv.items(query(items().length));
      if (mine !== generation) return;
      setMore((m) => [...m, ...page.items]);
    } catch (e) {
      if (mine !== generation || session.handleAuthError(e)) return;
      setMoreError(e);
    } finally {
      if (mine === generation) setLoadingMore(false);
    }
  }

  // Load the next page when the sentinel scrolls into view. Without
  // IntersectionObserver the "Load more" button does it.
  const canObserve = typeof IntersectionObserver !== "undefined";
  const [sentinel, setSentinel] = createSignal<HTMLElement>();
  createEffect(() => {
    const el = sentinel();
    if (!el || !canObserve) return;
    const io = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting) && moreError() === undefined) void loadMore();
    }, { rootMargin: "600px" });
    io.observe(el);
    onCleanup(() => io.disconnect());
  });

  const emptyText = () =>
    filter() === "unwatched" ? t("browse.emptyUnwatched") : props.kind === "movie" ? t("browse.emptyMovies") : t("browse.emptySeries");

  return (
    <div class="browse">
      <div class="browse-head">
        <h1>{props.kind === "movie" ? t("browse.movies") : t("browse.series")}</h1>
        <div class="browse-controls">
          <label class="select">
            <span class="sr-only">{t("browse.filter")}</span>
            <select value={filter()} onChange={(e) => setFilter(e.currentTarget.value as ListQuery["filter"])}>
              <option value="all">{t("browse.filterAll")}</option>
              <option value="unwatched">{t("browse.filterUnwatched")}</option>
            </select>
          </label>
          <label class="select">
            <span class="sr-only">{t("browse.sort")}</span>
            <select value={sort()} onChange={(e) => setSort(e.currentTarget.value as ListQuery["sort"])}>
              <option value="recent">{t("browse.sortRecent")}</option>
              <option value="title">{t("browse.sortTitle")}</option>
            </select>
          </label>
        </div>
      </div>
      <Show when={first.error() === undefined} fallback={<LoadError error={first.error()} retry={first.retry} />}>
        <Show when={first.data()} fallback={<SkeletonGrid />}>
          <Show when={items().length > 0} fallback={<p class="empty">{emptyText()}</p>}>
            <ul class="grid">
              <For each={items()}>
                {(it) => (
                  <li>
                    <PosterCard item={it} />
                  </li>
                )}
              </For>
              {/* The next page on its way: placeholder posters where it will appear. */}
              <Show when={loadingMore()}>
                <For each={[0, 1, 2, 3, 4, 5]}>
                  {() => (
                    <li class="skel-set" aria-hidden="true">
                      <SkeletonPoster />
                    </li>
                  )}
                </For>
              </Show>
            </ul>
          </Show>
          <Show when={moreError() !== undefined}>
            <LoadError error={moreError()} retry={() => void loadMore()} />
          </Show>
          <Show when={hasMore() && moreError() === undefined}>
            <div class="more" ref={setSentinel}>
              <Show when={loadingMore()} fallback={!canObserve && <Button variant="outline" onClick={() => void loadMore()}>{t("browse.loadMore")}</Button>}>
                <span class="sr-only" role="status">
                  {t("app.loading")}
                </span>
              </Show>
            </div>
          </Show>
        </Show>
      </Show>
    </div>
  );
}
