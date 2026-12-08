import { A } from "@solidjs/router";
import { createSignal, Show, type JSX } from "solid-js";
import { displayTitle } from "@yomiwatch/sdk/api/items";
import { imageUrl } from "@yomiwatch/sdk/api/images";
import type { Item } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { CardMenu } from "./CardMenu";
import { isWatched } from "./watched";

/** "Film · 2026": the kind and the year, under the poster. */
export function posterCaption(item: Item): string {
  const kind = item.kind === "series" ? t("home.series") : t("home.movie");
  return item.year ? `${kind} · ${item.year}` : kind;
}

/** The check of a watched title or episode. */
export function CheckIcon(props: { size?: number }): JSX.Element {
  return (
    <svg width={props.size ?? 14} height={props.size ?? 14} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true">
      <path d="M5 12l5 5 9-10" />
    </svg>
  );
}

/**
 * A poster (2:3) with the title and the kind and year under it; links to the title's page. No logo
 * over the poster: most posters have the title printed on them already. The poster's alt is empty
 * because the title is text right under it; the card's name is the title and the caption.
 * A watched title is dimmed with a round check at the top right, as on the TV; with a mouse the
 * "⋯" menu takes that place on hover and marks it (un)watched.
 */
export function PosterCard(props: { item: Item }): JSX.Element {
  const session = useSession();
  const src = () => imageUrl(session.tv, props.item.images.poster, 300);
  // Set after a change here: the page reloads its list, but a card on a later grid page keeps its item.
  const [changed, setChanged] = createSignal<boolean>();
  const watched = () => changed() ?? isWatched(props.item);
  const [menuOpen, setMenuOpen] = createSignal(false);
  return (
    <div class="tile" classList={{ "tile-menu-open": menuOpen() }}>
      <A class="poster" href={`/title/${props.item.id}`}>
        <span class="poster-image" classList={{ "poster-image-watched": watched() }}>
          <Show when={src()} fallback={<span class="poster-fallback">{displayTitle(props.item)}</span>}>
            {(s) => <img src={s()} alt="" loading="lazy" decoding="async" />}
          </Show>
          <Show when={watched()}>
            <span class="poster-watched" aria-hidden="true">
              <CheckIcon size={20} />
            </span>
          </Show>
        </span>
        <span class="poster-text">
          <Show when={src()}>
            <span class="poster-title">{displayTitle(props.item)}</span>
          </Show>
          <span class="poster-caption">{posterCaption(props.item)}</span>
          <Show when={watched()}>
            <span class="sr-only">, {t("detail.watched")}</span>
          </Show>
        </span>
      </A>
      <CardMenu item={props.item} title={displayTitle(props.item)} watched={watched()} onChanged={setChanged} onOpenChange={setMenuOpen} />
    </div>
  );
}
