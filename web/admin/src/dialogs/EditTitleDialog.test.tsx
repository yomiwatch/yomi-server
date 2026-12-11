import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route } from "@solidjs/router";
import { createSignal, Show } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, RatingSystem, TmdbResult, UnmatchedItem } from "../api/types";
import { forgetServerInfo } from "../auth";
import { setLang } from "../i18n";
import EditTitleDialog from "./EditTitleDialog";

type Reply = [number, unknown?];

let routes: Record<string, (body: unknown) => Reply>;
let calls: string[];
let bodies: Record<string, unknown>;

const unmatched: UnmatchedItem = {
  id: 12,
  kind: "movie",
  title: "film 2019 final",
  year: null,
  libraryId: 1,
  path: "/media/films/film_2019_final.mkv",
  tmdbId: null,
  rating: null,
  ratingSource: null,
  status: "unrecognized",
  suggestedQuery: "film",
  suggestedYear: 2019,
};

const unrated: Item = {
  id: 20,
  kind: "movie",
  title: "De Noorderlingen",
  year: 1992,
  libraryId: 1,
  path: "/media/films/De Noorderlingen (1992).mkv",
  tmdbId: 9000,
  rating: null,
  ratingSource: null,
  status: "ok",
};

const results: TmdbResult[] = [
  { tmdbId: 550, title: "Fight Club", year: 1999, overview: "An insomniac office worker…", posterUrl: "/admin/api/v1/tmdb/posters/a.jpg" },
  { tmdbId: 551, title: "Film Two", year: 2019, overview: "Another film.", posterUrl: null },
];

const search = "GET /tmdb/search?kind=movie&q=film&year=2019&item=12";

beforeEach(() => {
  calls = [];
  bodies = {};
  routes = {
    "GET /settings": () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true }],
    "GET /rating-systems": () => [200, []],
    [search]: () => [200, results],
    "POST /items/12/assign": () => [200, { itemId: 12 }],
    "PUT /items/12/rating": () => [200, { ...unmatched, tmdbId: 550, rating: 12, ratingSource: "manual", status: "ok" }],
  };
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const key = `${init.method ?? "GET"} ${url.replace("/admin/api/v1", "")}`;
    calls.push(key);
    if (typeof init.body === "string") bodies[key] = JSON.parse(init.body);
    const [code, data] = routes[key]?.(bodies[key]) ?? [404, { error: "not found", code: "not_found" }];
    return new Response(code === 204 ? null : JSON.stringify(data), { status: code, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  setLang("en");
  forgetServerInfo();
});

/** Opens the dialog for item; it goes away when it closes itself. */
function open(item: Item | UnmatchedItem) {
  const onChanged = vi.fn();
  const [shown, setShown] = createSignal(true);
  render(() => (
    <MemoryRouter
      root={() => (
        <Show when={shown()}>
          <EditTitleDialog item={item} onClose={() => setShown(false)} onChanged={onChanged} />
        </Show>
      )}
    >
      <Route path="/" component={() => null} />
    </MemoryRouter>
  ));
  return { onChanged };
}

const gone = () => waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

