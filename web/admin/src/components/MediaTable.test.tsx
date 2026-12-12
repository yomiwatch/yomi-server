import { MemoryRouter, Route } from "@solidjs/router";
import { cleanup, fireEvent, render, screen, within } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { BrowseItem } from "../api/types";
import { setLang } from "../i18n";
import { meta } from "../test-meta";
import MediaTable from "./MediaTable";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  setLang("en");
});

function item(id: number, over: Partial<BrowseItem> = {}): BrowseItem {
  return {
    id,
    kind: "movie",
    title: `Film ${id}`,
    year: 2000 + id,
    libraryId: 3,
    path: `/media/films/${id}.mkv`,
    tmdbId: id,
    rating: null,
    ratingSource: null,
    status: "ok",
    poster: "",
    addedAt: 0,
    episodeCount: 0,
    durationS: 0,
    quality: null,
    subtitleLanguages: [],
    seasonCount: 0,
    ...over,
  };
}

function show(kind: "movie" | "series", items: BrowseItem[], onEdit = vi.fn(), onScanTitle = vi.fn(), languages: string[] = []) {
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "Content-Type": "application/json" } }));
  render(() => (
    <MemoryRouter root={() => <MediaTable kind={kind} items={items} languages={languages} onEdit={onEdit} onScanTitle={onScanTitle} />}>
      <Route path="/" component={() => null} />
    </MemoryRouter>
  ));
  return { onEdit, onScanTitle };
}

const headers = () => screen.getAllByRole("columnheader").map((h) => h.textContent);

