import { A } from "@solidjs/router";
import { Show, type JSX } from "solid-js";
import { displayTitle } from "@yomiwatch/sdk/api/items";
import { imageUrl } from "@yomiwatch/sdk/api/images";
import type { Item } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";

/** "Film · 2026": the kind and the year, under the poster. */
export function posterCaption(item: Item): string {
  const kind = item.kind === "series" ? t("home.series") : t("home.movie");
  return item.year ? `${kind} · ${item.year}` : kind;
}

/**
 * A poster (2:3) with the title and the kind and year under it; links to the title's page. No logo
 * over the poster: most posters have the title printed on them already. The poster's alt is empty
 * because the title is text right under it; the card's name is the title and the caption.
 */
export function PosterCard(props: { item: Item }): JSX.Element {
  const session = useSession();
  const src = () => imageUrl(session.tv, props.item.images.poster, 300);
  return (
    <A class="poster" href={`/title/${props.item.id}`}>
      <span class="poster-image">
        <Show when={src()} fallback={<span class="poster-fallback">{displayTitle(props.item)}</span>}>
          {(s) => <img src={s()} alt="" loading="lazy" decoding="async" />}
        </Show>
      </span>
      <span class="poster-text">
        <Show when={src()}>
          <span class="poster-title">{displayTitle(props.item)}</span>
        </Show>
        <span class="poster-caption">{posterCaption(props.item)}</span>
      </span>
    </A>
  );
}
