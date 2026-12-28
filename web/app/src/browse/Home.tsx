import { For, Show, type JSX } from "solid-js";
import type { Item } from "@yomiwatch/sdk/api/types";
import type { Home as HomeData } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Banner } from "./Banner";
import { CollectionCard } from "./CollectionCard";
import { createLoad } from "./load";
import { LoadError } from "./LoadError";
import { PosterCard } from "./PosterCard";
import { Row } from "./Row";
import { removeFromContinue } from "./watched";
import { WideCard } from "./WideCard";
import { SkeletonHome } from "../ui/Skeletons";

/** A row of poster cards, left out when it has none. */
function PosterRow(props: { title: string; items: Item[] }): JSX.Element {
  return (
    <Show when={props.items.length > 0}>
      <Row title={props.title}>
        <For each={props.items}>
          {(it) => (
            <li>
              <PosterCard item={it} />
            </li>
          )}
        </For>
      </Row>
    </Show>
  );
}

/**
 * A row of wide cards (continue watching, new episodes), left out when it has none. `removable`:
 * the cards' menus can remove a title from the row (Continue watching).
 */
function WideRow(props: { title: string; items: Item[]; fresh?: boolean; removable?: boolean }): JSX.Element {
  const session = useSession();
  return (
    <Show when={props.items.length > 0}>
      <Row title={props.title} wide>
        <For each={props.items}>
          {(it) => (
            <li>
              <WideCard
                item={it}
                fresh={props.fresh}
                onRemoveFromContinue={props.removable ? () => removeFromContinue(session.tv, it.id) : undefined}
              />
            </li>
          )}
        </For>
      </Row>
    </Show>
  );
}

/**
 * Start: the banner, then the rows in this order: continue watching, new episodes, collections,
 * favorites, discover, recently added; empty rows are left out. Rows an older server does not
 * send (or sends as null) count as empty.
 */
export default function Home(): JSX.Element {
  const session = useSession();
  const load = createLoad(() => session.tv.home());
  return (
    <Show
      when={load.error() === undefined}
      fallback={<LoadError error={load.error()} retry={load.retry} />}
    >
      <Show when={load.data()} fallback={<SkeletonHome />}>
        {(data) => {
          const home = (): Required<HomeData> => {
            const d = data();
            return {
              continueWatching: d.continueWatching ?? [],
              newEpisodes: d.newEpisodes ?? [],
              collections: d.collections ?? [],
              favorites: d.favorites ?? [],
              discover: d.discover ?? [],
              recentlyAdded: d.recentlyAdded ?? [],
            };
          };
          const anything = () => {
            const h = home();
            return [h.continueWatching, h.newEpisodes, h.collections, h.favorites, h.discover, h.recentlyAdded].some((r) => r.length > 0);
          };
          return (
            <Show when={anything()} fallback={<p class="empty">{t("home.empty")}</p>}>
              <Show when={home().continueWatching[0] ?? home().newEpisodes[0] ?? home().recentlyAdded[0]}>
                {(first) => <Banner item={first()} resuming={home().continueWatching.length > 0} />}
              </Show>
              <div class="rows">
                <WideRow title={t("home.continueWatching")} items={home().continueWatching} removable />
                <WideRow title={t("home.newEpisodes")} items={home().newEpisodes} fresh />
                <Show when={home().collections.length > 0}>
                  <Row title={t("home.collections")}>
                    <For each={home().collections}>
                      {(c) => (
                        <li>
                          <CollectionCard collection={c} />
                        </li>
                      )}
                    </For>
                  </Row>
                </Show>
                <PosterRow title={t("home.favorites")} items={home().favorites} />
                <PosterRow title={t("home.discover")} items={home().discover} />
                <PosterRow title={t("home.recentlyAdded")} items={home().recentlyAdded} />
              </div>
            </Show>
          );
        }}
      </Show>
    </Show>
  );
}
