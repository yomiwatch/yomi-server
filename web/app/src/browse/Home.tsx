import { For, Show, type JSX } from "solid-js";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { PageLoading } from "../ui/PageLoading";
import { Banner } from "./Banner";
import { createLoad } from "./load";
import { LoadError } from "./LoadError";
import { PosterCard } from "./PosterCard";
import { Row } from "./Row";
import { WideCard } from "./WideCard";

export default function Home(): JSX.Element {
  const session = useSession();
  const load = createLoad(() => session.tv.home());
  return (
    <Show
      when={load.error() === undefined}
      fallback={<LoadError error={load.error()} retry={load.retry} />}
    >
      <Show when={load.data()} fallback={<PageLoading />}>
        {(home) => (
          <Show
            when={home().continueWatching.length > 0 || home().recentlyAdded.length > 0}
            fallback={<p class="empty">{t("home.empty")}</p>}
          >
            <Show when={home().continueWatching[0] ?? home().recentlyAdded[0]}>
              {(first) => <Banner item={first()} resuming={home().continueWatching.length > 0} />}
            </Show>
            <div class="rows">
              <Show when={home().continueWatching.length > 0}>
                <Row title={t("home.continueWatching")} wide>
                  <For each={home().continueWatching}>
                    {(it) => (
                      <li>
                        <WideCard item={it} />
                      </li>
                    )}
                  </For>
                </Row>
              </Show>
              <Show when={home().recentlyAdded.length > 0}>
                <Row title={t("home.recentlyAdded")}>
                  <For each={home().recentlyAdded}>
                    {(it) => (
                      <li>
                        <PosterCard item={it} />
                      </li>
                    )}
                  </For>
                </Row>
              </Show>
            </div>
          </Show>
        )}
      </Show>
    </Show>
  );
}