describe("EditTitleDialog", () => {
  it("matches a title by hand and sets its rating", async () => {
    const user = userEvent.setup();
    const { onChanged } = open(unmatched);
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    expect((within(dialog).getByLabelText("Title") as HTMLInputElement).value).toBe("film");
    expect((within(dialog).getByLabelText("Year (optional)") as HTMLInputElement).value).toBe("2019");
    await waitFor(() => expect(calls).toContain(search));

    const pick = await within(dialog).findByRole("button", { name: /Fight Club/ });
    await user.click(pick);
    expect(pick.getAttribute("aria-pressed")).toBe("true");
    await user.selectOptions(within(dialog).getByLabelText("Age rating"), "12");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(calls).toContain("PUT /items/12/rating"));
    expect(bodies["POST /items/12/assign"]).toEqual({ tmdbId: 550 });
    expect(bodies["PUT /items/12/rating"]).toEqual({ rating: 12 });
    expect(calls.indexOf("POST /items/12/assign")).toBeLessThan(calls.indexOf("PUT /items/12/rating"));
    await gone();
    expect(onChanged).toHaveBeenCalledWith(12);
  });

  it("asks before a match makes the movie a version of another one, and rates the surviving movie", async () => {
    routes[search] = () => [200, [{ ...results[0], inLibrary: { itemId: 5, title: "Fight Club", year: 1999 } }, results[1]]];
    routes["POST /items/12/assign"] = () => [200, { itemId: 5 }];
    routes["PUT /items/5/rating"] = () => [200, { ...unmatched, id: 5, tmdbId: 550, rating: 12, ratingSource: "manual", status: "ok" }];
    const user = userEvent.setup();
    const { onChanged } = open(unmatched);
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await user.click(await within(dialog).findByRole("button", { name: /Fight Club/ }));
    await user.selectOptions(within(dialog).getByLabelText("Age rating"), "12");

    // Cancel: nothing is sent.
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    const confirm = await screen.findByRole("dialog", { name: "Extra version" });
    expect(within(confirm).getByText("This becomes an extra version of Fight Club (1999). Continue?")).toBeTruthy();
    await user.click(within(confirm).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Extra version" })).toBeNull());
    expect(calls).not.toContain("POST /items/12/assign");

    // Continue: the match, then the rating of the movie that holds it now.
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Extra version" })).getByRole("button", { name: "Continue" }));
    await waitFor(() => expect(bodies["PUT /items/5/rating"]).toEqual({ rating: 12 }));
    expect(bodies["POST /items/12/assign"]).toEqual({ tmdbId: 550 });
    expect(calls).not.toContain("PUT /items/12/rating");
    await gone();
    expect(onChanged).toHaveBeenCalledWith(5);
  });

  it("asks in Dutch too", async () => {
    setLang("nl");
    routes[search] = () => [200, [{ ...results[0], inLibrary: { itemId: 5, title: "Fight Club", year: 1999 } }]];
    const user = userEvent.setup();
    open(unmatched);
    const dialog = await screen.findByRole("dialog");
    await user.click(await within(dialog).findByRole("button", { name: /Fight Club/ }));
    await user.click(within(dialog).getByRole("button", { name: "Opslaan" }));
    expect(await screen.findByText("Dit wordt een extra versie van Fight Club (1999). Doorgaan?")).toBeTruthy();
  });

  it("shows tmdb_no_key with a link to Settings", async () => {
    routes[search] = () => [503, { error: "no TMDB key", code: "tmdb_no_key" }];
    open(unmatched);
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    expect(await within(dialog).findByText("There's no TMDB key. Add one under Settings.")).toBeTruthy();
    expect(within(dialog).getByRole("link", { name: "Open Settings" }).getAttribute("href")).toBe("/settings/metadata");
  });

  it("searches again 400 ms after typing", async () => {
    routes["GET /tmdb/search?kind=movie&q=fight&year=2019&item=12"] = () => [200, results.slice(0, 1)];
    const user = userEvent.setup();
    open(unmatched);
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await within(dialog).findByRole("button", { name: /Film Two/ });

    const q = within(dialog).getByLabelText("Title");
    await user.clear(q);
    await user.type(q, "fight");
    expect(calls).not.toContain("GET /tmdb/search?kind=movie&q=fight&year=2019&item=12");
    await waitFor(() => expect(calls).toContain("GET /tmdb/search?kind=movie&q=fight&year=2019&item=12"));
    await waitFor(() => expect(within(dialog).queryByRole("button", { name: /Film Two/ })).toBeNull());
    // Only the full word was searched, not every keystroke.
    expect(calls.filter((c) => c.startsWith("GET /tmdb/search?kind=movie&q=f")).length).toBe(2);
  });

  it("says when nothing was found for an unrecognized title without a suggestion", async () => {
    routes["GET /tmdb/search?kind=movie&q=Old%20Film&item=99"] = () => [200, []];
    open({ ...unrated, id: 99, title: "Old Film", year: null, path: "/media/films/old.mkv", tmdbId: null, status: "unrecognized" });
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    expect(within(dialog).getByText("/media/films/old.mkv")).toBeTruthy();
    expect(await within(dialog).findByText("Nothing found. Try a different title or leave out the year.")).toBeTruthy();
  });

  it("sets the rating of a matched title without matching", async () => {
    routes["PUT /items/20/rating"] = () => [200, { ...unrated, rating: 6, ratingSource: "manual" }];
    routes["GET /tmdb/search?kind=movie&q=De%20Noorderlingen&year=1992&item=20"] = () => [200, []];
    const user = userEvent.setup();
    open(unrated);
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    // A matched title opens without the search: TMDB is not asked.
    expect(within(dialog).queryByLabelText("Title")).toBeNull();
    // The rating has the focus (the title is matched already).
    expect(document.activeElement).toBe(within(dialog).getByLabelText("Age rating"));
    // "Search for another match" opens the search, filled in with its title and year.
    await user.click(within(dialog).getByRole("button", { name: "Search for another match" }));
    expect((within(dialog).getByLabelText("Title") as HTMLInputElement).value).toBe("De Noorderlingen");
    expect((within(dialog).getByLabelText("Year (optional)") as HTMLInputElement).value).toBe("1992");
    await waitFor(() => expect(calls).toContain("GET /tmdb/search?kind=movie&q=De%20Noorderlingen&year=1992&item=20"));
    await user.selectOptions(within(dialog).getByLabelText("Age rating"), "6");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /items/20/rating"]).toEqual({ rating: 6 }));
    expect(calls.some((c) => c.startsWith("POST /items/20/assign"))).toBe(false);
  });

  it("keeps the dialog open when the match saved but the rating failed, and retries only the rating", async () => {
    let ratingReplies = 0;
    routes["PUT /items/12/rating"] = () => {
      ratingReplies++;
      return ratingReplies === 1
        ? [500, { error: "internal error", code: "internal_error" }]
        : [200, { ...unmatched, tmdbId: 550, rating: 12, ratingSource: "manual", status: "ok" }];
    };
    const user = userEvent.setup();
    open(unmatched);
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await user.click(await within(dialog).findByRole("button", { name: /Fight Club/ }));
    await user.selectOptions(within(dialog).getByLabelText("Age rating"), "12");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    expect(await within(dialog).findByText(/^The match was saved, but the age rating could not be saved: /)).toBeTruthy();
    expect(screen.getByRole("dialog", { name: "Edit title" })).toBe(dialog);
    expect(within(dialog).getByText(/Matched with TMDB/)).toBeTruthy();

    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await gone();
    expect(calls.filter((c) => c === "POST /items/12/assign")).toHaveLength(1);
    expect(calls.filter((c) => c === "PUT /items/12/rating")).toHaveLength(2);
  });

  it("labels the age ratings with those of the rating country", async () => {
    const us: RatingSystem = {
      country: "US",
      name: "MPA",
      levels: [
        { label: "G", age: 0 },
        { label: "TV-G", age: 0 },
        { label: "PG", age: 10 },
        { label: "PG-13", age: 13 },
        { label: "R", age: 17 },
      ],
    };
    routes["GET /settings"] = () => [200, { serverName: "Home server", customUrl: "", onboardingDone: true, ratingCountry: "US" }];
    routes["GET /rating-systems"] = () => [200, [us]];
    open({ ...unrated, id: 99, rating: 12, ratingSource: "manual" });
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    const select = within(dialog).getByLabelText("Age rating") as HTMLSelectElement;
    // A stored age without a label of its own (12) gets the nearest lower one.
    await waitFor(() =>
      expect(Array.from(select.options).map((o) => [o.value, o.textContent])).toEqual([
        ["", "None of my own (use TMDB's rating)"],
        ["0", "G / TV-G (all ages)"],
        ["10", "PG (10 years)"],
        ["12", "PG (12 years)"],
        ["13", "PG-13 (13 years)"],
        ["17", "R (17 years)"],
      ]),
    );
    expect(select.value).toBe("12");
  });

  it("shows plain ages while the rating systems are unknown", async () => {
    open({ ...unrated, id: 99 });
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    const select = within(dialog).getByLabelText("Age rating") as HTMLSelectElement;
    expect(Array.from(select.options).map((o) => o.textContent)).toEqual([
      "No rating (hidden from child profiles)",
      "All ages",
      "6 years",
      "9 years",
      "12 years",
      "14 years",
      "16 years",
      "18 years",
    ]);
  });

  it("clears a rating of your own", async () => {
    routes["PUT /items/99/rating"] = () => [200, { ...unrated, id: 99, rating: null, ratingSource: null }];
    const user = userEvent.setup();
    open({ ...unrated, id: 99, rating: 12, ratingSource: "manual" });
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    const select = within(dialog).getByLabelText("Age rating") as HTMLSelectElement;
    expect(select.value).toBe("12");
    await user.selectOptions(select, "");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(bodies["PUT /items/99/rating"]).toEqual({ rating: null }));
  });

  it("asks before discarding a picked match", async () => {
    const user = userEvent.setup();
    open(unmatched);
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    await user.click(await within(dialog).findByRole("button", { name: /Fight Club/ }));
    await user.keyboard("{Escape}");
    const ask = await screen.findByRole("dialog", { name: "Discard changes?" });
    await user.click(within(ask).getByRole("button", { name: "Discard" }));
    await gone();
    expect(calls).not.toContain("POST /items/12/assign");
  });

  it("closes at once when nothing changed", async () => {
    open(unmatched);
    const dialog = await screen.findByRole("dialog", { name: "Edit title" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await gone();
  });
});
