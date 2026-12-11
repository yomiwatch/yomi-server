// The "Recent" list: events are data (docs/api.md "Events"), turned into
// translated sentences here, with an action where one helps.
import type { Event, EventsResponse, Library, LibraryKind, Time } from "./api/types";
import { hasKey, lang, t } from "./i18n";

export interface EventText {
  text: string;
  action?: { label: string; href: string };
}

export interface EventContext {
  /** Display name of a library; a generic name when unknown or gone (null). */
  libraryName(id: number | null): string;
  /** Kind of a library; undefined when unknown or gone (null). */
  libraryKind?(id: number | null): LibraryKind | undefined;
}

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function num(v: unknown): number {
  return typeof v === "number" && Number.isFinite(v) ? v : 0;
}

/** The last segment of a path ("/a/b/c.mkv" → "c.mkv"). */
export function baseName(path: string): string {
  const parts = path.split("/").filter(Boolean);
  return parts.length ? parts[parts.length - 1] : path;
}

/** A long date in the current language ("February 21, 2027"); "" when invalid. */
export function longDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return new Intl.DateTimeFormat(lang(), { dateStyle: "long" }).format(d);
}

/**
 * "2 minutes ago" / "yesterday" in the current language; a date after a
 * week. Pass the server's clock as `now` (serverNow, clock.ts): the times
 * are the server's. A time after `now` is "now", never "in 10 minutes".
 */
export function relativeTime(iso: string, now: number): string {
  const at = Date.parse(iso);
  if (Number.isNaN(at)) return "";
  const sec = Math.min(0, Math.round((at - now) / 1000));
  const abs = Math.abs(sec);
  const rtf = new Intl.RelativeTimeFormat(lang(), { numeric: "auto" });
  if (abs < 45) return rtf.format(0, "second");
  if (abs < 3600) return rtf.format(Math.round(sec / 60), "minute");
  if (abs < 86_400) return rtf.format(Math.round(sec / 3600), "hour");
  if (abs < 7 * 86_400) return rtf.format(Math.round(sec / 86_400), "day");
  return new Intl.DateTimeFormat(lang(), { dateStyle: "medium" }).format(at);
}

/** The events and the server's clock of a GET /events answer (with or without `now`). */
export function eventsOf(r: EventsResponse): { events: Event[]; now: Time | undefined } {
  return Array.isArray(r) ? { events: r, now: undefined } : { events: r.events ?? [], now: r.now };
}

/** The translated name of a hardware kind (vaapi, qsv, nvenc, cpu). */
export function hardwareName(kind: string): string {
  return hasKey(`hardware.kind.${kind}`) ? t(`hardware.kind.${kind}`) : kind;
}

/**
 * "Match manually": the title's page (with Edit title), or without one the
 * unrecognised titles of the library in Movies or Series.
 */
function matchAction(itemId: number | null, libraryId: number | null, ctx: EventContext): EventText["action"] {
  if (itemId !== null) return { label: t("events.matchManually"), href: `/titles/${itemId}` };
  const kind = ctx.libraryKind?.(libraryId);
  const page = kind === "series" ? "/series" : "/movies";
  const library = kind !== undefined && libraryId !== null ? `&library=${libraryId}` : "";
  return { label: t("events.matchManually"), href: `${page}?filter=unrecognized${library}` };
}

