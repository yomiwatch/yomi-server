// The title detail page (/titles/:id): the hero (backdrop, poster, title, meta
// line, badges, Edit title and a ⋯ menu), then for a movie its files next to
// a Details list, or the seasons and episodes of a series (season tabs with
// the selected season's episodes, season 0 as "Specials" last).
// An episode's number can be set by hand (Set episode number) and dropped
// again (Use number from file name); the episode may then belong to another
// series, which the page then shows.
import { A, useNavigate, useParams, useSearchParams } from "@solidjs/router";
import { createEffect, createSignal, For, on, Show } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { EpisodeNumberResult, TitleDetail, TitleEpisode, TitleSeason } from "../api/types";
import EpisodeList, { type EpisodeNumberActions, type EpisodeResult, type SubtitleActivity } from "../components/EpisodeList";
import EpisodeNumberDialog, { episodeCode } from "../dialogs/EpisodeNumberDialog";
import { createAction } from "../forms";
import ErrorText from "../components/ErrorText";
import LoadError from "../components/LoadError";
import Meta from "../components/Meta";
import { createTitleScanAction } from "../components/MediaGrid";
import { titleMenuItems } from "../components/mediaView";
import PageLoading from "../components/PageLoading";
import TitleFiles from "../components/TitleFiles";
import TitleHero from "../components/TitleHero";
import EditTitleDialog from "../dialogs/EditTitleDialog";
import { errorText, t } from "../i18n";
import { longDate } from "../events";
import { qualityLabels, runtimeText } from "../mediaFormat";
import { createSubtitleActions, type SubtitleActions, type SyncSubtitles } from "../subtitleActions";
import { subtitleResult, syncResult, type SubtitleResult, type SubtitleTarget } from "../subtitleResult";
import SubtitleResultLine from "../components/SubtitleResultLine";
import MenuButton from "../components/MenuButton";
import { ratingLabel, useRatingSystem } from "../ratings";
import { mainFile } from "../titleFormat";
import AppPage from "./AppPage";

/** The season tabs (WAI-ARIA tabs: arrows, Home and End move between them), the episode count and the selected season's episodes. */
function Seasons(props: {
  seasons: TitleSeason[];
  wanted: string[];
  actions?: SubtitleActions;
  sync?: SyncSubtitles;
  busy?: boolean;
  numbers?: EpisodeNumberActions;
  /** The result of a search for a season, above the episodes. */
  result?: SubtitleResult;
  /** The subtitle action running for an episode or a season: a spinner on its rows. */
  activity?: SubtitleActivity;
  /** The result of an episode's subtitle action, under its row. */
  episodeResult?: EpisodeResult;
  onCloseResult?: () => void;
}) {
  const [params, setParams] = useSearchParams<{ season?: string }>();
  // Regular seasons in order, specials (season 0) last.
  const ordered = () => [...props.seasons].sort((a, b) => (a.season || Infinity) - (b.season || Infinity));
  const current = () => {
    const list = ordered();
    return list.find((s) => String(s.season) === params.season) ?? list[0];
  };
  const tabs: HTMLButtonElement[] = [];
  const select = (i: number) => {
    const list = ordered();
    const next = (i + list.length) % list.length;
    setParams({ season: String(list[next].season) }, { replace: true });
    tabs[next]?.focus();
  };
  const onKeyDown = (e: KeyboardEvent, i: number) => {
    const keys: Record<string, number> = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: ordered().length - 1 };
    if (!(e.key in keys)) return;
    e.preventDefault();
    select(keys[e.key]);
  };
  const name = (s: TitleSeason) => (s.season === 0 ? t("title.specials") : t("title.season", { n: s.season }));
  return (
    <Show when={current()} fallback={<p class="title-no-episodes">{t("media.noEpisodes")}</p>}>
      <div class="title-body title-body-seasons">
        <div class="title-seasons-bar">
          <div class="title-tabs" role="tablist" aria-label={t("title.seasons")}>
            <For each={ordered()}>
              {(s, i) => (
                <button
                  type="button"
                  role="tab"
                  class="title-tab"
                  id={`title-tab-${s.season}`}
                  aria-selected={s === current()}
                  aria-controls="title-season-panel"
                  tabindex={s === current() ? 0 : -1}
                  ref={(el) => (tabs[i()] = el)}
                  onClick={() => setParams({ season: String(s.season) }, { replace: true })}
                  onKeyDown={(e) => onKeyDown(e, i())}
                >
                  {name(s)}
                </button>
              )}
            </For>
          </div>
          <span class="title-seasons-count">
            {t("media.episodes", { count: current()!.episodes.length, n: current()!.episodes.length })}
          </span>
          <Show when={props.actions}>
            {(actions) => (
              <MenuButton
                class="title-season-menu"
                label={t("title.seasonOptions")}
                items={[{ label: props.busy ? t("sub.searchingShort") : t("title.searchSubtitles"), onSelect: () => actions().search(current()!.id), disabled: props.busy }]}
              />
            )}
          </Show>
        </div>
        <SubtitleResultLine result={props.result} onClose={() => props.onCloseResult?.()} />
        <div id="title-season-panel" role="tabpanel" aria-labelledby={`title-tab-${current()!.season}`} class="title-seasons-panel">
          <Show when={current()} keyed>
            {(s) => (
              <EpisodeList
                season={s}
                wanted={props.wanted}
                actions={props.actions}
                sync={props.sync}
                busy={props.busy}
                numbers={props.numbers}
                activity={props.activity}
                result={props.episodeResult}
                onCloseResult={props.onCloseResult}
              />
            )}
          </Show>
        </div>
      </div>
    </Show>
  );
}

