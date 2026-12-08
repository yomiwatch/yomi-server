// The grid view of the media page: a poster per title with its name, year and
// quality underneath and the ⋯ menu at the right.
import { A } from "@solidjs/router";
import { For, Show } from "solid-js";
import { t } from "../i18n";
import { qualityLabels } from "../mediaFormat";
import Icon from "./Icon";
import type { MediaViewProps } from "./mediaView";
import { fileName, titleMenuItems } from "./mediaView";
import MenuButton from "./MenuButton";

/** "2021 · 4K · HDR10"; a series adds its episode count. */
function subText(item: MediaViewProps["items"][number], kind: MediaViewProps["kind"]): string {
  const parts: string[] = [];
  if (item.year) parts.push(String(item.year));
  parts.push(...qualityLabels(item.quality));
  if (kind === "series") parts.push(t("media.episodes", { count: item.episodeCount, n: item.episodeCount }));
  return parts.join(" · ");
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
                <span class="media-poster-sub">{item.status === "unrecognized" ? t("media.unrecognized") : subText(item, props.kind)}</span>
              </span>
            </A>
            <MenuButton
              class="media-poster-menu"
              label={t("media.options", { title: item.title })}
              icon="more"
              ariaLabel={t("media.options", { title: item.title })}
              items={titleMenuItems({ onEdit: () => props.onEdit(item), onScanTitle: () => props.onScanTitle(item), onScan: () => props.onScan(item) })}
            />
          </li>
        )}
      </For>
    </ul>
  );
}