/** The translated sentence (and action) for an event. */
export function eventText(e: Event, ctx: EventContext): EventText {
  const d = e.data ?? {};
  switch (e.kind) {
    case "items_added": {
      const count = num(d.count);
      const title = str(d.title);
      if (title) return { text: t("events.itemsAddedTitle", { count, title }) };
      return { text: t("events.itemsAdded", { count, library: ctx.libraryName(e.libraryId) }) };
    }
    case "unrecognized": {
      if (typeof d.path !== "string") {
        return {
          text: t("events.unrecognizedCount", { count: num(d.count), library: ctx.libraryName(e.libraryId) }),
          action: matchAction(null, e.libraryId, ctx),
        };
      }
      const file = baseName(d.path);
      const text = d.reason === "name" ? t("events.unrecognizedName", { file }) : t("events.unrecognizedNoMatch", { file });
      return e.itemId === null ? { text } : { text, action: matchAction(e.itemId, e.libraryId, ctx) };
    }
    case "scan_failed": {
      const library = ctx.libraryName(e.libraryId);
      const code = str(d.code);
      if (hasKey(`events.code.${code}`)) return { text: t("events.scanFailedReason", { library, reason: t(`events.code.${code}`) }) };
      return { text: t("events.scanFailed", { library }) };
    }
    case "device_paired": {
      const user = str(d.byUser);
      if (user) return { text: t("events.devicePairedBy", { name: str(d.name), user }) };
      return { text: t("events.devicePaired", { name: str(d.name) }) };
    }
    case "device_removed":
      return { text: t("events.deviceRemoved", { name: str(d.name) }) };
    case "hardware_tested":
      return { text: t("events.hardwareTested", { kind: hardwareName(str(d.kind)) }) };
    case "certificate_renewed": {
      const date = longDate(str(d.expiresAt));
      return { text: date ? t("events.certificateRenewedUntil", { date }) : t("events.certificateRenewed") };
    }
    case "certificate_failed":
      return { text: t("events.certificateFailed") };
    case "admin_granted":
      return { text: t("events.adminGranted", { username: str(d.username), byUser: str(d.byUser) }) };
    case "admin_revoked":
      return { text: t("events.adminRevoked", { username: str(d.username), byUser: str(d.byUser) }) };
    case "pin_locked":
      return { text: t("events.pinLocked", { profile: str(d.profile), device: str(d.device) }) };
    case "versions_merged":
      return { text: t("events.versionsMerged", { title: str(d.title), n: num(d.versions) }) };
    case "user_added":
      return { text: t("events.userAdded", { username: str(d.username), household: str(d.household) }) };
    case "user_removed":
      return { text: t("events.userRemoved", { username: str(d.username) }) };
    case "invitation_created":
      return { text: t("events.invitationCreated", { label: str(d.label), household: str(d.household) }) };
    case "subtitles_run":
      return { text: subtitlesRunText(d) };
    case "segments_run":
      return { text: segmentsRunText(d) };
    default:
      return { text: t("events.unknown", { kind: e.kind }) };
  }
}

/** "Subtitles: 14 found, 3 not found, OpenSubtitles.com: login refused, quota reached". */
function subtitlesRunText(d: Record<string, unknown>): string {
  const found = num(d.found);
  const notFound = num(d.notFound);
  const checked = num(d.checked);
  const parts: string[] = [];
  if (found + notFound > 0) parts.push(t("events.subtitlesFound", { found, notFound }));
  if (checked > 0) parts.push(t("events.subtitlesChecked", { count: checked }));
  for (const skip of Array.isArray(d.skipped) ? (d.skipped as Record<string, unknown>[]) : []) {
    const reason = str(skip?.reason);
    parts.push(
      t("events.subtitlesSkippedAs", {
        provider: str(skip?.name) || str(skip?.provider),
        reason: hasKey(`events.subtitlesSkipped.${reason}`) ? t(`events.subtitlesSkipped.${reason}`) : t("events.subtitlesSkipped"),
      }),
    );
  }
  const stopped = str(d.stopped);
  if (stopped) {
    parts.push(hasKey(`events.subtitlesStopped.${stopped}`) ? t(`events.subtitlesStopped.${stopped}`) : t("events.subtitlesStopped"));
  }
  return t("events.subtitlesRun", { parts: parts.join(", ") });
}

/** "Segments: 120 found, 30 not found, TheIntroDB's daily limit reached". */
function segmentsRunText(d: Record<string, unknown>): string {
  const found = num(d.found);
  const notFound = num(d.notFound);
  const parts: string[] = [];
  if (found + notFound > 0) parts.push(t("events.segmentsFound", { found, notFound }));
  const stopped = str(d.stopped);
  if (stopped) {
    parts.push(hasKey(`events.segmentsStopped.${stopped}`) ? t(`events.segmentsStopped.${stopped}`) : t("events.segmentsStopped"));
  }
  return t("events.segmentsRun", { parts: parts.join(", ") });
}

/**
 * Display names for libraries: the translated kind ("Movies"), plus the
 * folder's last segment when there is more than one library of that kind.
 */
export function libraryNamer(libraries: Library[]): (id: number | null) => string {
  return (id) => {
    const lib = id === null ? undefined : libraries.find((l) => l.id === id);
    if (!lib) return t("events.someLibrary");
    const kind = t(`library.kind.${lib.kind}`);
    if (libraries.filter((l) => l.kind === lib.kind).length < 2) return kind;
    return t("events.libraryWithFolder", { kind, folder: baseName(lib.path) });
  };
}
