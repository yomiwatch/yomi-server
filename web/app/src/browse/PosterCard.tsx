import { A } from "@solidjs/router";
import { Show, type JSX } from "solid-js";
import { displayTitle } from "@core/api/items";
import { imageUrl } from "@core/api/images";
import type { Item } from "@core/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";

/** "Film · 2026": the kind and the year, under the poster. */
export function posterCaption(item: Item): string {
  const kind = item.kind === "series" ? t("home.series") : t("home.movie");
  return item.year ? `${kind} · ${item.year}` : kind;
}

/**
 * A poster (2:3) with the title's logo over a shade, and the kind and year under it; links to the
 * title's page. Its name comes from its content: the poster's alt (or the fallback title) and the caption.
 */
export function PosterCard(props: { item: Item }): JSX.Element {
  const session = useSession();
  const src = () => imageUrl(session.tv, props.item.images.poster, 300);
  const logo = () => imageUrl(session.tv, props.item.images.logo, 300);
  return (
    <A class="poster" href={`/title/${props.item.id}`}>
      <span class="poster-image" classList={{ "has-logo": !!(src() && logo()) }}>
        <Show when={src()} fallback={<span class="poster-fallback">{displayTitle(props.item)}</span>}>
          {(s) => <img src={s()} alt={displayTitle(props.item)} loading="lazy" decoding="async" />}
        </Show>
        <Show when={src() && logo()}>
          <img class="poster-logo" src={logo()!} alt="" loading="lazy" decoding="async" />
        </Show>
      </span>
      <span class="poster-caption">{posterCaption(props.item)}</span>
    </A>
  );
}
