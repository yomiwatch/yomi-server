import { A } from "@solidjs/router";
import { Show, type JSX } from "solid-js";
import { displayTitle, resumeAt } from "@yomiwatch/sdk/api/items";
import { imageUrl } from "@yomiwatch/sdk/api/images";
import type { Item } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Meta } from "../ui/Meta";
import { playHref } from "./load";
import { ResumeProgress } from "./ResumeProgress";
import { bannerPosition } from "./focus";
import { homeBackdropPath } from "./watched";

const PLAY_ICON = "M7 4.5v15l12-7.5z";

/** The big picture at the top of Start: the first continue-watching item, else the first new episode, else the newest title. */
export function Banner(props: { item: Item; resuming: boolean }): JSX.Element {
  const session = useSession();
  const item = () => props.item;
  const backdrop = () => imageUrl(session.tv, homeBackdropPath(item()), 1920);
  // Around the faces on narrow screens, where the banner shows only part of the picture.
  const position = () => bannerPosition(item().images, homeBackdropPath(item()));
  // Also with "hide spoilers" on: Home shows everything (as on the TV).
  const overview = () => item().overview;
  const logo = () => imageUrl(session.tv, item().images.logo, 640);
  const title = () => displayTitle(item());
  // Series can't be played themselves; their page chooses the episode.
  const playable = () => item().kind !== "series";
  const meta = () => {
    const parts = [item().kind === "movie" ? t("home.movie") : t("home.series")];
    if (item().year) parts.push(String(item().year));
    if (item().kind === "episode" && item().season !== undefined)
      parts.push(t("home.seasonEpisode", { season: item().season!, episode: item().episode ?? "" }));
    return parts;
  };
  const detailId = () => (item().kind === "episode" ? (item().seriesId ?? item().id) : item().id);
  return (
    <section class="banner" aria-label={title()}>
      <Show when={backdrop()}>{(s) => <img class="banner-bg" src={s()} alt="" fetchpriority="high" decoding="async" style={{ "object-position": position() }} />}</Show>
      <div class="banner-shade" />
      <div class="banner-body">
        <Show when={logo()} fallback={<h1 class="banner-title">{title()}</h1>}>
          {(s) => (
            <h1 class="banner-logo-wrap">
              <img class="banner-logo" src={s()} alt={title()} decoding="async" />
            </h1>
          )}
        </Show>
        <p class="banner-meta">
          <Meta parts={meta()} />
        </p>
        <Show when={overview()}>{(o) => <p class="banner-overview">{o()}</p>}</Show>
        <Show when={props.resuming && playable()}>
          <ResumeProgress progress={item().progress} />
        </Show>
        <div class="banner-actions">
          <Show when={playable()}>
            <A class="btn btn-light" href={playHref(item(), props.resuming ? resumeAt(item().progress) : 0)}>
              <svg width="18" height="18" viewBox="0 0 24 24" aria-hidden="true">
                <path d={PLAY_ICON} fill="currentColor" />
              </svg>
              {props.resuming && resumeAt(item().progress) > 0
                ? t("detail.continue")
                : t("home.play")}
            </A>
          </Show>
          <A class="btn btn-glass" href={`/title/${detailId()}`}>
            {t("home.moreInfo")}
          </A>
        </div>
      </div>
    </section>
  );
}
