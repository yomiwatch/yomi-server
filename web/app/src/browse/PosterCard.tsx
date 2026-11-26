import { A } from "@solidjs/router";
import { Show, type JSX } from "solid-js";
import { displayTitle } from "@core/api/items";
import { imageUrl } from "@core/api/images";
import type { Item } from "@core/api/types";
import { useSession } from "../state/session";

/** A poster (300 px wide) linking to the title's page. */
export function PosterCard(props: { item: Item }): JSX.Element {
  const session = useSession();
  const src = () => imageUrl(session.tv, props.item.images.poster, 300);
  return (
    <A class="poster" href={`/titel/${props.item.id}`} aria-label={displayTitle(props.item)}>
      <Show when={src()} fallback={<span class="poster-fallback">{displayTitle(props.item)}</span>}>
        {(s) => <img src={s()} alt="" loading="lazy" decoding="async" />}
      </Show>
    </A>
  );
}
