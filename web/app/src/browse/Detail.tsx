// A movie or series. An episode or season id shows its series (as on the TV),
// with that episode's season open.
import { A, useNavigate, useParams } from "@solidjs/router";
import { createEffect, createMemo, createSignal, createUniqueId, For, Index, onCleanup, Show, type JSX } from "solid-js";
import { ApiError } from "@yomiwatch/sdk/api/errors";
import { backdropPath, displayTitle, minutesLeft, resumeAt } from "@yomiwatch/sdk/api/items";
import { imageUrl } from "@yomiwatch/sdk/api/images";
import type { TvApi } from "@yomiwatch/sdk/api/tv";
import type { Detail, Item, VideoInfo } from "@yomiwatch/sdk/api/types";
import { chooseTracks, rememberedTracks, rememberTracks } from "@yomiwatch/sdk/player/tracks";
import { errorText, t } from "../i18n";
import { useSession } from "../state/session";
import { ErrorText, failureText } from "../ui/ErrorText";
import { PageLoading } from "../ui/PageLoading";
import { Spinner } from "../ui/Spinner";
import { TrackMenu } from "../player/TrackMenu";
import { backFallback, canGoBack } from "./back";
import { createLoad, playHref } from "./load";
import { LoadError } from "./LoadError";
import { CheckIcon } from "./PosterCard";
import { createWatchedAction, hidesSpoilers, isWatched, spoilerHidden } from "./watched";

interface Loaded {
  item: Detail;
  /** The episode that was opened. */
  target?: Item;
  /** The season that was opened. */
  targetSeason?: number;
}

async function loadTitle(tv: TvApi, id: number): Promise<Loaded> {
  const d = await tv.item(id);
  if (d.kind === "season") {
    const seriesId = d.seriesId ?? d.parentId;
    if (seriesId === undefined) throw new ApiError(404, "item_not_found");
    return { item: await tv.item(seriesId), targetSeason: d.id };
  }
  if (d.kind === "episode") {
    let seriesId = d.seriesId;
    if (seriesId === undefined && d.parentId !== undefined) {
      const season = await tv.item(d.parentId);
      seriesId = season.seriesId ?? season.parentId;
    }
    if (seriesId === undefined) throw new ApiError(404, "item_not_found");
    return { item: await tv.item(seriesId), target: d };
  }
  return { item: d };
}

/** Codes that mean "this title is not for you", shown as a message rather than an error. */
const UNAVAILABLE = new Set(["item_not_found", "age_restricted"]);

export default function DetailPage(): JSX.Element {
  const params = useParams();
  const session = useSession();
  const load = createLoad(() => {
    const id = Number(params.id);
    return loadTitle(session.tv, id);
  });
  const unavailable = () => {
    const e = load.error();
    return e instanceof ApiError && UNAVAILABLE.has(e.code) ? e : undefined;
  };
  return (
    <Show
      when={load.error() === undefined}
      fallback={
        <Show when={unavailable()} fallback={<LoadError error={load.error()} retry={load.retry} />}>
          {(e) => (
            <div class="unavailable">
              <p class="error-text" role="alert">
                {errorText(e().code)}
              </p>
              <A class="btn btn-outline" href="/">
                {t("detail.toHome")}
              </A>
            </div>
          )}
        </Show>
      }
    >
      <Show when={load.data()} fallback={<PageLoading />}>
        {(d) => <Title data={d()} staleError={load.staleError()} />}
      </Show>
    </Show>
  );
}

/** Specials (season 0, or none) come last. */
const seasonRank = (s: Item) => (s.season === undefined || s.season === 0 ? Number.MAX_SAFE_INTEGER : s.season);

function durationText(durationS: number): string {
  const total = Math.round(durationS / 60);
  const h = Math.floor(total / 60);
  return h > 0 ? t("detail.hoursMinutes", { h, m: total % 60 }) : t("detail.minutes", { m: total });
}

/** The quality badges of a file: "4K" or "HD", and the HDR format. */
export function qualityBadges(video: VideoInfo | undefined): string[] {
  if (!video) return [];
  const out: string[] = [];
  if (video.width >= 3800 || video.height >= 2100) out.push("4K");
  else if (video.height >= 720) out.push("HD");
  if (video.hdr === "hdr10") out.push("HDR10");
  else if (video.hdr === "hlg") out.push("HLG");
  else if (video.hdr === "dv" || video.hdr === "dv-hdr10") out.push("Dolby Vision");
  return out;
}

