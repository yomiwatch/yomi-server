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
import type { EpisodeNumberResult, Library, TitleDetail, TitleEpisode, TitleSeason } from "../api/types";
import EpisodeList, { type EpisodeNumberActions } from "../components/EpisodeList";
import EpisodeNumberDialog, { episodeCode } from "../dialogs/EpisodeNumberDialog";
import { createAction } from "../forms";
import ErrorText from "../components/ErrorText";
import LoadError from "../components/LoadError";
import { createScanAction, createTitleScanAction } from "../components/MediaGrid";
import { titleMenuItems } from "../components/mediaView";
import PageLoading from "../components/PageLoading";
import TitleFiles from "../components/TitleFiles";
import TitleHero from "../components/TitleHero";
import EditTitleDialog from "../dialogs/EditTitleDialog";
import { errorText, t } from "../i18n";
import { longDate } from "../events";
import { qualityLabels, runtimeText } from "../mediaFormat";
import { fetchQuery } from "../queries";
import { createSubtitleActions, type SubtitleActions } from "../subtitleActions";
import MenuButton from "../components/MenuButton";
import { ratingLabel, useRatingSystem } from "../ratings";
import { mainFile } from "../titleFormat";
import AppPage from "./AppPage";

/** The season tabs (WAI-ARIA tabs: arrows, Home and End move between them), the episode count and the selected season's episodes. */
function Seasons(props: { seasons: TitleSeason[]; wanted: string[]; actions?: SubtitleActions; busy?: boolean; numbers?: EpisodeNumberActions }) {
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
                items={[{ label: t("title.searchSubtitles"), onSelect: () => actions().search(current()!.id), disabled: props.busy }]}
              />
            )}
          </Show>
        </div>
        <div id="title-season-panel" role="tabpanel" aria-labelledby={`title-tab-${current()!.season}`} class="title-seasons-panel">
          <Show when={current()} keyed>
            {(s) => <EpisodeList season={s} wanted={props.wanted} actions={props.actions} busy={props.busy} numbers={props.numbers} />}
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
    if (d().rating === null) return "–";
    // The same label as the hero badge (the nearest rating at or below), so a rating of 0 is no "0 years".
    const label = ratingLabel(system(), d().rating!);
    const text = label ? (label.age > 0 ? t("editTitle.rating.age", { age: label.age }) : label.label) : d().rating! > 0 ? t("editTitle.rating.age", { age: d().rating! }) : "–";
    return d().ratingSource ? `${text} · ${t(`title.ageSource.${d().ratingSource}`)}` : text;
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
              {d().year ? `${d().title} (${d().year})` : d().title} ·{" "}
              <a href={tmdbUrl(d())} target="_blank" rel="noreferrer">TMDB</a>
            </Show>
          </dd>
        </div>
        <div>
          <dt>{t("title.age")}</dt>
          <dd>{age()}</dd>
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
  const [libraries, setLibraries] = createSignal<Library[]>([]);
  let generation = 0;

  void fetchQuery<Library[]>("/libraries").then(setLibraries, () => {});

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

  const scan = createScanAction(libraries, setNotice);
  const titleScan = createTitleScanAction(setNotice, (_item, r) => {
    if (r.gone) navigate(item()?.kind === "series" ? "/series" : "/movies", { replace: true });
    else setReload((n) => n + 1);
  });
  const subs = createSubtitleActions(
    () => setNotice(t("sub.searching")),
    (stillBusy) => {
      setNotice(stillBusy ? t("sub.stillBusy") : undefined);
      setReload((n) => n + 1);
    },
  );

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
      <ErrorText>{scan.error() ? errorText(scan.error()!) : titleScan.error() ? errorText(titleScan.error()!) : undefined}</ErrorText>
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
              onSearchSubtitles={subs.actions() ? () => subs.actions()!.search(d().id) : undefined}
              subtitlesBusy={subs.busy()}
              menu={titleMenuItems({ onScanTitle: () => void titleScan.run(d()), onScan: () => void scan.run(d()) })}
            />
            <Show when={d().kind === "movie"}>
              <div class="title-body">
                <section class="title-section title-files-section">
                  <div class="title-section-head">
                    <h2>{t("title.files")}</h2>
                    <span>{t("title.versions", { count: (d().files ?? []).length, n: (d().files ?? []).length })}</span>
                  </div>
                  <TitleFiles files={d().files ?? []} wanted={d().subtitleLanguages ?? []} actions={subs.actions()} busy={subs.busy()} />
                </section>
                <Details item={d()} />
              </div>
            </Show>
            <Show when={d().kind === "series"}>
              <Seasons seasons={d().seasons ?? []} wanted={d().subtitleLanguages ?? []} actions={subs.actions()} busy={subs.busy()} numbers={numbers} />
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