function tmdbUrl(d: TitleDetail): string {
  return `https://www.themoviedb.org/${d.kind === "series" ? "tv" : "movie"}/${d.tmdbId}`;
}

/** The "Details" list next to the files: TMDB match, age, library, added. */
function Details(props: { item: TitleDetail }) {
  const d = () => props.item;
  const system = useRatingSystem();
  const age = () => {
    if (d().rating === null) return ["–"];
    // The same label as the hero badge (the nearest rating at or below), so a rating of 0 is no "0 years".
    const label = ratingLabel(system(), d().rating!);
    const text = label ? (label.age > 0 ? t("editTitle.rating.age", { age: label.age }) : label.label) : d().rating! > 0 ? t("editTitle.rating.age", { age: d().rating! }) : "–";
    return [text, d().ratingSource && t(`title.ageSource.${d().ratingSource}`)];
  };
  const added = () => (d().addedAt > 0 ? longDate(new Date(d().addedAt * 1000).toISOString()) : "–");
  return (
    <aside class="title-details">
      <h2>{t("title.details")}</h2>
      <dl>
        <div>
          <dt>{t("title.matchedAs")}</dt>
          <dd>
            <Show when={d().tmdbId !== null} fallback={t("title.notMatched")}>
              <Meta
                parts={[
                  d().year ? `${d().title} (${d().year})` : d().title,
                  <a href={tmdbUrl(d())} target="_blank" rel="noreferrer">
                    TMDB
                  </a>,
                ]}
              />
            </Show>
          </dd>
        </div>
        <div>
          <dt>{t("title.age")}</dt>
          <dd>
            <Meta lead parts={age()} />
          </dd>
        </div>
        <div>
          <dt>{t("title.library")}</dt>
          <dd>{d().libraryName || "–"}</dd>
        </div>
        <div>
          <dt>{t("title.added")}</dt>
          <dd>{added()}</dd>
        </div>
      </dl>
    </aside>
  );
}

