import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it } from "vitest";
import type { TitleEpisode, TitleSeason } from "../api/types";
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
  it("shows every language chip when there are 3 or fewer", () => {
    render(() => <EpisodeList season={season(["nl", "en", "de"])} wanted={["nl", "en"]} />);
    expect(chips()).toHaveLength(3);
    expect(screen.queryByLabelText(/^Also:/)).toBeNull();
  });

  it("shows 3 chips and a +3 button for 2 wanted and 4 other languages", () => {
    render(() => <EpisodeList season={season(["nl", "en", "de", "fr", "es", "it"])} wanted={["nl", "en"]} />);
    const all = chips();
    expect(all).toHaveLength(4);
    expect(all[2].textContent).toBe("DE");
    const more = screen.getByLabelText("Also: FR, ES, IT");
    expect(more).toBe(all[3]);
    expect(more.textContent).toBe("+3");
    expect(more.getAttribute("title")).toBe("Also: FR, ES, IT");
    expect(more.tagName).toBe("BUTTON");
  });

  it("expands the hidden languages with the +N button and folds them again", () => {
    render(() => <EpisodeList season={season(["nl", "en", "de", "fr", "es", "it"])} wanted={["nl", "en"]} />);
    const texts = () => chips().map((c) => c.textContent);
    fireEvent.click(screen.getByRole("button", { name: "Also: FR, ES, IT" }));
    expect(texts().slice(2)).toEqual(["DE", "FR", "ES", "IT", "Show fewer"]);
    fireEvent.click(screen.getByRole("button", { name: "Show fewer" }));
    expect(texts().slice(2)).toEqual(["DE", "+3"]);
  });
});
