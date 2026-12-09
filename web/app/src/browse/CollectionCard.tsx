import { A } from "@solidjs/router";
import { Show, type JSX } from "solid-js";
import { imageUrl } from "@yomiwatch/sdk/api/images";
import type { CollectionCard as Card } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";

/**
 * A collection on the home screen: its poster, its name and "{n} films" under it; opens the
 * collection's page. Laid out like a poster card, without the "⋯" menu (nothing to mark).
 */
export function CollectionCard(props: { collection: Card }): JSX.Element {
  const session = useSession();
  const src = () => imageUrl(session.tv, props.collection.images.poster, 300);
  return (
    <div class="tile">
      <A class="poster" href={`/collection/${props.collection.id}`}>
        <span class="poster-image">
          <Show when={src()} fallback={<span class="poster-fallback">{props.collection.name}</span>}>
            {(s) => <img src={s()} alt="" loading="lazy" decoding="async" />}
          </Show>
        </span>
        <span class="poster-text">
          <Show when={src()}>
            <span class="poster-title">{props.collection.name}</span>
          </Show>
          <span class="poster-caption">{t("home.collectionCount", { count: props.collection.count })}</span>
        </span>
      </A>
    </div>
  );
}
