import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it } from "vitest";
import type { SubtitleTrack, TitleFile } from "../api/types";
import SubtitleList from "./SubtitleList";

afterEach(cleanup);

const langs = ["en", "nl", "de", "fr", "es"];
const track = (i: number): SubtitleTrack => ({ index: i, codec: "subrip", language: langs[i], image: false, default: false, forced: false });

function file(n: number): TitleFile {
  return {
    id: 1, path: "/m/f.mkv", size: 1, playable: true, problem: "", durationS: 60, videoCodec: "h264", container: "matroska",
    video: null, audio: [], subtitles: Array.from({ length: n }, (_, i) => track(i)), subtitleFiles: [], subtitleJobs: [],
  };
}

const items = () => screen.queryAllByRole("listitem");

describe("SubtitleList", () => {
  it("shows up to 3 subtitles without a button", () => {
    render(() => <SubtitleList file={file(3)} wanted={[]} embedded />);
    expect(items()).toHaveLength(3);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("folds more than 3 behind Show all and back", () => {
    render(() => <SubtitleList file={file(5)} wanted={[]} embedded />);
    expect(items()).toHaveLength(3);
    fireEvent.click(screen.getByRole("button", { name: "Show all 5 subtitles" }));
    expect(items()).toHaveLength(5);
    fireEvent.click(screen.getByRole("button", { name: "Show fewer" }));
    expect(items()).toHaveLength(3);
    expect(screen.getByRole("button", { name: "Show all 5 subtitles" })).toBeTruthy();
  });
});
