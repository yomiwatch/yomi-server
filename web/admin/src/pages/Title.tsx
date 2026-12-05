// The title detail page (/titles/:id): header with backdrop, poster, title,
// year, age rating, overview and a ⋯ menu (Edit title, Scan library), then
// the files of a movie, or the seasons and episodes of a series (a
// collapsible section per season, season 0 as "Specials" last).
import { A, useParams } from "@solidjs/router";
import { createEffect, createSignal, For, on, Show } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { Library, TitleDetail, TitleEpisode, TitleSeason } from "../api/types";
import ErrorText from "../components/ErrorText";
import LoadError from "../components/LoadError";
import { titleMenuItems } from "../components/MediaGrid";
import MenuButton from "../components/MenuButton";
import PageLoading from "../components/PageLoading";
import TitleFiles from "../components/TitleFiles";
import EditTitleDialog from "../dialogs/EditTitleDialog";
import { libraryNamer } from "../events";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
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

  const scan = createAction(async (d: TitleDetail) => {
    try {
      await api("POST", `/libraries/${d.libraryId}/scan`);
    } catch (e) {
      // Already scanning is as good as started.
      if (!(e instanceof ApiError && e.code === "library_scanning")) throw e;
    }
    setNotice(t("media.scanStarted", { library: libraryNamer(libraries())(d.libraryId) }));
  });

  const notFound = () => error()?.code === "item_not_found";
  const nav = () => (item()?.kind === "series" ? "series" : "movies");
  const backKind = () => (item()?.kind === "series" ? "series" : "movie");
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
            <A class="title-back" href={backKind() === "series" ? "/series" : "/movies"}>
              {t(`title.back.${backKind()}`)}
            </A>
            <header class="title-header">
              <Show when={d().backdrop}>
                <img class="title-backdrop" src={`${d().backdrop}?w=1280`} alt="" />
              </Show>
              <div class="title-header-body">
                <Show when={d().poster}>
                  <img class="title-poster" src={`${d().poster}?w=300`} alt="" />
                </Show>
                <div class="title-header-text">
                  <h1>{d().title}</h1>
                  <p class="title-facts">
                    {[d().year ? String(d().year) : "", d().rating !== null ? (ratingLabel(ratingSystem(), d().rating!)?.label ?? t("editTitle.rating.age", { age: d().rating! })) : ""]
                      .filter(Boolean)
                      .join(" · ")}
                  </p>
                  <Show when={d().overview}>
                    <p class="title-overview">{d().overview}</p>
                  </Show>
                </div>
                <MenuButton
                  class="title-menu"
                  label={t("media.options", { title: d().title })}
                  icon="more"
                  ariaLabel={t("media.options", { title: d().title })}
                  items={titleMenuItems({ onEdit: () => setEditing(d()), onScan: () => void scan.run(d()) })}
                />
              </div>
            </header>
            <Show when={d().kind === "movie"}>
              <section class="title-section">
                <h2>{t("title.files")}</h2>
                <TitleFiles files={d().files ?? []} />
              </section>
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
