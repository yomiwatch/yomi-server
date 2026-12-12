// The facts of a file's picture and tracks as Meta lines: "3840 × 2160" with
// an HDR10 badge, "English" with a dimmed "E-AC-3 5.1", "English" with a
// dimmed "SRT" and a Forced badge.
import type { AudioTrack, SubtitleTrack, TitleFile } from "../api/types";
import { t } from "../i18n";
import { audioDetail, languageName, pictureParts, subtitleDetail } from "../titleFormat";
import Badge from "./Badge";
import Meta from "./Meta";

/** The picture size with its HDR format as a badge; "–" without video. */
export function PictureMeta(props: { video: TitleFile["video"] }) {
  const p = () => pictureParts(props.video);
  return <>{p() ? <Meta parts={[p()!.size, p()!.hdr && <Badge>{p()!.hdr}</Badge>]} /> : "–"}</>;
}

export function AudioMeta(props: { track: AudioTrack }) {
  return <Meta lead parts={[languageName(props.track.language), audioDetail(props.track)]} />;
}

export function SubtitleMeta(props: { track: SubtitleTrack }) {
  return (
    <Meta lead parts={[languageName(props.track.language), subtitleDetail(props.track), props.track.forced && <Badge>{t("title.forced")}</Badge>]} />
  );
}
