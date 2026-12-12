import { afterEach, describe, expect, it } from "vitest";
import type { SubtitleFile, TitleFile } from "./api/types";
import { setLang } from "./i18n";
import { jobText, correctionText, fileHasGood, ratioText, statusText, subtitleRows, uncheckedWhy } from "./subtitleFormat";

afterEach(() => setLang("en"));

function sub(over: Partial<SubtitleFile> = {}): SubtitleFile {
  return { id: 1, language: "nl", forced: false, kind: "download", status: "in_sync", correction: null, score: 0.97, ...over };
}

function file(over: Partial<TitleFile> = {}): TitleFile {
  return { id: 1, path: "/a.mkv", size: 1, playable: true, problem: "", durationS: 1, video: null, audio: [], subtitles: [], videoCodec: "h264", container: "mkv", ...over };
}

describe("subtitle texts", () => {
  it("labels a subtitle synced to the audio", () => {
    expect(statusText(sub({ correction: { method: "audio", offsetMs: 1200 } }))).toBe("synced to audio, +1.2 s");
    expect(statusText(sub({ correction: { method: "audio", offsetMs: 10 } }))).toBe("synced to audio");
    expect(statusText(sub({ correction: { offsetMs: 1200 } }))).toBe("synced, +1.2 s");
    setLang("nl");
    expect(statusText(sub({ correction: { method: "audio", offsetMs: 1200 } }))).toBe("gesynchroniseerd op geluid, +1,2 s");
  });

  it("says why the audio left a subtitle unchecked", () => {
    expect(uncheckedWhy(sub({ status: "unchecked", checkNote: "audio_inconclusive" }), ["nl"])).toBe("the audio gave no clear match");
    expect(jobText("audio_failed")).toBe("the audio could not be read");
    setLang("nl");
    expect(jobText("audio_failed")).toBe("het geluid kon niet gelezen worden");
  });

  it("names known frame rate changes", () => {
    expect(ratioText(25 / 23.976)).toBe("25→23.976");
    expect(ratioText(23.976 / 25)).toBe("23.976→25");
    expect(ratioText(1.0123)).toBe("×1.0123");
  });

  it("describes a correction, with the Dutch decimal comma", () => {
    expect(correctionText({ ratio: 1, offsetMs: 2400 })).toBe("+2.4 s");
    expect(correctionText({ ratio: 25 / 23.976, offsetMs: 1200 })).toBe("25→23.976 and +1.2 s");
    expect(correctionText({ ratio: 1, offsetMs: 10 })).toBe("");
    expect(correctionText({ offsetMs: -500, segments: [{ fromMs: 0, offsetMs: -500 }, { fromMs: 9000, offsetMs: 100 }] })).toBe("−0.5 s and 1 jump");
    setLang("nl");
    expect(correctionText({ ratio: 25 / 23.976, offsetMs: 1200 })).toBe("25→23,976 en +1,2 s");
  });

  it("gives the status of a file", () => {
    expect(statusText(sub({ correction: { offsetMs: 2400 } }))).toBe("synced, +2.4 s");
    expect(statusText(sub())).toBe("synced");
    expect(statusText(sub({ status: "unchecked" }))).toBe("not checked");
    expect(statusText(sub({ status: "rejected" }))).toBe("rejected");
    setLang("nl");
    expect(statusText(sub({ correction: { offsetMs: 2400 } }))).toBe("gesynchroniseerd, +2,4 s");
    expect(statusText(sub({ status: "unchecked" }))).toBe("niet gecontroleerd");
  });
});

describe("subtitleRows", () => {
  const embedded = { index: 2, codec: "subrip", language: "eng", image: false, default: false, forced: false };

  it("lists embedded tracks and files with their source", () => {
    const rows = subtitleRows(file({ subtitles: [embedded], subtitleFiles: [sub({ id: 5 }), sub({ id: 6, kind: "sidecar", status: "unchecked" }), sub({ id: 7, kind: "corrected" }), sub({ id: 8, kind: "sidecar", status: "corrected" })] }), ["nl"], true);
    expect(rows.map((r) => [r.source, r.tone, r.rejectId])).toEqual([
      ["embedded", "plain", undefined],
      ["downloaded", "ok", 5],
      ["separate file", "pending", undefined],
      ["corrected", "ok", 7],
      ["separate file", "plain", undefined],
    ]);
  });

  it("shows a forced embedded track as a flag, not in its detail", () => {
    const [row] = subtitleRows(file({ subtitles: [{ ...embedded, forced: true }] }), ["nl"], true);
    expect([row.detail, row.forced]).toEqual(["SRT", true]);
  });

  it("explains a wanted language without subtitles from the last search", () => {
    const f = file({ subtitleJobs: [{ language: "nl", lastResult: "waiting_for_quota", nextTry: 0 }, { language: "en", lastResult: "found", nextTry: 0 }] });
    expect(subtitleRows(f, ["nl", "en"], true).map((r) => r.detail)).toEqual(["waiting for the daily limit"]);
    expect(fileHasGood(f, "nl")).toBe(false);
  });

  it("says when a download is in the data folder, and why", () => {
    const f = file({
      subtitleFiles: [
        sub({ id: 5, location: "data", locationReason: "not_writable" }),
        sub({ id: 6, language: "en", location: "data", locationReason: "name_taken" }),
        sub({ id: 7, language: "de", location: "data", locationReason: "" }),
        sub({ id: 8, language: "fr", location: "media", locationReason: "" }),
      ],
    });
    expect(subtitleRows(f, [], false).map((r) => [r.source, r.location])).toEqual([
      ["downloaded", "In the data folder (the media folder is read-only)"],
      ["downloaded", "In the data folder (a file next to the video has the name)"],
      ["downloaded", "In the data folder"],
      ["downloaded", ""],
    ]);
    setLang("nl");
    expect(subtitleRows(f, [], false)[0].location).toBe("In de datamap (mediamap is alleen-lezen)");
  });

  it("leaves out the search result once the language is covered", () => {
    const f = file({ subtitleFiles: [sub()], subtitleJobs: [{ language: "nl", lastResult: "not_found", nextTry: 0 }] });
    expect(subtitleRows(f, ["nl"], false).map((r) => r.source)).toEqual(["downloaded"]);
  });
});

describe("uncheckedWhy", () => {
  it("gives the server's note, else why it is never checked, else nothing", () => {
    expect(uncheckedWhy(sub({ status: "unchecked", checkNote: "no_reference" }), ["nl"])).toBe("no embedded text subtitle to compare it with");
    expect(uncheckedWhy(sub({ status: "unchecked", forced: true }), ["nl"])).toBe("forced subtitles are not checked");
    expect(uncheckedWhy(sub({ status: "unchecked", language: "" }), ["nl"])).toBe("no language in the file name (e.g. .nl.srt)");
    expect(uncheckedWhy(sub({ status: "unchecked", language: "fr" }), ["nl"])).toBe("not one of your subtitle languages");
    expect(uncheckedWhy(sub({ status: "unchecked", language: "nl" }), ["nl"])).toBe("");
  });

  it("is shown after Not checked in the row, in Dutch too", () => {
    setLang("nl");
    const f = { id: 1, subtitles: [], subtitleFiles: [sub({ status: "unchecked", kind: "sidecar", language: "nl", checkNote: "no_reference" })] } as unknown as TitleFile;
    expect(subtitleRows(f, ["nl"], false)[0].detail).toBe("niet gecontroleerd: geen ingebouwde tekstondertitel om mee te vergelijken");
  });
});
