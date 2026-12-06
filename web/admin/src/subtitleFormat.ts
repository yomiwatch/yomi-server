// Display text for the subtitles of a file: where each one comes from, how
// far it was synced, and why a wanted language has none.
import type { SubtitleCorrection, SubtitleFile, SubtitleJob, SubtitleState, TitleFile } from "./api/types";
import { lang, t } from "./i18n";
import { languageName, subtitleDetail } from "./titleFormat";

function num(n: number, digits: number): string {
  return n.toLocaleString(lang(), { maximumFractionDigits: digits });
}

/** "+2.4 s", "-0.5 s" (decimal comma in Dutch). */
export function offsetText(ms: number): string {
  const sign = ms < 0 ? "−" : "+";
  return `${sign}${num(Math.abs(ms) / 1000, 1)} s`;
}

const ntsc = 23.976;
const knownRatios: [number, string][] = [
  [25 / ntsc, "25→23.976"],
  [ntsc / 25, "23.976→25"],
  [24 / ntsc, "24→23.976"],
  [ntsc / 24, "23.976→24"],
  [25 / 24, "25→24"],
  [24 / 25, "24→25"],
];

/** "25→23.976" for a known frame-rate change, "×1.0123" for another ratio. */
export function ratioText(ratio: number): string {
  const known = knownRatios.find(([r]) => Math.abs(r - ratio) / r < 0.0005);
  if (known) return known[1].replace(/\d+(\.\d+)?/g, (m) => num(Number(m), 3));
  return `×${num(ratio, 4)}`;
}

/** What a sync changed: "25→23.976 and +1.2 s", "+2.4 s", "" when nothing. */
export function correctionText(c: SubtitleCorrection | null): string {
  if (!c) return "";
  const parts: string[] = [];
  if (c.ratio !== undefined && Math.abs(c.ratio - 1) > 0.0001) parts.push(ratioText(c.ratio));
  if (c.offsetMs !== undefined && Math.abs(c.offsetMs) >= 50) parts.push(offsetText(c.offsetMs));
  const jumps = (c.segments?.length ?? 0) - 1;
  if (jumps > 0) parts.push(t("sub.jumps", { count: jumps, n: jumps }));
  return parts.join(` ${t("sub.and")} `);
}

/** "synced, +2.4 s", "not checked", "rejected"…; the status of one subtitle file. */
export function statusText(s: SubtitleFile): string {
  switch (s.status) {
    case "in_sync": {
      const c = correctionText(s.correction);
      return c ? `${t("sub.status.in_sync")}, ${c}` : t("sub.status.in_sync");
    }
    default:
      return t(`sub.status.${s.status}`);
  }
}

export function jobText(result: string): string {
  const key = `sub.job.${result}`;
  return t(key) === key ? result : t(key);
}

export type RowTone = "ok" | "pending" | "bad" | "plain";

export interface SubtitleRow {
  key: string;
  language: string;
  /** "embedded", "sidecar"… as the translated source text. */
  source: string;
  detail: string;
  tone: RowTone;
  /** A downloaded or corrected file that can be replaced by another one. */
  rejectId?: number;
  forced: boolean;
  default?: boolean;
}

/** Whether the file has a usable subtitle in the language: a text track or a synced file. */
export function fileHasGood(f: TitleFile, language: string): boolean {
  if (f.subtitles.some((s) => !s.image && !s.forced && s.language === language)) return true;
  return (f.subtitleFiles ?? []).some((s) => !s.forced && s.language === language && (s.status === "in_sync" || s.status === "corrected"));
}

/**
 * The rows of the Subtitles list of a file: the embedded tracks (when
 * `embedded`), then the subtitle files, then one row per wanted language that
 * has nothing yet and a search result to explain.
 */
export function subtitleRows(f: TitleFile, wanted: string[], embedded: boolean): SubtitleRow[] {
  const rows: SubtitleRow[] = [];
  if (embedded) {
    for (const s of f.subtitles) {
      rows.push({ key: `e${s.index}`, language: languageName(s.language), source: t("sub.source.embedded"), detail: subtitleDetail(s), tone: "plain", forced: false, default: s.default });
    }
  }
  const files = f.subtitleFiles ?? [];
  for (const s of files) {
    const tone: RowTone = s.status === "in_sync" ? "ok" : s.status === "unchecked" ? "pending" : s.status === "corrected" ? "plain" : "bad";
    let source = t(`sub.source.${s.kind}`);
    if (s.kind === "download" && s.location === "data") {
      // A sidecar in its language usually has the name next to the video.
      const taken = files.some((o) => o.kind === "sidecar" && o.language === s.language);
      source = `${source}, ${t(taken ? "sub.location.dataTaken" : "sub.location.dataReadOnly")}`;
    }
    rows.push({
      key: `s${s.id}`,
      language: languageName(s.language || undefined),
      source,
      detail: statusText(s),
      tone,
      rejectId: (s.kind === "download" || s.kind === "corrected") && s.status !== "rejected" ? s.id : undefined,
      forced: s.forced,
    });
  }
  for (const w of wanted) {
    if (fileHasGood(f, w) || (f.subtitleFiles ?? []).some((s) => s.language === w && !s.forced && s.status === "unchecked")) continue;
    const job = (f.subtitleJobs ?? []).find((j: SubtitleJob) => j.language === w);
    if (!job || job.lastResult === "" || job.lastResult === "found") continue;
    rows.push({ key: `j${w}`, language: languageName(w), source: "", detail: jobText(job.lastResult), tone: "bad", forced: false });
  }
  return rows;
}

/** The accessible word for a chip state. */
export function stateText(state: SubtitleState): string {
  return t(`sub.state.${state}`);
}