describe("MediaTable subtitle chips", () => {
  it("shows the state of each wanted language; other languages past 3 fold behind +N", () => {
    show("movie", [item(1, { subtitleLanguages: ["en", "fr"], subtitleStatus: { nl: "ok", en: "pending", de: "none" } })], vi.fn(), vi.fn(), ["nl", "en", "de"]);
    const cell = screen.getByText("NL").closest("td")!;
    const chips = [...cell.querySelectorAll(".media-lang")];
    expect(chips.map((c) => [c.textContent, c.className])).toEqual([
      ["NL (Dutch subtitle, synced)", "media-lang media-lang-ok"],
      ["EN (English subtitle, not checked yet)", "media-lang media-lang-pending"],
      ["DE (No German subtitle)", "media-lang media-lang-none"],
      ["+1", "media-lang media-lang-more"],
    ]);
    expect(chips[0].querySelector("svg")).toBeTruthy();
    expect(chips[1].querySelector("svg")).toBeNull();
  });

  it("follows the configured language order, not the order of the answer", () => {
    show("movie", [item(1, { subtitleStatus: { en: "ok", nl: "none" } })], vi.fn(), vi.fn(), ["nl", "en"]);
    expect([...document.querySelectorAll(".media-lang")].map((c) => c.textContent)).toEqual(["NL (No Dutch subtitle)", "EN (English subtitle, synced)"]);
  });

  it("shows the coverage of a series per language", () => {
    show(
      "series",
      [item(1, { kind: "series", subtitleStatus: { nl: "partial", en: "ok" }, subtitleCoverage: { nl: { ok: 14, pending: 0, total: 16 }, en: { ok: 16, pending: 0, total: 16 } } })],
      vi.fn(),
      vi.fn(),
      ["nl", "en"],
    );
    expect(headers()).toEqual(["Title", "Episodes", "Subtitles", "Age", "Added", "Options"]);
    const chips = [...document.querySelectorAll(".media-lang")];
    expect(chips.map((c) => [c.className, c.textContent])).toEqual([
      ["media-lang media-lang-partial", "NL14/16 (Dutch subtitle in some episodes)"],
      ["media-lang media-lang-ok", "EN16/16 (English subtitle, synced)"],
    ]);
  });

  it("falls back to the embedded languages without a status", () => {
    show("movie", [item(1, { subtitleLanguages: ["en"] })]);
    expect(screen.getByText("EN").className).toBe("media-lang");
  });

  it("shows every chip when there are 2 or fewer", () => {
    show("movie", [item(1, { subtitleLanguages: ["en"] })], vi.fn(), vi.fn(), ["nl"]);
    expect(document.querySelectorAll(".media-lang")).toHaveLength(2);
    expect(screen.queryByRole("button", { name: /^Also:/ })).toBeNull();
  });

  it("folds the other languages past 2 behind a +N button", () => {
    show("movie", [item(1, { subtitleLanguages: ["en", "fr", "de", "es", "it"] })], vi.fn(), vi.fn(), ["nl"]);
    const texts = () => [...document.querySelectorAll(".media-lang")].map((c) => c.textContent);
    expect(texts()).toEqual(["NL (No Dutch subtitle)", "EN", "+4"]);
    const more = screen.getByRole("button", { name: "Also: FR, DE, ES, IT" });
    expect(more.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(more);
    expect(texts()).toEqual(["NL (No Dutch subtitle)", "EN", "FR", "DE", "ES", "IT", "Show fewer"]);
    fireEvent.click(screen.getByRole("button", { name: "Show fewer" }));
    expect(texts()).toEqual(["NL (No Dutch subtitle)", "EN", "+4"]);
  });
});

describe("MediaTable", () => {
  it("has the movie columns", () => {
    show("movie", [item(1)]);
    expect(headers()).toEqual(["Title", "Quality", "Subtitles", "Age", "Added", "Options"]);
  });

  it("has the series columns and the season and episode counts", () => {
    show("series", [item(1, { kind: "series", seasonCount: 2, episodeCount: 16 }), item(2, { kind: "series", seasonCount: 1, episodeCount: 1 })]);
    expect(headers()).toEqual(["Title", "Episodes", "Age", "Added", "Options"]);
    expect(screen.getByText(meta("2 seasons", "16 episodes"))).toBeTruthy();
    expect(screen.getByText(meta("1 season", "1 episode"))).toBeTruthy();
  });

  it("shows a movie row with quality, subtitles, age, added and a link", () => {
    const added = Math.floor(Date.now() / 1000) - 3 * 86_400;
    show("movie", [
      item(7, {
        title: "Dune",
        year: 2021,
        durationS: 9060,
        quality: { width: 3840, height: 2160, hdr: "hdr10" },
        subtitleLanguages: ["eng", "nl"],
        rating: 12,
        addedAt: added,
      }),
    ]);
    const link = screen.getAllByRole("link", { name: /Dune/ })[0];
    expect(link.getAttribute("href")).toBe("/titles/7");
    expect(screen.getByText(meta("2021", "2 h 31 min"))).toBeTruthy();
    expect(screen.getByText("4K")).toBeTruthy();
    expect(screen.getByText("HDR10")).toBeTruthy();
    expect(screen.getByText("EN")).toBeTruthy();
    expect(screen.getByText("NL")).toBeTruthy();
    expect(screen.getByText("12")).toBeTruthy();
    expect(screen.getByText("3 days ago")).toBeTruthy();
  });

  it("shows the file name and a way to match an unrecognized row", () => {
    const { onEdit } = show("movie", [item(8, { title: "film 2019 final", year: null, status: "unrecognized", path: "/media/films/film.2019.final.mkv" })]);
    expect(screen.getByText("film.2019.final.mkv")).toBeTruthy();
    expect(screen.getByText(/Not recognized/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Match yourself" }));
    expect(onEdit).toHaveBeenCalledTimes(1);
  });

  it("shows a dash for the age of an unrecognized row instead of Fill in", () => {
    show("movie", [item(8, { status: "unrecognized", path: "/media/films/x.mkv" })]);
    expect(screen.queryByRole("button", { name: "Fill in" })).toBeNull();
    expect(screen.getAllByText("–").length).toBe(3);
  });

  it("shows a dash without quality or subtitles", () => {
    show("movie", [item(1)]);
    expect(screen.getAllByText("–").length).toBe(2);
  });

  it("opens Edit title from Fill in when the age is missing", () => {
    const { onEdit } = show("movie", [item(1)]);
    fireEvent.click(screen.getByRole("button", { name: "Fill in" }));
    expect(onEdit).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }));
  });

  it("offers Edit and Refresh files in the options menu", () => {
    const { onEdit, onScanTitle } = show("movie", [item(1, { title: "Dune" })]);
    fireEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    const menu = screen.getByRole("menu");
    expect(within(menu).getAllByRole("menuitem").map((m) => m.textContent)).toEqual(["Edit", "Refresh files"]);
    fireEvent.click(within(menu).getByRole("menuitem", { name: "Refresh files" }));
    expect(onScanTitle).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Options for Dune" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Edit" }));
    expect(onEdit).toHaveBeenCalledTimes(1);
  });

  it("speaks Dutch", () => {
    setLang("nl");
    show("movie", [item(1, { title: "Dune" })]);
    expect(headers()).toEqual(["Titel", "Kwaliteit", "Ondertitels", "Leeftijd", "Toegevoegd", "Opties"]);
    expect(screen.getByRole("button", { name: "Invullen" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Opties voor Dune" })).toBeTruthy();
  });
});