function PlayIcon(): JSX.Element {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" aria-hidden="true">
      <path d="M7 4.5v15l12-7.5z" fill="currentColor" />
    </svg>
  );
}

function CheckCircleIcon(props: { on: boolean }): JSX.Element {
  return (
    <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
      <circle cx="12" cy="12" r="9" fill={props.on ? "currentColor" : "none"} />
      <path d="M8 12.5l3 3 5-6" stroke={props.on ? "var(--on-accent)" : "currentColor"} />
    </svg>
  );
}

/**
 * The title page. It stays mounted when its data is fetched again (after marking something
 * watched), so what depends on progress reads `item()`; the season choice and favourite stay.
 */
function Title(props: { data: Loaded; /** The quiet reload after a watched change failed. */ staleError?: unknown }): JSX.Element {
  const session = useSession();
  const navigate = useNavigate();
  const tv = session.tv;
  const item = () => props.data.item;
  const first = props.data.item;
  const isSeries = first.kind === "series";
  const seasons = () => item().seasons ?? [];
  const bySeason = createMemo(() => [...seasons()].sort((a, b) => seasonRank(a) - seasonRank(b)));
  const title = displayTitle(first);

  const backdrop = () => imageUrl(tv, backdropPath(item()), 1920);
  const logo = () => imageUrl(tv, item().images.logo, 640);

  const meta = () => {
    const parts = [isSeries ? t("home.series") : t("home.movie")];
    if (item().year) parts.push(String(item().year));
    if (isSeries) {
      const count = item().seasonCount ?? seasons().length;
      if (count > 0) parts.push(t("detail.seasons", { count }));
    } else if (item().durationS) {
      parts.push(durationText(item().durationS!));
    }
    return parts;
  };
  const badges = () => qualityBadges(item().video);
  const ageBadge = () => (item().rating !== undefined ? item().ratingLabel || String(item().rating) : undefined);

  const next = () => item().nextEpisode;
  const [actionError, setActionError] = createSignal<string | null>(null);
  const fail = (e: unknown) => {
    if (!session.handleAuthError(e)) setActionError(failureText(e));
  };
  const hide = () => hidesSpoilers(session.profile());

  // The season to open: the opened one, that of the opened or next episode, else the first.
  const seasonOf = (ep: Item | undefined) =>
    ep ? seasons().find((s) => (ep.parentId !== undefined ? s.id === ep.parentId : s.season === ep.season))?.id : undefined;
  const [seasonId, setSeasonId] = createSignal<number | undefined>(
    props.data.targetSeason ?? seasonOf(props.data.target) ?? seasonOf(next()) ?? bySeason()[0]?.id,
  );
  const season = () => seasons().find((s) => s.id === seasonId());
  const episodes = createLoad(() => {
    const id = seasonId();
    return id === undefined ? Promise.resolve<Item[]>([]) : tv.item(id).then((d) => d.episodes ?? []);
  });

  // "Play" on a series without a next episode: the first episode of the first season.
  const [starting, setStarting] = createSignal(false);
  async function playFirst() {
    if (starting()) return;
    setStarting(true);
    setActionError(null);
    try {
      for (const s of bySeason()) {
        const eps = (await tv.item(s.id)).episodes ?? [];
        if (eps.length > 0) {
          navigate(playHref(eps[0], 0));
          return;
        }
      }
    } catch (e) {
      fail(e);
    } finally {
      setStarting(false);
    }
  }

  const playLink = (target: Item, label: string): JSX.Element => (
    <A class="btn btn-light" href={playHref(target, resumeAt(target.progress))}>
      <PlayIcon />
      {label}
    </A>
  );
  const fromStart = (target: Item): JSX.Element => (
    <Show when={resumeAt(target.progress) > 0}>
      <A class="btn btn-glass" href={playHref(target, 0)}>
        {t("detail.fromStart")}
      </A>
    </Show>
  );

  // Favourite: optimistic, one request at a time.
  const [favorite, setFavorite] = createSignal(first.favorite);
  let toggling = false;
  async function toggleFavorite() {
    if (toggling) return;
    toggling = true;
    const on = !favorite();
    setFavorite(on);
    setActionError(null);
    try {
      await (on ? tv.addFavorite(first.id) : tv.removeFavorite(first.id));
    } catch (e) {
      setFavorite(!on);
      fail(e);
    } finally {
      toggling = false;
    }
  }

  // Watched: the title (banner), the open season and single episodes, one request at a time.
  // The page reloads after a change; if that reload fails, the old page stays with a message.
  const [episodeError, setEpisodeError] = createSignal<string | null>(null);
  const showBanner = (m: string) => setActionError(m || null);
  const showEpisodes = (m: string) => setEpisodeError(m || null);
  const watchedAction = createWatchedAction(showBanner);
  const bannerMessage = () => actionError() || (props.staleError !== undefined ? failureText(props.staleError) : null);
  const episodesMessage = () => episodeError() || (episodes.staleError() !== undefined ? failureText(episodes.staleError()) : null);

  const epTitle = (ep: Item) => ep.title || t("detail.episodeN", { n: ep.episode ?? "" });
  const epName = (ep: Item) => `${ep.episode !== undefined ? `${ep.episode}. ` : ""}${epTitle(ep)}`;

  function goBack() {
    if (canGoBack()) window.history.back();
    else navigate(backFallback(first.kind));
  }

  return (
    <article class="detail">
      <section class="banner banner-detail" aria-label={title}>
        <button type="button" class="detail-back" onClick={goBack}>
          <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true">
            <path d="M19 12H5M11 6l-6 6 6 6" />
          </svg>
          {t("detail.back")}
        </button>
        <Show when={backdrop()}>{(s) => <img class="banner-bg" src={s()} alt="" fetchpriority="high" decoding="async" />}</Show>
        <div class="banner-shade" />
        <div class="banner-body">
          <Show when={logo()} fallback={<h1 class="banner-title">{title}</h1>}>
            {(s) => (
              <h1 class="banner-logo-wrap">
                <img class="banner-logo" src={s()} alt={title} decoding="async" />
              </h1>
            )}
          </Show>
          <p class="banner-meta">
            <For each={meta()}>
              {(part, i) => (
                <>
                  <Show when={i() > 0}>
                    <span aria-hidden="true">·</span>
                  </Show>
                  <span>{part}</span>
                </>
              )}
            </For>
            <For each={badges()}>{(b) => <span class="meta-badge">{b}</span>}</For>
            <Show when={ageBadge()}>
              {(a) => (
                <span class="meta-badge" aria-label={t("detail.ageBadge", { label: a() })}>
                  {a()}
                </span>
              )}
            </Show>
          </p>
          <Show when={item().overview}>{(o) => <p class="banner-overview">{o()}</p>}</Show>
          <div class="banner-actions">
            <Show
              when={isSeries}
              fallback={
                <>
                  {playLink(item(), resumeAt(item().progress) > 0 ? t("detail.continue") : t("detail.play"))}
                  {fromStart(item())}
                </>
              }
            >
              <Show
                when={next()}
                fallback={
                  <button type="button" class="btn btn-light" onClick={() => void playFirst()} disabled={starting()}>
                    <PlayIcon />
                    {t("detail.playFirst")}
                  </button>
                }
              >
                {(n) => (
                  <>
                    {playLink(
                      n(),
                      t(resumeAt(n().progress) > 0 ? "detail.continueEpisode" : "detail.playEpisode", {
                        season: n().season ?? "",
                        episode: n().episode ?? "",
                      }),
                    )}
                    {fromStart(n())}
                  </>
                )}
              </Show>
            </Show>
            <Show when={isSeries ? next()?.id : first.audio?.length || first.subtitles?.length ? first.id : undefined}>
              {(id) => <TracksButton itemId={id()} detail={isSeries ? undefined : first} />}
            </Show>
            <button
              type="button"
              class="btn btn-glass btn-icon"
              aria-label={isWatched(item()) ? t("browse.markUnwatched") : t("browse.markWatched")}
              title={isWatched(item()) ? t("browse.markUnwatched") : t("browse.markWatched")}
              aria-disabled={watchedAction.busy() !== null}
              onClick={() => void watchedAction.set(first.id, !isWatched(item()))}
            >
              <CheckCircleIcon on={isWatched(item())} />
            </button>
            <button
              type="button"
              class="btn btn-glass btn-icon"
              aria-label={favorite() ? t("detail.favoriteRemove") : t("detail.favoriteAdd")}
              aria-pressed={favorite()}
              onClick={() => void toggleFavorite()}
            >
              <svg
                width="22"
                height="22"
                viewBox="0 0 24 24"
                fill={favorite() ? "currentColor" : "none"}
                stroke="currentColor"
                stroke-width="2"
                aria-hidden="true"
              >
                <path d="M12 20s-7-4.4-7-10a4 4 0 0 1 7-2.6A4 4 0 0 1 19 10c0 5.6-7 10-7 10z" />
              </svg>
            </button>
          </div>
          <ErrorText message={bannerMessage()} />
        </div>
      </section>

      <Show when={isSeries}>
        <section class="episodes">
          <Show when={bySeason().length > 0}>
            <div class="episodes-head">
              <SeasonTabs seasons={bySeason()} selected={seasonId()} onSelect={setSeasonId} />
              <Show when={season()}>
                {(s) => (
                  <button
                    type="button"
                    class="btn btn-outline season-mark"
                    aria-disabled={watchedAction.busy() !== null}
                    onClick={() => void watchedAction.set(s().id, !isWatched(s()), showEpisodes)}
                  >
                    <CheckIcon size={16} />
                    {isWatched(s()) ? t("detail.markSeasonUnwatched") : t("detail.markSeasonWatched")}
                  </button>
                )}
              </Show>
            </div>
          </Show>
          <ErrorText message={episodesMessage()} />
          <Show when={episodes.error() === undefined} fallback={<LoadError error={episodes.error()} retry={episodes.retry} />}>
            <Show when={episodes.data()} fallback={<Spinner />}>
              {(list) => (
                <Show when={list().length > 0} fallback={<p class="empty">{t("detail.noEpisodes")}</p>}>
                  <ol class="episode-list" aria-label={t("detail.episodes")} id="episodes-panel">
                    {/* Index, not For: a reload after marking keeps each card (and the focus on its control). */}
                    <Index each={list()}>
                      {(ep) => {
                        const hidden = () => spoilerHidden(ep(), hide());
                        const watched = () => isWatched(ep());
                        return (
                          <li class="episode-item">
                            <A
                              class="episode"
                              classList={{
                                "episode-watched": watched(),
                                "episode-current": resumeAt(ep().progress) > 0,
                                "episode-spoiler": hidden(),
                              }}
                              href={playHref(ep(), resumeAt(ep().progress))}
                            >
                              <span class="episode-image">
                                <Show when={imageUrl(tv, ep().images.still || ep().images.backdrop, 640)}>
                                  {(s) => <img src={s()} alt="" loading="lazy" decoding="async" />}
                                </Show>
                                <Show when={resumeAt(ep().progress) > 0}>
                                  <progress
                                    class="bar"
                                    max={ep().progress!.durationS}
                                    value={ep().progress!.positionS}
                                    aria-hidden="true"
                                  />
                                </Show>
                                <Show when={watched()}>
                                  <span class="badge">
                                    <CheckIcon />
                                    {t("detail.watched")}
                                  </span>
                                </Show>
                              </span>
                              <span class="episode-text">
                                <span class="episode-title">{epName(ep())}</span>
                                <span class="episode-info">
                                  <Show
                                    when={resumeAt(ep().progress) > 0}
                                    fallback={
                                      ep().progress && ep().progress!.durationS > 0
                                        ? t("detail.minutes", {
                                            m: Math.round(ep().progress!.durationS / 60),
                                          })
                                        : ""
                                    }
                                  >
                                    {t("detail.minLeft", {
                                      min: minutesLeft(ep().progress!),
                                    })}
                                  </Show>
                                </span>
                                <Show when={!hidden() && ep().overview}>
                                  {(o) => <span class="episode-overview">{o()}</span>}
                                </Show>
                              </span>
                            </A>
                            <button
                              type="button"
                              class="episode-mark"
                              classList={{ on: watched() }}
                              aria-label={t(watched() ? "detail.markEpisodeUnwatched" : "detail.markEpisodeWatched", { title: epName(ep()) })}
                              title={t(watched() ? "detail.markEpisodeUnwatched" : "detail.markEpisodeWatched", { title: epName(ep()) })}
                              aria-disabled={watchedAction.busy() !== null}
                              onClick={() => void watchedAction.set(ep().id, !watched(), showEpisodes)}
                            >
                              <CheckIcon size={16} />
                            </button>
                          </li>
                        );
                      }}
                    </Index>
                  </ol>
                </Show>
              )}
            </Show>
          </Show>
        </section>
      </Show>
    </article>
  );
}

