import { A } from "@solidjs/router";
import { createSignal, Show, type JSX } from "solid-js";
import { displayTitle } from "@yomiwatch/sdk/api/items";
import { imageUrl } from "@yomiwatch/sdk/api/images";
import type { Item } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Meta } from "../ui/Meta";
import { CardMenu } from "./CardMenu";
import { isWatched } from "./watched";

/** The kind and the year under the poster ("Movie", "2026"); the year is left out when unknown. */
export function posterCaption(item: Item): string[] {
  return [item.kind === "series" ? t("home.series") : t("home.movie"), item.year ? String(item.year) : ""];
}

/**
 * A poster's src and srcset: 248 wide (as on the TV), 500 for high-density screens. `sizes` is
 * the card's widest: up to ~250px in the grid, ~45vw on a phone (2 or 3 columns).
 */
export function posterImage(tv: Parameters<typeof imageUrl>[0], path: string): { src: string; srcset: string } | null {
  const small = imageUrl(tv, path, 248);
  const large = imageUrl(tv, path, 500);
  return small && large ? { src: small, srcset: `${small} 248w, ${large} 500w` } : null;
}
export const POSTER_SIZES = "(max-width: 767px) 45vw, 248px";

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
 * A watched title has a round check at the top right; the "⋯" menu at the top left marks it
 * (un)watched.
 */
export function PosterCard(props: { item: Item }): JSX.Element {
  const session = useSession();
  const src = () => posterImage(session.tv, props.item.images.poster);
  // Set after a change here: the page reloads its list, but a card on a later grid page keeps its item.
  const [changed, setChanged] = createSignal<boolean>();
  const watched = () => changed() ?? isWatched(props.item);
  const [menuOpen, setMenuOpen] = createSignal(false);
  return (
    <div class="tile" classList={{ "tile-menu-open": menuOpen() }}>
      <A class="poster" href={`/title/${props.item.id}`}>
        <span class="poster-image">
          <Show when={src()} fallback={<span class="poster-fallback">{displayTitle(props.item)}</span>}>
            {(s) => <img src={s().src} srcset={s().srcset} sizes={POSTER_SIZES} alt="" loading="lazy" decoding="async" />}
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
          <Meta class="poster-caption" parts={posterCaption(props.item)} />
          <Show when={watched()}>
            <span class="sr-only">, {t("detail.watched")}</span>
          </Show>
        </span>
      </A>
      <CardMenu item={props.item} title={displayTitle(props.item)} watched={watched()} onChanged={setChanged} onOpenChange={setMenuOpen} />
    </div>
  );
}
