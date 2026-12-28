import { A } from "@solidjs/router";
import { createSignal, Show, type JSX } from "solid-js";
import { displayTitle, minutesLeft, progressFraction, resumeAt } from "@yomiwatch/sdk/api/items";
import { imageUrl } from "@yomiwatch/sdk/api/images";
import type { Item } from "@yomiwatch/sdk/api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { Badge } from "../ui/Badge";
import { Meta } from "../ui/Meta";
import { CardMenu } from "./CardMenu";
import { playHref } from "./load";
import { homeBackdropPath, isWatched } from "./watched";

/**
 * A "continue watching" card: backdrop, logo, progress; opens the player where it stopped. The
 * "⋯" menu marks it (un)watched and, with `onRemoveFromContinue` (the Continue watching row), removes it. Its still shows also with "hide spoilers" on, as on the TV.
 * `fresh`: a new episode (the "New episodes" row), labelled new instead of with the time left.
 */
export function WideCard(props: { item: Item; fresh?: boolean; onRemoveFromContinue?: () => Promise<void> }): JSX.Element {
  const session = useSession();
  const item = () => props.item;
  const backdrop = () => imageUrl(session.tv, homeBackdropPath(item()), 960);
  const logo = () => imageUrl(session.tv, item().images.logo, 300);
  // The next episode to watch has not started: no time left to show.
  const started = () => resumeAt(item().progress) > 0;
  const min = () => (started() ? minutesLeft(item().progress!) : 0);
  const isEpisode = () => item().kind === "episode";
  const line1 = () => (isEpisode() ? item().title || t("detail.episodeN", { n: item().episode ?? "" }) : item().title);
  // Line 2: the episode code (or "Movie") and the time left, or a "New" badge for a new episode.
  const isNew = () => !!props.fresh && isEpisode();
  const facts = () => [
    isEpisode() ? t("home.episodeCode", { season: item().season ?? "", episode: item().episode ?? "" }) : t("home.movie"),
    started() && !isNew() ? t("home.minLeft", { min: min() }) : "",
  ];
  const name = () => (isEpisode() ? `${displayTitle(item())}, ${line1()}` : line1());
  const label = () => [name(), ...facts(), isNew() ? t("home.new") : ""].filter(Boolean).join(", ");
  const [changed, setChanged] = createSignal<boolean>();
  const [menuOpen, setMenuOpen] = createSignal(false);
  return (
    <div class="tile" classList={{ "tile-menu-open": menuOpen() }}>
      <A class="wide" href={playHref(item(), resumeAt(item().progress))} aria-label={label()}>
        <span class="wide-image">
          <Show when={backdrop()}>{(s) => <img src={s()} alt="" loading="lazy" decoding="async" />}</Show>
          <Show when={logo()} fallback={<span class="wide-title">{displayTitle(item())}</span>}>
            {(s) => <img class="wide-logo" src={s()} alt="" loading="lazy" decoding="async" />}
          </Show>
          <span class="wide-play" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24">
              <path d="M7 4.5v15l12-7.5z" fill="currentColor" />
            </svg>
          </span>
          <Show when={item().progress?.durationS}>
            <progress class="bar" max={1} value={progressFraction(item().progress)} aria-hidden="true" />
          </Show>
        </span>
        <span class="wide-text">
          <span class="wide-line1">{line1()}</span>
          <Meta class="wide-line2" parts={[...facts(), isNew() && <Badge variant="accent">{t("home.new")}</Badge>]} />
        </span>
      </A>
      <CardMenu
        item={item()}
        title={name()}
        watched={changed() ?? isWatched(item())}
        onChanged={setChanged}
        onOpenChange={setMenuOpen}
        onRemoveFromContinue={props.onRemoveFromContinue}
      />
    </div>
  );
}