/** Season tabs: arrow keys move between them (roving tabindex). */
function SeasonTabs(props: { seasons: Item[]; selected: number | undefined; onSelect: (id: number) => void }): JSX.Element {
  const ids = createMemo(() => props.seasons.map((s) => s.id));
  function onKeyDown(e: KeyboardEvent) {
    const step = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
    if (step === 0) return;
    e.preventDefault();
    const list = ids();
    const at = Math.max(0, list.indexOf(props.selected ?? -1));
    const to = list[(at + step + list.length) % list.length];
    props.onSelect(to);
    document.getElementById(`season-tab-${to}`)?.focus();
  }
  return (
    <div class="tabs" role="tablist" aria-label={t("detail.seasonsLabel")} onKeyDown={onKeyDown}>
      <For each={props.seasons}>
        {(s) => (
          <button
            type="button"
            role="tab"
            id={`season-tab-${s.id}`}
            class="tab"
            aria-selected={props.selected === s.id}
            aria-controls="episodes-panel"
            tabindex={props.selected === s.id ? 0 : -1}
            onClick={() => props.onSelect(s.id)}
          >
            {t("detail.seasonN", { n: s.season ?? "" })}
          </button>
        )}
      </For>
    </div>
  );
}

/**
 * "Audio & subtitles" before playing: the tracks of the movie, or of the series' next episode
 * (loaded on first open). A choice is remembered per profile by language, as in the player, so
 * the player starts with it.
 */
