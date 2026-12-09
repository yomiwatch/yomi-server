import { afterEach, describe, expect, it } from "vitest";
import type { SubtitleFile, TitleDetail, TitleEpisode, TitleFile } from "./api/types";
import { setLang } from "./i18n";
import { subtitleResult } from "./subtitleResult";

afterEach(() => setLang("en"));

const sub = (id: number, language: string, status: SubtitleFile["status"] = "in_sync"): SubtitleFile => ({
  id, language, forced: false, kind: "download", status, correction: null, score: null,
});
const file = (id: number, subtitleFiles: SubtitleFile[] = [], jobs: TitleFile["subtitleJobs"] = []): TitleFile => ({
  id, path: `/m/${id}.mkv`, size: 1, playable: true, problem: "", durationS: 1, videoCodec: "h264", container: "matroska",
  video: null, audio: [], subtitles: [], subtitleFiles, subtitleJobs: jobs,
});
const ep = (id: number, f: TitleFile): TitleEpisode =>
  ({ id, episode: id, title: "", still: "", status: "ok", files: [f], durationS: 1, addedAt: 0 }) as TitleEpisode;
const series = (e1: TitleFile, e2: TitleFile, e3: TitleFile): TitleDetail =>
  ({
    id: 1, kind: "series", title: "Show", subtitleLanguages: ["nl", "en"],
    seasons: [
      { id: 10, season: 1, episodes: [ep(101, e1), ep(102, e2)] },
      { id: 20, season: 2, episodes: [ep(201, e3)] },
    ],
  }) as unknown as TitleDetail;

describe("subtitleResult", () => {
  const before = series(file(1), file(2), file(3));

  it("counts new subtitles per language over the series", () => {
    const after = series(file(1, [sub(5, "nl"), sub(6, "en")]), file(2, [sub(7, "nl")]), file(3));
    expect(subtitleResult(before, after, { itemId: 1 }, false)).toEqual({ text: "Found: Dutch (2) and English.", tone: "ok" });
  });

  it("looks only at the searched season or episode", () => {
    const after = series(file(1, [sub(5, "nl")]), file(2), file(3, [sub(8, "en")]));
    expect(subtitleResult(before, after, { itemId: 20 }, false).text).toBe("Found: English.");
    expect(subtitleResult(before, after, { itemId: 102 }, false).text).toMatch(/^No new subtitles found/);
  });

  it("says when a new one is not checked yet, and leaves rejected ones out", () => {
    const after = series(file(1, [sub(5, "nl", "unchecked"), sub(6, "en", "rejected")]), file(2), file(3));
    expect(subtitleResult(before, after, { itemId: 101 }, false).text).toBe("Found: Dutch. Not checked against the audio yet.");
  });

  it("gives the worker's reason per missing language", () => {
    const jobs = [{ language: "nl", lastResult: "no_match", nextTry: 0 }];
    const after = series(file(1, [sub(5, "en")], jobs), file(2), file(3));
    const b = series(file(1, [sub(5, "en")]), file(2), file(3));
    expect(subtitleResult(b, after, { itemId: 101 }, false).text).toBe("No new subtitles found (Dutch: nothing that fits).");
  });

  it("says when every wanted language is there already", () => {
    const full = file(1, [sub(5, "nl"), sub(6, "en")]);
    const d = series(full, file(2), file(3));
    expect(subtitleResult(d, d, { itemId: 101 }, false)).toEqual({ text: "Every wanted subtitle is there already.", tone: "plain" });
  });

  it("finds the file of a rejected subtitle (Try another)", () => {
    const b = series(file(1, [sub(5, "nl")]), file(2), file(3));
    const after = series(file(1, [sub(5, "nl", "rejected"), sub(9, "nl")]), file(2), file(3));
    expect(subtitleResult(b, after, { subtitleId: 5 }, false).text).toBe("Found: Dutch.");
  });

  it("says it is still busy, and speaks Dutch", () => {
    setLang("nl");
    expect(subtitleResult(before, before, { itemId: 1 }, true).text).toMatch(/^Nog bezig op de achtergrond/);
    const after = series(file(1, [sub(5, "nl"), sub(6, "en")]), file(2), file(3));
    expect(subtitleResult(before, after, { itemId: 1 }, false).text).toBe("Gevonden: Nederlands en Engels.");
  });
});
