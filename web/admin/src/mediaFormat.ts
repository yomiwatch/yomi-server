// Text for the media page: quality labels, runtime and "added" time.
import type { VideoInfo } from "./api/types";
import { relativeTime } from "./events";
import { t } from "./i18n";
import { hdrName } from "./titleFormat";

/** "4K" / "1080p" / "720p" / "SD" by width, plus the HDR format when there is one; [] without video. */
export function qualityLabels(v: VideoInfo | null): string[] {
  if (!v) return [];
  const res = v.width >= 3800 ? "4K" : v.width >= 1900 ? "1080p" : v.width >= 1260 ? "720p" : "SD";
  return v.hdr ? [res, hdrName(v.hdr)] : [res];
}

/** "2 h 31 min", "45 min". */
export function runtimeText(seconds: number): string {
  const total = Math.round(seconds / 60);
  const h = Math.floor(total / 60);
  const m = total % 60;
  return h > 0 ? t("media.runtime.hm", { h, m: String(m).padStart(2, "0") }) : t("media.runtime.m", { m });
}

/** When an item was added, relative to `nowMs` ("3 days ago"); "" for an unknown time. */
export function addedText(unixSeconds: number, nowMs: number): string {
  if (!unixSeconds) return "";
  return relativeTime(new Date(unixSeconds * 1000).toISOString(), nowMs);
}
