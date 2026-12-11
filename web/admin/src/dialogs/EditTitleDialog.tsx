// "Edit title": match a movie or series with
// TMDB by hand, set its age rating and whether it is for children. The TMDB search is pre-filled with
// the item's suggested query and year (the title for an item from
// GET /items/{id}) and runs 400 ms after typing stops, or with Search; the
// kind is the item's. Picking a result only chooses it: Save sends what
// changed, POST /items/{id}/assign first, then PUT /items/{id}/rating and
// PUT /items/{id}/kids.
// A movie result that another movie of the library already has as its match
// (inLibrary, from the search with ?item=) asks first: the item becomes a
// version of that movie and is merged into it; the assign answers with the
// surviving id, which the rating and onChanged then use.
// A title without a match (or unrecognized) opens with the search, which runs right away. A
// matched title opens with its match (and a link to it on TMDB): the search
// stays closed, and TMDB is not asked, until "Search for another match". Closing it with a picked match or
// rating that is not saved asks first. The ratings carry the rating
// country's labels once loaded (see ratings.ts), else plain ages.
// Mount it per item (it reads the item once) while it should be open.
import { A } from "@solidjs/router";
import { createSignal, For, onCleanup, onMount, Show } from "solid-js";
import { api, toApiError, type ApiError } from "../api/client";
import type { AssignResult, Item, Rating, TmdbResult, UnmatchedItem } from "../api/types";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import Dialog from "../components/Dialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Icon from "../components/Icon";
import Select from "../components/Select";
import Spinner from "../components/Spinner";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { currentRatingSystem, ratingAges, ratingLabel, useRatingSystem } from "../ratings";

/** Typing pause before the search runs. */
export const searchDebounceMs = 400;
/** At most this many results are shown. */
export const maxResults = 20;

/** The ratings offered while the rating system is unknown. */
const fallbackRatings: Rating[] = [0, 6, 9, 12, 14, 16, 18];

/**
 * "PG-13 (13 years)" / "G (all ages)"; just "12 years" / "All ages" without
 * a label or when the label is the age itself. An age without a label of
 * its own gets the nearest lower one.
 */
function ratingText(age: number): string {
  const l = ratingLabel(currentRatingSystem(), age);
  if (!l || l.label === String(age)) return age === 0 ? t("editTitle.rating.allAges") : t("editTitle.rating.age", { age });
  return age === 0 ? t("editTitle.rating.levelAllAges", { label: l.label }) : t("editTitle.rating.level", { label: l.label, age });
}

export interface EditTitleDialogProps {
  /** poster: the title's current poster URL ("" or absent when none), shown until a result is picked. */
  item: (Item | UnmatchedItem) & { poster?: string };
  onClose(): void;
  /**
   * Something was saved (also when a later part of Save failed): refresh the
   * lists. itemId is the movie or series that now holds the item: another id
   * when the movie became a version of another movie (and is gone).
   */
  onChanged(itemId: number): void;
}

/** An API error, with a link to Settings when TMDB has no key. */
export function TmdbErrorText(props: { error: ApiError | undefined; text?: (e: ApiError) => string }) {
  return (
    <Show when={props.error}>
      {(e) => (
        <div class="tmdb-error">
          <ErrorText>{props.text ? props.text(e()) : errorText(e())}</ErrorText>
          <Show when={e().code === "tmdb_no_key"}>
            <A href="/settings/metadata" class="tmdb-error-link">
              {t("libraries.openSettings")}
            </A>
          </Show>
        </div>
      )}
    </Show>
  );
}

function yearText(year: number | null): string {
  return year === null ? "" : String(year);
}

