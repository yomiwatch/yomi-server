// What a subtitle search (or "Try another", or a sync) on the title page did, told by
// comparing the title before and after: the subtitle files that are new in
// the searched part, per language, or why a wanted language got none (the
// worker's last result per language, "not found", "waiting for quota"…).
import type { TitleDetail, TitleFile } from "./api/types";
import { t } from "./i18n";
import { fileHasGood, jobText, statusText, uncheckedWhy } from "./subtitleFormat";
import { languageName } from "./titleFormat";

/** The part of the title a search was for: the title itself, a season or an episode (by item id), or the file of a rejected subtitle. */
export type SubtitleTarget = { itemId: number } | { subtitleId: number };

export interface SubtitleResult {
  text: string;
  tone: "ok" | "plain";
}

/** The media files of the searched part, in before (to find the part) and in a detail. */
function filesOf(d: TitleDetail, target: SubtitleTarget, before: TitleDetail): TitleFile[] {
  const all = (x: TitleDetail): { owner: number; season: number; files: TitleFile[] }[] => [
    { owner: x.id, season: -1, files: x.files ?? [] },
    ...(x.seasons ?? []).flatMap((s) => s.episodes.map((e) => ({ owner: e.id, season: s.id, files: e.files }))),
  ];
  if ("subtitleId" in target) {
    const file = all(before)
      .flatMap((o) => o.files)
      .find((f) => (f.subtitleFiles ?? []).some((s) => s.id === target.subtitleId));
    return file ? all(d).flatMap((o) => o.files).filter((f) => f.id === file.id) : [];
  }
  const id = target.itemId;
  if (id === d.id) return all(d).flatMap((o) => o.files);
  return all(d)
    .filter((o) => o.owner === id || o.season === id)
    .flatMap((o) => o.files);
}

/** A list of languages for a sentence: "Dutch and English", "Dutch, English and German". */
function listText(items: string[]): string {
  if (items.length <= 1) return items.join("");
  return `${items.slice(0, -1).join(", ")} ${t("sub.and")} ${items[items.length - 1]}`;
}

/**
 * The result line after a search: still busy; new subtitles per language (with a count when more
 * than one file); every wanted language already there; or nothing new, with the reasons.
 */
export function subtitleResult(before: TitleDetail, after: TitleDetail, target: SubtitleTarget, stillBusy: boolean): SubtitleResult {
  if (stillBusy) return { text: t("sub.stillBusy"), tone: "plain" };
  const known = new Set(filesOf(before, target, before).flatMap((f) => (f.subtitleFiles ?? []).map((s) => s.id)));
  const files = filesOf(after, target, before);
  const fresh = files.flatMap((f) => (f.subtitleFiles ?? []).filter((s) => !known.has(s.id) && s.status !== "rejected"));
  if (fresh.length > 0) {
    const byLang = new Map<string, number>();
    for (const s of fresh) byLang.set(s.language, (byLang.get(s.language) ?? 0) + 1);
    const names = [...byLang].map(([l, n]) => (n > 1 ? t("sub.result.count", { language: languageName(l), n }) : languageName(l)));
    const unchecked = fresh.some((s) => s.status === "unchecked");
    return { text: t(unchecked ? "sub.result.foundUnchecked" : "sub.result.found", { languages: listText(names) }), tone: "ok" };
  }
  const wanted = after.subtitleLanguages ?? [];
  const playable = files.filter((f) => f.playable);
  const missing = wanted.filter((l) => playable.some((f) => !fileHasGood(f, l)));
  if (missing.length === 0) return { text: t("sub.result.already"), tone: "plain" };
  // Per missing language the worker's most common last result over the files without one.
  const reasons = missing.map((l) => {
    const counts = new Map<string, number>();
    for (const f of playable) {
      if (fileHasGood(f, l)) continue;
      const r = (f.subtitleJobs ?? []).find((j) => j.language === l)?.lastResult;
      if (r) counts.set(r, (counts.get(r) ?? 0) + 1);
    }
    const top = [...counts].sort((a, b) => b[1] - a[1])[0]?.[0];
    return top ? t("sub.result.reason", { language: languageName(l), reason: jobText(top) }) : languageName(l);
  });
  return { text: t("sub.result.none", { reasons: reasons.join("; ") }), tone: "plain" };
}

/**
 * The result line after a sync of a movie or episode: per subtitle file next to its video (not
 * forced, with a language, not rejected) what the check found, or that there was nothing to sync.
 */
export function syncResult(before: TitleDetail, after: TitleDetail, itemId: number, stillBusy: boolean): SubtitleResult {
  if (stillBusy) return { text: t("sub.stillBusy"), tone: "plain" };
  const files = filesOf(after, { itemId }, before).filter((f) => f.playable);
  const checked = files.flatMap((f) => (f.subtitleFiles ?? []).filter((s) => s.kind === "sidecar" && !s.forced && s.language && s.status !== "rejected"));
  if (checked.length === 0) return { text: t("sub.sync.nothing"), tone: "plain" };
  const wanted = after.subtitleLanguages ?? [];
  const parts = checked.map((s) => {
    const why = s.status === "unchecked" ? uncheckedWhy(s, wanted) : "";
    return t("sub.result.reason", { language: languageName(s.language), reason: why ? `${statusText(s)} (${why})` : statusText(s) });
  });
  const good = checked.every((s) => s.status === "in_sync" || s.status === "corrected");
  return { text: t("sub.sync.result", { results: parts.join("; ") }), tone: good ? "ok" : "plain" };
}
