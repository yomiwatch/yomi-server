import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TitleEpisode, TitleSeason } from "../api/types";
import type { SubtitleActions } from "../subtitleActions";
import EpisodeList from "./EpisodeList";

afterEach(cleanup);

function season(langs: string[]): TitleSeason {
  const episode: TitleEpisode = {
    id: 1, episode: 1, title: "Pilot", still: "", status: "ok", durationS: 3600, addedAt: 1_800_000_000, subtitleStatus: { nl: "ok", en: "ok" },
    files: [
      {
        id: 1, path: "/m/e1.mkv", size: 1, playable: true, problem: "", durationS: 3600, videoCodec: "h264", container: "matroska", video: null, audio: [],
        subtitles: langs.map((language, index) => ({ index, codec: "subrip", language, image: false, default: false, forced: false })),
        subtitleFiles: [], subtitleJobs: [],
      },
    ],
  };
  return { season: 1, episodes: [episode] } as unknown as TitleSeason;
}

const chips = () => [...document.querySelectorAll(".title-episode-subs .media-lang")];

describe("EpisodeList row", () => {
  it("shows every language chip when there are 2 or fewer", () => {
    render(() => <EpisodeList season={season(["nl", "en"])} wanted={["nl", "en"]} />);
    expect(chips()).toHaveLength(2);
    expect(screen.queryByLabelText(/^Also:/)).toBeNull();
  });

  it("shows 2 chips and a +4 button for 2 wanted and 4 other languages", () => {
    render(() => <EpisodeList season={season(["nl", "en", "de", "fr", "es", "it"])} wanted={["nl", "en"]} />);
    const all = chips();
    expect(all).toHaveLength(3);
    const more = screen.getByLabelText("Also: DE, FR, ES, IT");
    expect(more).toBe(all[2]);
    expect(more.textContent).toBe("+4");
    expect(more.getAttribute("title")).toBe("Also: DE, FR, ES, IT");
    expect(more.tagName).toBe("BUTTON");
  });

  it("never hides a wanted language", () => {
    render(() => <EpisodeList season={season(["nl", "en", "de", "fr"])} wanted={["nl", "en", "de"]} />);
    expect(chips().map((c) => c.textContent?.slice(0, 2))).toEqual(["NL", "EN", "DE", "+1"]);
  });

  it("expands the hidden languages with the +N button and folds them again", () => {
    render(() => <EpisodeList season={season(["nl", "en", "de", "fr", "es", "it"])} wanted={["nl", "en"]} />);
    const texts = () => chips().map((c) => c.textContent);
    fireEvent.click(screen.getByRole("button", { name: "Also: DE, FR, ES, IT" }));
    expect(texts().slice(2)).toEqual(["DE", "FR", "ES", "IT", "Show fewer"]);
    fireEvent.click(screen.getByRole("button", { name: "Show fewer" }));
    expect(texts().slice(2)).toEqual(["+4"]);
  });
});

describe("EpisodeList facts", () => {
  it("shows the episode code apart from the title, without a separator character", () => {
    render(() => <EpisodeList season={season([])} wanted={[]} />);
    const name = document.querySelector(".title-episode-name")!;
    expect(name.querySelector(".title-episode-code")!.textContent).toBe("E1");
    // Screen readers hear "E1, Pilot".
    expect(name.textContent).toBe("E1, Pilot");
  });

  it("lists the tracks of the open file one per line, a forced subtitle with a badge", () => {
    const s = season(["en"]);
    const f = s.episodes[0].files[0];
    f.subtitles[0].forced = true;
    f.audio = [{ index: 1, codec: "eac3", language: "eng", channels: 6, default: true }] as typeof f.audio;
    render(() => <EpisodeList season={s} wanted={[]} />);
    fireEvent.click(screen.getByRole("button", { name: /Pilot/ }));
    const lines = [...document.querySelectorAll(".title-facts-list li")];
    expect(lines.map((l) => [...l.querySelectorAll(".meta-item")].map((i) => i.firstChild?.textContent))).toEqual([
      ["English", "E-AC-3 5.1"],
      ["English", "SRT", "Forced"],
    ]);
    expect(lines[1].querySelector(".badge")!.textContent).toBe("Forced");
    expect(screen.getByText("Duration and size")).toBeTruthy();
  });
});

describe("EpisodeList menu", () => {
  const menu = () => screen.queryByRole("button", { name: "Options for E1, Pilot" });

  it("has no menu without subtitle or number actions", () => {
    render(() => <EpisodeList season={season([])} wanted={[]} />);
    expect(menu()).toBeNull();
  });

  it("sets the number for the episode in its season", () => {
    const set = vi.fn();
    const clear = vi.fn();
    render(() => <EpisodeList season={season([])} wanted={[]} numbers={{ set, clear }} />);
    fireEvent.click(menu()!);
    expect(screen.getAllByRole("menuitem").map((m) => m.textContent)).toEqual(["Set episode number…"]);
    fireEvent.click(screen.getByRole("menuitem", { name: "Set episode number…" }));
    expect(set).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }), 1);
    expect(clear).not.toHaveBeenCalled();
  });

  it("offers the file name's number after subtitles for a number set by hand", () => {
    const s = season([]);
    s.episodes[0].numberSet = true;
    const clear = vi.fn();
    const search = vi.fn();
    render(() => <EpisodeList season={s} wanted={[]} actions={{ search } as unknown as SubtitleActions} numbers={{ set: vi.fn(), clear }} />);
    fireEvent.click(menu()!);
    expect(screen.getAllByRole("menuitem").map((m) => m.textContent)).toEqual(["Search subtitles", "Set episode number…", "Use number from file name"]);
    fireEvent.click(screen.getByRole("menuitem", { name: "Use number from file name" }));
    expect(clear).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }));
    expect(screen.getByText("set by hand")).toBeTruthy();
  });
});
