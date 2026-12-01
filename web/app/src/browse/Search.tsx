// Search: the term lives in the URL (?q=) so the desktop search field and this
// page's own field (mobile) stay in step. A pause of 250 ms, then one request;
// a newer term aborts the older request.
import { useSearchParams } from "@solidjs/router";
import { createEffect, createSignal, For, on, onCleanup, Show, type JSX } from "solid-js";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { PageLoading } from "../ui/PageLoading";
import { createLoad } from "./load";
import { LoadError } from "./LoadError";
import { PosterCard } from "./PosterCard";

export const SEARCH_DEBOUNCE_MS = 250;

export default function Search(): JSX.Element {
  const session = useSession();
  const [params, setParams] = useSearchParams();
  const raw = () => (typeof params.q === "string" ? params.q : "");
  const term = () => raw().trim();

  const [settled, setSettled] = createSignal(term());
  createEffect(
    on(
      term,
      (v) => {
        const timer = setTimeout(() => setSettled(v), SEARCH_DEBOUNCE_MS);
        onCleanup(() => clearTimeout(timer));
      },
      { defer: true },
    ),
  );

  const load = createLoad((signal) => {
    const q = settled();
    return q === "" ? Promise.resolve({ items: [] }) : session.tv.search(q, signal);
  });

  return (
    <div class="browse">
      <h1 class="sr-only">{t("nav.search")}</h1>
      <input
        class="input search-input only-mobile-block"
        type="search"
        aria-label={t("shell.search")}
        placeholder={t("search.placeholder")}
        autocomplete="off"
        value={raw()}
        onInput={(e) => setParams({ q: e.currentTarget.value || undefined }, { replace: true })}
      />
      <Show when={term() !== ""} fallback={<p class="empty">{t("search.prompt")}</p>}>
        <Show when={load.error() === undefined} fallback={<LoadError error={load.error()} retry={load.retry} />}>
          <Show when={load.data() && settled() === term()} fallback={<PageLoading />}>
            <p class="search-count" role="status">
              {load.data()!.items.length === 0
                ? t("search.none", { q: term() })
                : t("search.results", { count: load.data()!.items.length })}
            </p>
            <Show when={load.data()!.items.length === 0}>
              <p class="empty">{t("search.noneHint")}</p>
            </Show>
            <ul class="grid">
              <For each={load.data()!.items}>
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