export default function Title() {
  const params = useParams();
  const navigate = useNavigate();
  const ratingSystem = useRatingSystem();
  const [item, setItem] = createSignal<TitleDetail>();
  const [error, setError] = createSignal<ApiError>();
  const [reload, setReload] = createSignal(0);
  const [editing, setEditing] = createSignal<TitleDetail>();
  const [notice, setNotice] = createSignal<string>();
  let generation = 0;


  createEffect(
    on([() => params.id, reload], ([id]) => {
      const mine = ++generation;
      setError(undefined);
      api<TitleDetail>("GET", `/items/${id}`).then(
        (d) => mine === generation && setItem(d),
        (e: unknown) => {
          if (mine !== generation) return;
          setItem(undefined);
          setError(toApiError(e));
        },
      );
    }),
  );

  const titleScan = createTitleScanAction(setNotice, (_item, r) => {
    if (r.gone) navigate(item()?.kind === "series" ? "/series" : "/movies", { replace: true });
    else setReload((n) => n + 1);
  });
  // A subtitle search or sync: what it was for and where its result shows (under the hero's
  // buttons, above the episodes, under an episode's row, or above a movie's files), the episode it
  // was for, the title as it was before, and the result.
  type SubSearch = { target: SubtitleTarget; where: "hero" | "seasons" | "episode" | "files"; episodeId?: number; before?: TitleDetail; sync?: boolean };
  let search: SubSearch | undefined;
  const [subResult, setSubResult] = createSignal<{ where: SubSearch["where"]; episodeId?: number; result: SubtitleResult }>();
  // What runs now, for the spinner on an episode's row (an episode or a season).
  const [active, setActive] = createSignal<SubtitleActivity>();
  /** The episode of this series that the target is (or holds the subtitle of); undefined for another target. */
  const episodeOf = (target: SubtitleTarget): number | undefined => {
    const episodes = (item()?.seasons ?? []).flatMap((s) => s.episodes);
    const e =
      "itemId" in target
        ? episodes.find((x) => x.id === target.itemId)
        : episodes.find((x) => x.files.some((f) => (f.subtitleFiles ?? []).some((s) => s.id === target.subtitleId)));
    return e?.id;
  };
  /** Remembers what an action is for and where its result goes; the spinner for an episode or a season. */
  const begin = (target: SubtitleTarget, fallback: SubSearch["where"], sync: boolean) => {
    setSubResult(undefined);
    const episodeId = episodeOf(target);
    search = { target, where: episodeId === undefined ? fallback : "episode", episodeId, sync };
    const runsFor = episodeId ?? ("itemId" in target && target.itemId !== item()?.id ? target.itemId : undefined);
    setActive(runsFor === undefined ? undefined : { itemId: runsFor, kind: sync ? "sync" : "search" });
  };
  const activity = () => (subs.busy() ? active() : undefined);
  const subs = createSubtitleActions(
    () => {
      if (search) search.before = item();
    },
    (stillBusy) => {
      const s = search;
      const id = params.id;
      // Read the title again here (not through reload) to compare it with how it was.
      api<TitleDetail>("GET", `/items/${id}`).then(
        (after) => {
          if (id !== params.id) return;
          setItem(after);
          if (s?.before) {
            const result =
              s.sync && "itemId" in s.target ? syncResult(s.before, after, s.target.itemId, stillBusy) : subtitleResult(s.before, after, s.target, stillBusy);
            setSubResult({ where: s.where, episodeId: s.episodeId, result });
          }
        },
        () => setReload((n) => n + 1),
      );
    },
  );
  /** The subtitle actions as the page passes them on: they remember what a search is for. */
  const subActions = (): SubtitleActions | undefined => {
    const a = subs.actions();
    if (!a) return undefined;
    return {
      search: (itemId) => {
        begin({ itemId }, itemId === item()?.id ? "hero" : "seasons", false);
        a.search(itemId);
      },
      reject: (subtitleId) => {
        begin({ subtitleId }, item()?.kind === "series" ? "seasons" : "files", false);
        a.reject(subtitleId);
      },
    };
  };
  /** Syncs the subtitles of the movie or an episode again; its result shows above the files or the episodes. */
  const subSync = (): SyncSubtitles | undefined => {
    const sync = subs.sync();
    if (!sync) return undefined;
    return (itemId) => {
      begin({ itemId }, itemId === item()?.id ? "files" : "seasons", true);
      sync(itemId);
    };
  };
  const resultAt = (where: SubSearch["where"]) => (subResult()?.where === where ? subResult()!.result : undefined);
  const episodeResult = (): EpisodeResult | undefined => {
    const r = subResult();
    return r?.where === "episode" && r.episodeId !== undefined ? { itemId: r.episodeId, result: r.result } : undefined;
  };
  const closeResult = () => setSubResult(undefined);
  createEffect(on(() => params.id, closeResult, { defer: true }));

  // Set episode number: the dialog is open for this episode while set.
  const [numbering, setNumbering] = createSignal<{ episode: TitleEpisode; season: number }>();
  /** Shows the series that holds the episode now (in the given season): another page, or this one again. */
  const showNumbered = (r: EpisodeNumberResult, season?: number) => {
    const query = season === undefined ? "" : `?season=${season}`;
    if (String(r.seriesId) !== params.id) {
      navigate(`/titles/${r.seriesId}${query}`, { replace: true });
      return;
    }
    if (query) navigate(`/titles/${r.seriesId}${query}`, { replace: true });
    setReload((n) => n + 1);
  };
  const clearNumber = createAction(async (episode: TitleEpisode) => {
    setNotice(undefined);
    const r = await api<EpisodeNumberResult>("DELETE", `/episodes/${episode.id}/number`);
    setNotice(t("episodeNumber.cleared"));
    showNumbered(r);
  });
  const numbers: EpisodeNumberActions = {
    set: (episode, season) => setNumbering({ episode, season }),
    clear: (episode) => void clearNumber.run(episode),
  };

  const notFound = () => error()?.code === "item_not_found";
  const nav = () => (item()?.kind === "series" ? "series" : "movies");
  const ageBadge = (d: TitleDetail) =>
    d.rating === null ? [] : [ratingLabel(ratingSystem(), d.rating)?.label ?? String(d.rating)];
  const heroMeta = (d: TitleDetail) => {
    const parts = [t(`title.kind.${d.kind}`), d.year ? String(d.year) : ""];
    if (d.kind === "series") {
      const regular = (d.seasons ?? []).filter((x) => x.season > 0);
      const episodes = regular.reduce((n, x) => n + x.episodes.length, 0);
      parts.push(t("media.seasons", { count: regular.length, n: regular.length }), t("media.episodes", { count: episodes, n: episodes }));
    } else if (d.durationS > 0) {
      parts.push(runtimeText(d.durationS));
    }
    return parts.filter(Boolean);
  };
  const heroBadges = (d: TitleDetail) =>
    d.kind === "series" ? ageBadge(d) : [...ageBadge(d), ...qualityLabels(mainFile(d.files ?? [])?.video ?? null)];

  return (
    <AppPage nav={nav()}>
      <Show when={notice()}>{(n) => <p class="media-notice" role="status">{n()}</p>}</Show>
      <ErrorText>{titleScan.error() ? errorText(titleScan.error()!) : undefined}</ErrorText>
      <ErrorText>{subs.error() ? errorText(subs.error()!) : undefined}</ErrorText>
      <ErrorText>{clearNumber.error() ? errorText(clearNumber.error()!) : undefined}</ErrorText>
      <Show when={notFound()}>
        <p class="media-empty">{t("title.notFound")}</p>
        <A class="title-back" href="/movies">{t("title.back.movie")}</A>
      </Show>
      <Show when={!notFound()}>
        <LoadError error={error()} onRetry={() => setReload((n) => n + 1)} />
      </Show>
      <Show when={item()} fallback={error() === undefined && <PageLoading />}>
        {(d) => (
          <>
            <TitleHero
              item={d()}
              meta={heroMeta(d())}
              badges={heroBadges(d())}
              onEdit={() => setEditing(d())}
              onSearchSubtitles={subActions() ? () => subActions()!.search(d().id) : undefined}
              subtitlesBusy={subs.busy()}
              subtitleResult={resultAt("hero")}
              onCloseSubtitleResult={closeResult}
              menu={[
                ...titleMenuItems({ onScanTitle: () => void titleScan.run(d()) }),
                ...(d().kind === "movie" && subSync()
                  ? [{ label: t("title.syncSubtitles"), onSelect: () => subSync()!(d().id), disabled: subs.busy() }]
                  : []),
              ]}
            />
            <Show when={d().kind === "movie"}>
              <div class="title-body">
                <section class="title-section title-files-section">
                  <div class="title-section-head">
                    <h2>{t("title.files")}</h2>
                    <span>{t("title.versions", { count: (d().files ?? []).length, n: (d().files ?? []).length })}</span>
                  </div>
                  <SubtitleResultLine result={resultAt("files")} onClose={closeResult} />
                  <TitleFiles files={d().files ?? []} wanted={d().subtitleLanguages ?? []} actions={subActions()} busy={subs.busy()} />
                </section>
                <Details item={d()} />
              </div>
            </Show>
            <Show when={d().kind === "series"}>
              <Seasons
                seasons={d().seasons ?? []}
                wanted={d().subtitleLanguages ?? []}
                actions={subActions()}
                sync={subSync()}
                busy={subs.busy()}
                numbers={numbers}
                result={resultAt("seasons")}
                activity={activity()}
                episodeResult={episodeResult()}
                onCloseResult={closeResult}
              />
            </Show>
          </>
        )}
      </Show>
      <Show when={editing()} keyed>
        {(d) => <EditTitleDialog item={d} onClose={() => setEditing(undefined)} onChanged={(id) => (id !== d.id ? navigate(`/titles/${id}`, { replace: true }) : setReload((n) => n + 1))} />}
      </Show>
      <Show when={numbering()} keyed>
        {(n) => (
          <EpisodeNumberDialog
            episode={n.episode}
            season={n.season}
            onClose={() => setNumbering(undefined)}
            onSaved={(r, season, episode) => {
              setNotice(t("episodeNumber.saved", { code: episodeCode(season, episode) }));
              showNumbered(r, season);
            }}
          />
        )}
      </Show>
    </AppPage>
  );
}