export default function EditTitleDialog(props: EditTitleDialogProps) {
  // The rating labels of the rating country (loaded once, shared).
  useRatingSystem();
  const item = props.item;
  const hint: Partial<UnmatchedItem> = item;
  const suggested = hint.suggestedQuery !== undefined;
  const [query, setQuery] = createSignal(suggested ? hint.suggestedQuery! : item.title);
  const [year, setYear] = createSignal(yearText(suggested ? (hint.suggestedYear ?? null) : item.year));
  const [yearError, setYearError] = createSignal<string>();
  const [results, setResults] = createSignal<TmdbResult[]>();
  const [searching, setSearching] = createSignal(false);
  const [searchError, setSearchError] = createSignal<ApiError>();
  const [picked, setPicked] = createSignal<TmdbResult>();
  // The TMDB match on the server (changes after a successful assign).
  const [tmdbId, setTmdbId] = createSignal(item.tmdbId);
  const initialRating = item.rating === null ? "" : String(item.rating);
  const [rating, setRating] = createSignal(initialRating);
  // For children: "" by its genres, "yes" or "no" by hand.
  const initialKids = item.kidsOverride === true ? "yes" : item.kidsOverride === false ? "no" : "";
  const [kids, setKids] = createSignal(initialKids);
  // The search is open from the start only for a title without a match (or
  // whose file name was not understood).
  const [searchOpen, setSearchOpen] = createSignal(item.tmdbId === null || item.status === "unrecognized");

  /** The picked result's poster; before a pick, the title's current one. */
  const posterUrl = () => {
    const p = picked();
    if (p) return p.posterUrl ?? undefined;
    return item.poster ? `${item.poster}?w=120` : undefined;
  };

  let timer: ReturnType<typeof setTimeout> | undefined;
  // Only the answer to the latest search counts.
  let seq = 0;

  function cancelTimer() {
    if (timer !== undefined) clearTimeout(timer);
    timer = undefined;
  }

  onCleanup(() => {
    cancelTimer();
    seq++;
  });

  /** The year to search with: a number, null (none) or undefined (invalid). */
  function searchYear(): number | null | undefined {
    const y = year().trim();
    if (y === "") return null;
    const n = Number(y);
    return /^\d{4}$/.test(y) && n >= 1870 && n <= 2100 ? n : undefined;
  }

  async function search() {
    cancelTimer();
    const q = query().trim();
    const y = searchYear();
    if (y === undefined) {
      // Drop an answer still on its way: it is for another search.
      seq++;
      setSearching(false);
      setYearError(t("editTitle.yearInvalid"));
      return;
    }
    setYearError(undefined);
    if (q === "") {
      seq++;
      setResults(undefined);
      setSearching(false);
      return;
    }
    const n = ++seq;
    setSearching(true);
    setSearchError(undefined);
    let path = `/tmdb/search?kind=${item.kind}&q=${encodeURIComponent(q.slice(0, 200))}`;
    if (y !== null) path += `&year=${y}`;
    if (item.kind === "movie") path += `&item=${item.id}`;
    try {
      const found = await api<TmdbResult[]>("GET", path);
      if (n === seq) setResults((found ?? []).slice(0, maxResults));
    } catch (e) {
      if (n === seq) setSearchError(toApiError(e));
    } finally {
      if (n === seq) setSearching(false);
    }
  }

  function searchSoon() {
    cancelTimer();
    timer = setTimeout(() => void search(), searchDebounceMs);
  }

  onMount(() => {
    if (searchOpen()) void search();
  });

  let searchForm: HTMLFormElement | undefined;
  function openSearch() {
    setSearchOpen(true);
    void search();
    queueMicrotask(() => searchForm?.querySelector<HTMLInputElement>(".tmdb-search-query input")?.focus());
  }

  /** The title's match on themoviedb.org. */
  const tmdbUrl = () => {
    const id = tmdbId();
    return id === null ? undefined : `https://www.themoviedb.org/${item.kind === "series" ? "tv" : "movie"}/${id}`;
  };

  // Save: what is still to be sent. A part that succeeded is not sent again
  // when Save is retried after a later part failed.
  const [assigned, setAssigned] = createSignal<number>();
  const [savedRating, setSavedRating] = createSignal(initialRating);
  const [savedKids, setSavedKids] = createSignal(initialKids);
  // The item's id on the server: the surviving movie's after a merge.
  const [target, setTarget] = createSignal(item.id);
  // The movie the picked match would make the item a version of, while
  // that question is open.
  const [versionOf, setVersionOf] = createSignal<NonNullable<TmdbResult["inLibrary"]>>();
  let changed = false;
  // The step of Save that failed last; with a saved match, a failed rating
  // says so in its error.
  let failedStep: "assign" | "rating" | "kids" = "assign";

  const save = createAction(async () => {
    try {
      failedStep = "assign";
      const p = picked();
      if (p && p.tmdbId !== assigned()) {
        const res = await api<AssignResult>("POST", `/items/${item.id}/assign`, { tmdbId: p.tmdbId });
        setAssigned(p.tmdbId);
        setTmdbId(p.tmdbId);
        if (res?.itemId) setTarget(res.itemId);
        changed = true;
      }
      const r = rating();
      failedStep = "rating";
      if (r !== savedRating()) {
        await api<Item>("PUT", `/items/${target()}/rating`, { rating: r === "" ? null : Number(r) });
        setSavedRating(r);
        changed = true;
      }
      const k = kids();
      failedStep = "kids";
      if (k !== savedKids()) {
        await api<Item>("PUT", `/items/${target()}/kids`, { kidsOverride: k === "" ? null : k === "yes" });
        setSavedKids(k);
        changed = true;
      }
    } finally {
      if (changed) props.onChanged(target());
    }
    return true;
  });

  async function submit() {
    const p = picked();
    if (p?.inLibrary && p.tmdbId !== assigned() && versionOf() === undefined) {
      setVersionOf(p.inLibrary);
      return;
    }
    setVersionOf(undefined);
    if (await save.run()) props.onClose();
  }

  const versionText = () => {
    const v = versionOf();
    if (!v) return "";
    const title = v.year === null ? v.title : t("libraries.titleYear", { title: v.title, year: v.year });
    return t("editTitle.versionMessage", { title });
  };

  // A picked match or rating that Save would still send (typing a search
  // is not input worth keeping).
  const dirty = () => {
    const p = picked();
    return (p !== undefined && p.tmdbId !== assigned()) || rating() !== savedRating() || kids() !== savedKids();
  };
  const kidsOptions = () => [
    { value: "", label: t(item.kidsByGenre ? "editTitle.kids.autoYes" : "editTitle.kids.autoNo") },
    { value: "yes", label: t("editTitle.kids.yes") },
    { value: "no", label: t("editTitle.kids.no") },
  ];
  const guard = createDiscardGuard(dirty, () => props.onClose());

  // The system's ratings, plus the item's own when it has no label of its own.
  const ratingChoices = () => {
    const system = currentRatingSystem();
    const ages = system ? ratingAges(system) : fallbackRatings;
    const own = item.rating;
    return own !== null && !ages.includes(own) ? [...ages, own].sort((a, b) => a - b) : ages;
  };

  // "" sends null: no rating, or for a rating of your own, back to TMDB's.
  // With TMDB's rating in force that would change nothing, so it is left out.
  const ratingOptions = () => [
    ...(item.ratingSource === "tmdb"
      ? []
      : [{ value: "", label: item.ratingSource === "manual" ? t("editTitle.rating.clear") : t("editTitle.rating.none") }]),
    ...ratingChoices().map((r) => ({ value: String(r), label: ratingText(r) })),
  ];

  const sourceText = () =>
    item.ratingSource === "manual" ? t("editTitle.sourceManual") : item.ratingSource === "tmdb" ? t("editTitle.sourceTmdb") : undefined;

  const shownTitle = () => {
    const p = picked();
    const title = p ? p.title : item.title;
    const y = p ? p.year : item.year;
    return y === null ? title : t("libraries.titleYear", { title, year: y });
  };

  return (
    <Dialog
      open
      title={t("editTitle.title")}
      class="dialog-wide"
      onClose={guard.close}
      footer={
        <>
          <Button variant="secondary" onClick={guard.close}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" busy={save.pending()} onClick={() => void submit()}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <div class="title-head">
        <div class="poster" aria-hidden="true">
          <Show when={posterUrl()} fallback={<Icon name={item.kind === "series" ? "series" : "film"} size={28} strokeWidth={1.8} />}>
            {(url) => <img src={url()} alt="" />}
          </Show>
        </div>
        <div class="title-head-text">
          <span class="title-head-name">{shownTitle()}</span>
          <code class="title-head-path">{item.path}</code>
          <span class="title-head-status meta">
            <span>{tmdbId() === null ? t("editTitle.noMatch") : t("editTitle.matched")}</span>
            <Show when={tmdbUrl()}>
              {(url) => (
                <a class="title-head-tmdb" href={url()} target="_blank" rel="noopener noreferrer">
                  {t("editTitle.viewOnTmdb")}
                </a>
              )}
            </Show>
          </span>
        </div>
      </div>

      <Show
        when={searchOpen()}
        fallback={
          <div>
            <Button variant="secondary" size="sm" onClick={openSearch}>
              {t("editTitle.searchAnother")}
            </Button>
          </div>
        }
      >
        <div class="tmdb-search">
          <form
            ref={searchForm}
            class="tmdb-search-form"
            role="search"
            novalidate
            onSubmit={(e) => {
              e.preventDefault();
              void search();
            }}
          >
            <Field
              data-autofocus={item.status === "unrecognized" ? true : undefined}
              class="tmdb-search-query"
              label={t("editTitle.query")}
              value={query()}
              maxlength={200}
              autocomplete="off"
              onInput={(e) => {
                setQuery(e.currentTarget.value);
                searchSoon();
              }}
            />
            <Field
              class="tmdb-search-year"
              label={t("editTitle.year")}
              value={year()}
              inputmode="numeric"
              maxlength={4}
              autocomplete="off"
              error={yearError()}
              onInput={(e) => {
                setYear(e.currentTarget.value);
                searchSoon();
              }}
            />
            <Button type="submit" class="tmdb-search-button" busy={searching()}>
              {t("editTitle.search")}
            </Button>
          </form>

          <TmdbErrorText error={searchError()} />
          <Show when={results()}>
            {(list) => (
              <Show when={list().length > 0} fallback={<p class="tmdb-empty">{t("editTitle.noResults")}</p>}>
                <ul class="tmdb-results" aria-label={t("editTitle.results")}>
                  <For each={list()}>
                    {(r) => (
                      <li>
                        <button
                          type="button"
                          class="tmdb-result"
                          aria-pressed={picked()?.tmdbId === r.tmdbId ? "true" : "false"}
                          onClick={() => setPicked(r)}
                        >
                          <span class="tmdb-result-poster" aria-hidden="true">
                            <Show when={r.posterUrl} fallback={<Icon name={item.kind === "series" ? "series" : "film"} size={20} strokeWidth={1.8} />}>
                              {(url) => <img src={url()} alt="" loading="lazy" />}
                            </Show>
                          </span>
                          <span class="tmdb-result-text">
                            <span class="tmdb-result-title">
                              {r.year === null ? r.title : t("libraries.titleYear", { title: r.title, year: r.year })}
                            </span>
                            <Show when={r.overview}>
                              <span class="tmdb-result-overview">{r.overview}</span>
                            </Show>
                          </span>
                          <Show when={picked()?.tmdbId === r.tmdbId}>
                            <Icon name="checkCircle" class="tmdb-result-check" />
                          </Show>
                        </button>
                      </li>
                    )}
                  </For>
                </ul>
              </Show>
            )}
          </Show>
          <Show when={searching() && !results()}>
            <Spinner label />
          </Show>
        </div>
      </Show>

      <Select
        data-autofocus={item.status === "unrecognized" ? undefined : true}
        label={t("editTitle.rating")}
        options={ratingOptions()}
        value={rating()}
        onChange={setRating}
        hint={[sourceText(), t("editTitle.ratingHint")].filter(Boolean).join(". ")}
      />
      <Select label={t("editTitle.kids")} options={kidsOptions()} value={kids()} onChange={setKids} hint={t("editTitle.kidsHint")} />

      <TmdbErrorText
        error={save.error()}
        text={(e) =>
          failedStep === "rating" && assigned() !== undefined
            ? t("editTitle.ratingFailedAfterMatch", { reason: errorText(e) })
            : errorText(e)
        }
      />
      <ConfirmDialog
        open={versionOf() !== undefined}
        title={t("editTitle.versionTitle")}
        message={versionText()}
        confirmLabel={t("editTitle.versionConfirm")}
        onConfirm={() => void submit()}
        onClose={() => setVersionOf(undefined)}
      />
      {guard.confirm}
    </Dialog>
  );
}
