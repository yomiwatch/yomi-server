import { A } from "@solidjs/router";
import { Show, type JSX } from "solid-js";
import { backdropPath, displayTitle, minutesLeft, resumeAt } from "@core/api/items";
import { imageUrl } from "@core/api/images";
import type { Item } from "@core/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { playHref } from "./load";

/** A "continue watching" card: backdrop, logo, progress; opens the player where it stopped. */
export function WideCard(props: { item: Item }): JSX.Element {
  const session = useSession();
  const item = () => props.item;
  const backdrop = () => imageUrl(session.tv, backdropPath(item()), 960);
  const logo = () => imageUrl(session.tv, item().images.logo, 300);
  const min = () => (item().progress ? minutesLeft(item().progress!) : 0);
  const isEpisode = () => item().kind === "episode";
  const line1 = () => (isEpisode() ? item().title || t("detail.episodeN", { n: item().episode ?? "" }) : item().title);
  const line2 = () =>
    isEpisode()
      ? t("home.episodeLeft", { season: item().season ?? "", episode: item().episode ?? "", min: min() })
      : t("home.movieLeft", { min: min() });
  const label = () => (isEpisode() ? `${displayTitle(item())}, ${line1()}, ${line2()}` : `${line1()}, ${line2()}`);
  return (
    <A class="wide" href={playHref(item(), resumeAt(item().progress))} aria-label={label()}>
      <span class="wide-image">
        <Show when={backdrop()}>{(s) => <img src={s()} alt="" loading="lazy" decoding="async" />}</Show>
        <Show when={logo()} fallback={<span class="wide-title">{displayTitle(item())}</span>}>
          {(s) => <img class="wide-logo" src={s()} alt="" loading="lazy" decoding="async" />}
        </Show>
        <Show when={item().progress?.durationS}>
          <progress class="bar" max={item().progress!.durationS} value={item().progress!.positionS} aria-hidden="true" />
        </Show>
      </span>
      <span class="wide-line1">{line1()}</span>
      <span class="wide-line2">{line2()}</span>
    </A>
  );
}
