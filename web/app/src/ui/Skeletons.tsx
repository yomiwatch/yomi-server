// Loading placeholders ("skeletons") in the shape of what is coming: grey blocks with a soft shine
// (none with reduced motion), built from the same layout classes as the real cards so nothing
// jumps when the content arrives. Each set is one status for screen readers ("Loading"); the
// blocks themselves are hidden from them. They fade in after a moment, so a quick load shows
// nothing.
import { For, type JSX } from "solid-js";
import { t } from "../i18n";

const range = (n: number) => Array.from({ length: n }, (_, i) => i);

/** A text line of a placeholder; w is its width in percent (a CSS class, no inline styles). */
function Line(props: { w: 30 | 40 | 50 | 60 | 70 | 80 | 90 | 100; class?: string }): JSX.Element {
  return <span class={`skel skel-line skel-w${props.w}${props.class ? ` ${props.class}` : ""}`} />;
}

/** The loading state for screen readers around the placeholders. */
function Loading(props: { class?: string; children: JSX.Element }): JSX.Element {
  return (
    <div class={`skel-set${props.class ? ` ${props.class}` : ""}`} role="status" aria-label={t("app.loading")} aria-busy="true">
      <div aria-hidden="true">{props.children}</div>
    </div>
  );
}

/** One poster card: the 2:3 poster and two caption lines. */
export function SkeletonPoster(): JSX.Element {
  return (
    <span class="poster skel-card">
      <span class="poster-image skel" />
      <span class="poster-text">
        <Line w={80} />
        <Line w={50} class="skel-line-small" />
      </span>
    </span>
  );
}

function SkeletonWide(): JSX.Element {
  return (
    <span class="wide skel-card">
      <span class="wide-image skel" />
      <span class="wide-text">
        <Line w={70} />
        <Line w={40} class="skel-line-small" />
      </span>
    </span>
  );
}

/** A grid of posters (Movies, Series, Search, Favorites, a collection). */
export function SkeletonGrid(props: { count?: number }): JSX.Element {
  return (
    <Loading>
      <ul class="grid">
        <For each={range(props.count ?? 12)}>
          {() => (
            <li>
              <SkeletonPoster />
            </li>
          )}
        </For>
      </ul>
    </Loading>
  );
}

/** The banner's text: title, meta line, a few lines of overview and the buttons. */
function BannerBody(): JSX.Element {
  return (
    <div class="banner-body">
      <span class="skel skel-title" />
      <Line w={40} />
      <span class="skel-lines">
        <Line w={100} />
        <Line w={90} />
        <Line w={60} />
      </span>
      <span class="skel-buttons">
        <span class="skel skel-button" />
        <span class="skel skel-button" />
      </span>
    </div>
  );
}

/** Home: the banner, a row of wide cards and a row of posters. */
export function SkeletonHome(): JSX.Element {
  return (
    <Loading>
      <section class="banner skel-banner">
        <BannerBody />
      </section>
      <div class="rows">
        <section class="row">
          <Line w={30} class="skel-row-title" />
          <ul class="row-list row-list-wide">
            <For each={range(5)}>
              {() => (
                <li>
                  <SkeletonWide />
                </li>
              )}
            </For>
          </ul>
        </section>
        <section class="row">
          <Line w={30} class="skel-row-title" />
          <ul class="row-list">
            <For each={range(8)}>
              {() => (
                <li>
                  <SkeletonPoster />
                </li>
              )}
            </For>
          </ul>
        </section>
      </div>
    </Loading>
  );
}

/** A title page: its banner. */
export function SkeletonDetail(): JSX.Element {
  return (
    <Loading>
      <section class="banner banner-detail skel-banner">
        <BannerBody />
      </section>
    </Loading>
  );
}

/** The episodes of a season: still and two lines each. */
export function SkeletonEpisodes(props: { count?: number }): JSX.Element {
  return (
    <Loading>
      <ol class="episode-list">
        <For each={range(props.count ?? 6)}>
          {() => (
            <li>
              <span class="episode skel-card">
                <span class="episode-image skel" />
                <span class="episode-text">
                  <Line w={70} />
                  <Line w={30} class="skel-line-small" />
                </span>
              </span>
            </li>
          )}
        </For>
      </ol>
    </Loading>
  );
}

/** Rows of a list (devices, profiles and users, an invitation). */
export function SkeletonRows(props: { count?: number }): JSX.Element {
  return (
    <Loading class="skel-rows">
      <For each={range(props.count ?? 3)}>
        {() => (
          <span class="skel-row">
            <span class="skel skel-avatar" />
            <span class="skel-lines">
              <Line w={40} />
              <Line w={60} class="skel-line-small" />
            </span>
          </span>
        )}
      </For>
    </Loading>
  );
}
