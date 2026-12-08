import { createSignal, For, Show, type JSX } from "solid-js";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { createLoad } from "./load";
import { LoadError } from "./LoadError";
import { PosterCard } from "./PosterCard";
import { SkeletonGrid } from "../ui/Skeletons";

type Kind = "all" | "movie" | "series";

export default function Favorites(): JSX.Element {
  const session = useSession();
  const load = createLoad(() => session.tv.favorites());
  const [kind, setKind] = createSignal<Kind>("all");
  const shown = () => (load.data()?.items ?? []).filter((i) => kind() === "all" || i.kind === kind());
  const tabs: [Kind, string][] = [
    ["all", "favorites.all"],
    ["movie", "favorites.movies"],
    ["series", "favorites.series"],
  ];
  return (
    <div class="browse">
      <div class="browse-head">
        <h1>{t("favorites.title")}</h1>
        <div class="chips" role="group" aria-label={t("favorites.title")}>
          <For each={tabs}>
            {([k, key]) => (
              <button type="button" class="chip" aria-pressed={kind() === k} onClick={() => setKind(k)}>
                {t(key)}
              </button>
            )}
          </For>
        </div>
      </div>
      <Show when={load.error() === undefined} fallback={<LoadError error={load.error()} retry={load.retry} />}>
        <Show when={load.data()} fallback={<SkeletonGrid />}>
          <Show
            when={shown().length > 0}
            fallback={
              <div class="empty">
                <Show
                  when={kind() === "all"}
                  fallback={<p>{t(kind() === "movie" ? "favorites.emptyKind.movie" : "favorites.emptyKind.series")}</p>}
                >
                  <p class="empty-title">{t("favorites.empty")}</p>
                  <p>{t("favorites.emptyHint")}</p>
                </Show>
              </div>
            }
          >
            <ul class="grid">
              <For each={shown()}>
                {(it) => (
                  <li>
                    <PosterCard item={it} />
                  </li>
                )}
              </For>
            </ul>
          </Show>
        </Show>
      </Show>
    </div>
  );
}
