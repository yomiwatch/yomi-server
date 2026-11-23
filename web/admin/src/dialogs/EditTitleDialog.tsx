// "Edit title" (canvas "BeheerTitelBewerken"): match a movie or series with
// TMDB by hand and set its age rating. The TMDB search is pre-filled with
// the item's suggested query and year (the title for an item from
// GET /items/{id}) and runs 400 ms after typing stops, or with Search; the
// kind is the item's. Picking a result only chooses it: Save sends what
// changed, POST /items/{id}/assign first, then PUT /items/{id}/rating.
// The search is open from the start for an unrecognised item, else behind
// "Search for a match" / "Change match". Closing it with a picked match or
// rating that is not saved asks first. The ratings carry the rating
// country's labels once loaded (see ratings.ts), else plain ages.
// Mount it per item (it reads the item once) while it should be open.
import { A } from "@solidjs/router";
import { createSignal, For, onCleanup, onMount, Show } from "solid-js";
import { api, toApiError, type ApiError } from "../api/client";
import type { Item, Rating, TmdbResult, UnmatchedItem } from "../api/types";
import Button from "../components/Button";
import Dialog from "../components/Dialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Icon from "../components/Icon";
import Select from "../components/Select";
import Spinner from "../components/Spinner";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { currentRatingSystem, ratingAges, ratingLabel } from "../ratings";

/** Typing pause before the search runs. */
export const searchDebounceMs = 400;
/** At most this many results are shown. */
export const maxResults = 20;

/** The ratings offered while the rating system is unknown. */
const fallbackRatings: Rating[] = [0, 6, 9, 12, 14, 16, 18];

/**
 * "PG-13 · 13 years" / "G · all ages"; just "12 years" / "All ages" without
 * a label or when the label is the age itself. An age without a label of
 * its own gets the nearest lower one.
 */
function ratingText(age: number): string {
  const l = ratingLabel(currentRatingSystem(), age);
  if (!l || l.label === String(age)) return age === 0 ? t("editTitle.rating.allAges") : t("editTitle.rating.age", { age });
  return age === 0 ? t("editTitle.rating.levelAllAges", { label: l.label }) : t("editTitle.rating.level", { label: l.label, age });
}

export interface EditTitleDialogProps {
  item: Item | UnmatchedItem;
  onClose(): void;
  /** Something was saved (also when a later part of Save failed): refresh the lists. */
  onChanged(): void;
}

/** An API error, with a link to Settings when TMDB has no key. */
export function TmdbErrorText(props: { error: ApiError | undefined; text?: (e: ApiError) => string }) {
  return (
    <Show when={props.error}>
      {(e) => (
        <div class="tmdb-error">
          <ErrorText>{props.text ? props.text(e()) : errorText(e())}</ErrorText>
          <Show when={e().code === "tmdb_no_key"}>
            <A href="/settings" class="tmdb-error-link">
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
  const item = props.item;
  const suggested = "suggestedQuery" in item;
  const [query, setQuery] = createSignal(suggested ? item.suggestedQuery : item.title);
  const [year, setYear] = createSignal(yearText(suggested ? item.suggestedYear : item.year));
  const [yearError, setYearError] = createSignal<string>();
  const [searchOpen, setSearchOpen] = createSignal(item.status === "unrecognized");
  const [results, setResults] = createSignal<TmdbResult[]>();
  const [searching, setSearching] = createSignal(false);
  const [searchError, setSearchError] = createSignal<ApiError>();
  const [picked, setPicked] = createSignal<TmdbResult>();
  // The TMDB match on the server (changes after a successful assign).
  const [tmdbId, setTmdbId] = createSignal(item.tmdbId);
  const initialRating = item.rating === null ? "" : String(item.rating);
  const [rating, setRating] = createSignal(initialRating);
  let queryInput: HTMLInputElement | undefined;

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

  function openSearch() {
    setSearchOpen(true);
    queryInput?.focus();
    void search();
  }

  onMount(() => {
    if (searchOpen()) void search();
  });

  // Save: what is still to be sent. A part that succeeded is not sent again
  // when Save is retried after a later part failed.
  const [assigned, setAssigned] = createSignal<number>();
  const [savedRating, setSavedRating] = createSignal(initialRating);
  let changed = false;
  // The step of Save that failed last; with a saved match, a failed rating
  // says so in its error.
  let failedStep: "assign" | "rating" = "assign";

  const save = createAction(async () => {
    try {
      failedStep = "assign";
      const p = picked();
      if (p && p.tmdbId !== assigned()) {
        await api("POST", `/items/${item.id}/assign`, { tmdbId: p.tmdbId });
        setAssigned(p.tmdbId);
        setTmdbId(p.tmdbId);
        changed = true;
      }
      const r = rating();
      failedStep = "rating";
      if (r !== savedRating()) {
        await api<Item>("PUT", `/items/${item.id}/rating`, { rating: r === "" ? null : Number(r) });
        setSavedRating(r);
        changed = true;
      }
    } finally {
      if (changed) props.onChanged();
    }
    return true;
  });

  async function submit() {
    if (await save.run()) props.onClose();
  }

  // A picked match or rating that Save would still send (typing a search
  // is not input worth keeping).
  const dirty = () => {
    const p = picked();
    return (p !== undefined && p.tmdbId !== assigned()) || rating() !== savedRating();
  };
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
          <Show when={picked()?.posterUrl} fallback={<Icon name={item.kind === "series" ? "series" : "film"} size={28} strokeWidth={1.8} />}>
            {(url) => <img src={url()} alt="" />}
          </Show>
        </div>
        <div class="title-head-text">
          <span class="title-head-name">{shownTitle()}</span>
          <code class="title-head-path">{item.path}</code>
          <span class="title-head-status">
            {tmdbId() === null ? t("editTitle.noMatch") : t("editTitle.matched")}
            <Show when={!searchOpen()}>
              {" · "}
              <button type="button" class="link-button" onClick={openSearch}>
                {tmdbId() === null ? t("editTitle.searchMatch") : t("editTitle.changeMatch")}
              </button>
            </Show>
          </span>
        </div>
      </div>

      <Show when={searchOpen()}>
        <div class="tmdb-search">
          <form
            class="tmdb-search-form"
            role="search"
            novalidate
            onSubmit={(e) => {
              e.preventDefault();
              void search();
            }}
          >
            <Field
              ref={queryInput}
              data-autofocus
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

      <TmdbErrorText
        error={save.error()}
        text={(e) =>
          failedStep === "rating" && assigned() !== undefined
            ? t("editTitle.ratingFailedAfterMatch", { reason: errorText(e) })
            : errorText(e)
        }
      />
      {guard.confirm}
    </Dialog>
  );
}