function TracksButton(props: { itemId: number; detail?: Detail }): JSX.Element {
  const session = useSession();
  const profileId = session.profile()?.id ?? 0;
  const [open, setOpen] = createSignal(false);
  const [detail, setDetail] = createSignal<Detail | undefined>(props.detail);
  const [remembered, setRemembered] = createSignal(rememberedTracks(profileId));
  const id = createUniqueId();
  let root: HTMLDivElement | undefined;
  let button: HTMLButtonElement | undefined;

  async function toggle() {
    if (open()) {
      setOpen(false);
      return;
    }
    if (!detail()) {
      try {
        setDetail(await session.tv.item(props.itemId));
      } catch (e) {
        session.handleAuthError(e);
        return;
      }
    }
    setOpen(true);
  }

  createEffect(() => {
    if (!open()) return;
    const outside = (e: Event) => {
      if (root && !root.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    onCleanup(() => document.removeEventListener("pointerdown", outside));
  });

  const choice = () => {
    const d = detail();
    return d ? chooseTracks(d, remembered()) : { audioIndex: null, subtitleIndex: null };
  };
  // Without a remembered audio language the server plays the file's default track.
  const audioIndex = () =>
    choice().audioIndex ?? detail()?.audio?.find((a) => a.default)?.index ?? detail()?.audio?.[0]?.index ?? null;
  const subtitleIndex = () => (remembered().subtitleLang === "off" ? null : choice().subtitleIndex);

  function remember(audio: number | null, sub: number | null) {
    const d = detail();
    const next = {
      audioLang: d?.audio?.find((a) => a.index === audio)?.language,
      subtitleLang: sub === null ? "off" : d?.subtitles?.find((s) => s.index === sub)?.language,
    };
    rememberTracks(profileId, next);
    setRemembered(rememberedTracks(profileId));
  }

  return (
    <div
      class="detail-tracks"
      ref={root}
      onKeyDown={(e) => {
        if (e.key === "Escape" && open()) {
          setOpen(false);
          button?.focus();
        }
      }}
    >
      <button
        type="button"
        class="btn btn-glass"
        ref={button}
        aria-expanded={open()}
        aria-controls={id}
        onClick={() => void toggle()}
      >
        {t("player.audioSubtitles")}
      </button>
      <Show when={open() && detail()}>
        {(d) => (
          <div id={id}>
            <TrackMenu
              audio={d().audio ?? []}
              subtitles={d().subtitles ?? []}
              audioIndex={audioIndex()}
              subtitleIndex={subtitleIndex()}
              onAudio={(a) => remember(a, subtitleIndex())}
              onSubtitle={(s) => remember(audioIndex(), s)}
              quality={null}
            />
          </div>
        )}
      </Show>
    </div>
  );
}
