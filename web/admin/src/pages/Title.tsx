// The title detail page (/titles/:id): the hero (backdrop, poster, title, meta
// line, badges, Edit title and a ⋯ menu), then for a movie its files next to
// a Details list, or the seasons and episodes of a series (a collapsible
// section per season, season 0 as "Specials" last).
import { A, useParams } from "@solidjs/router";
import { createEffect, createSignal, For, on, Show } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { Library, TitleDetail, TitleEpisode, TitleSeason } from "../api/types";
import ErrorText from "../components/ErrorText";
import LoadError from "../components/LoadError";
import { createScanAction, titleMenuItems } from "../components/MediaGrid";
import PageLoading from "../components/PageLoading";
import TitleFiles from "../components/TitleFiles";
import TitleHero from "../components/TitleHero";
import EditTitleDialog from "../dialogs/EditTitleDialog";
import { errorText, t } from "../i18n";
import { longDate } from "../events";
import { qualityLabels, runtimeText } from "../mediaFormat";
import { fetchQuery } from "../queries";
import { ratingLabel, useRatingSystem } from "../ratings";
import { formatDuration, languageShort, mainFile } from "../titleFormat";
import AppPage from "./AppPage";

function episodeLabel(e: TitleEpisode): string {
  return e.episode === null ? e.title : `E${String(e.episode).padStart(2, "0")} ${e.title}`;
}

function subtitleLanguages(e: TitleEpisode): string {
  const langs = [...new Set((mainFile(e.files)?.subtitles ?? []).map((s) => (s.language ? languageShort(s.language) : "")).filter(Boolean))];
  return langs.length > 0 ? langs.join(", ") : "–";
}

function Episode(props: { episode: TitleEpisode }) {
  const duration = () => {
    const s = mainFile(props.episode.files)?.durationS ?? 0;
    return s > 0 ? formatDuration(s) : "";
  };
  return (
    <li>
      <details class="title-episode">
        <summary>
          <span class="title-episode-name">{episodeLabel(props.episode)}</span>
          <span class="title-episode-runtime">{duration()}</span>
          <span class="title-episode-subs">{subtitleLanguages(props.episode)}</span>
        </summary>
        <TitleFiles files={props.episode.files} />
      </details>
    </li>
  );
}

function Season(props: { season: TitleSeason; open: boolean }) {
  const name = () => (props.season.season === 0 ? t("title.specials") : t("title.season", { n: props.season.season }));
  const count = () => props.season.episodes.length;
  return (
    <details class="title-season" open={props.open}>
      <summary>{`${name()} · ${t("title.episodeCount", { count: count(), n: count() })}`}</summary>
      <ul class="title-episodes">
        <For each={props.season.episodes}>{(e) => <Episode episode={e} />}</For>
      </ul>
    </details>
  );
}

function tmdbUrl(d: TitleDetail): string {
  return `https://www.themoviedb.org/${d.kind === "series" ? "tv" : "movie"}/${d.tmdbId}`;
}

/** The "Details" list next to the files: TMDB match, age, library, added. */
function Details(props: { item: TitleDetail }) {
  const d = () => props.item;
  const age = () => {
    if (d().rating === null) return "–";
    const text = t("editTitle.rating.age", { age: d().rating! });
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

  const notFound = () => error()?.code === "item_not_found";
  const nav = () => (item()?.kind === "series" ? "series" : "movies");
  const ageBadge = (d: TitleDetail) =>
    d.rating === null ? [] : [ratingLabel(ratingSystem(), d.rating)?.label ?? String(d.rating)];
  const heroMeta = (d: TitleDetail) => {
    const parts = [t(`title.kind.${d.kind}`), d.year ? String(d.year) : ""];
    if (d.kind === "series") {
      const regular = (d.seasons ?? []).filter((x) => x.season > 0);
      const episodes = regular.reduce((n, x) => n + x.episodes.length, 0);
      parts.push(t("title.seasonCount", { count: regular.length, n: regular.length }), t("title.episodeCount", { count: episodes, n: episodes }));
    } else if (d.durationS > 0) {
      parts.push(runtimeText(d.durationS));
    }
    return parts.filter(Boolean);
  };
  const heroBadges = (d: TitleDetail) =>
    d.kind === "series" ? ageBadge(d) : [...ageBadge(d), ...qualityLabels(mainFile(d.files ?? [])?.video ?? null)];
  const firstRegular = (d: TitleDetail) => (d.seasons ?? []).find((s) => s.season > 0)?.id;

  return (
    <AppPage nav={nav()}>
      <Show when={notice()}>{(n) => <p class="media-notice" role="status">{n()}</p>}</Show>
      <ErrorText>{scan.error() ? errorText(scan.error()!) : undefined}</ErrorText>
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
              menu={titleMenuItems({ onEdit: () => setEditing(d()), onScan: () => void scan.run(d()) })}
            />
            <Show when={d().kind === "movie"}>
              <div class="title-body">
                <section class="title-section title-files-section">
                  <div class="title-section-head">
                    <h2>{t("title.files")}</h2>
                    <span>{t("title.versions", { count: (d().files ?? []).length, n: (d().files ?? []).length })}</span>
                  </div>
                  <TitleFiles files={d().files ?? []} />
                </section>
                <Details item={d()} />
              </div>
            </Show>
            <Show when={d().kind === "series"}>
              <section class="title-section">
                <For each={d().seasons ?? []}>{(s) => <Season season={s} open={s.id === firstRegular(d())} />}</For>
              </section>
            </Show>
          </>
        )}
      </Show>
      <Show when={editing()} keyed>
        {(d) => <EditTitleDialog item={d} onClose={() => setEditing(undefined)} onChanged={() => setReload((n) => n + 1)} />}
      </Show>
    </AppPage>
  );
}
