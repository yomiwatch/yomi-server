// The grid view of the media page: a poster per title with its name, year and
// quality underneath and the ⋯ menu at the right.
import { A } from "@solidjs/router";
import { For, Show } from "solid-js";
import { t } from "../i18n";
import { qualityLabels } from "../mediaFormat";
import Badge from "./Badge";
import Icon from "./Icon";
import type { MediaViewProps } from "./mediaView";
import { fileName, titleMenuItems } from "./mediaView";
import MenuButton from "./MenuButton";
import Meta, { type MetaPart } from "./Meta";

/** "2021" and the quality as badges ("4K", "HDR10"); a series has its episode count instead of the quality. */
function subParts(item: MediaViewProps["items"][number], kind: MediaViewProps["kind"]): MetaPart[] {
  return [
    item.year && String(item.year),
    kind === "series" && t("media.episodes", { count: item.episodeCount, n: item.episodeCount }),
    ...qualityLabels(item.quality).map((q) => <Badge>{q}</Badge>),
  ];
}

export default function MediaPosters(props: MediaViewProps) {
  return (
    <ul class="media-posters" aria-busy={props.busy}>
      <For each={props.items}>
        {(item) => (
          <li class="media-poster-tile">
            <A class="media-poster-link" href={`/titles/${item.id}`}>
              <span class="media-poster-frame">
                <Show
                  when={item.poster}
                  fallback={
                    <span class="media-poster-none">
                      <Icon name="film" size={32} strokeWidth={1.8} />
                      <span class="media-poster-file">{item.status === "unrecognized" ? fileName(item.path) : item.title}</span>
                    </span>
                  }
                >
                  <img src={`${item.poster}?w=300`} alt="" loading="lazy" decoding="async" />
                </Show>
                <Show when={item.status === "unrecognized"}>
                  <span class="media-poster-badge">{t("media.unrecognized")}</span>
                </Show>
              </span>
              <span class="media-poster-text">
                <span class="media-poster-title" title={item.title}>{item.title}</span>
                <Meta class="media-poster-sub" parts={item.status === "unrecognized" ? [t("media.unrecognized")] : subParts(item, props.kind)} />
              </span>
            </A>
            <MenuButton
              class="media-poster-menu"
              label={t("media.options", { title: item.title })}
              icon="more"
              ariaLabel={t("media.options", { title: item.title })}
              items={titleMenuItems({ onEdit: () => props.onEdit(item), onScanTitle: () => props.onScanTitle(item) })}
            />
          </li>
        )}
      </For>
    </ul>
  );
}
