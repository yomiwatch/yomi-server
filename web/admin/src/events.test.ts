import { afterEach, describe, expect, it } from "vitest";
import type { Event, Library } from "./api/types";
import { eventsOf, eventText, libraryNamer, relativeTime } from "./events";
import { setLang } from "./i18n";

afterEach(() => setLang("en"));

function ev(kind: string, data: Record<string, unknown> | null, ids: Partial<Event> = {}): Event {
  return { id: 1, at: "2026-11-23T10:00:00Z", kind, itemId: null, libraryId: null, deviceId: null, data, ...ids };
}

const ctx = {
  libraryName: (id: number | null) => (id === 2 ? "Series" : "a library"),
  libraryKind: (id: number | null) => (id === 2 ? ("series" as const) : id === 1 ? ("movies" as const) : undefined),
};

describe("eventText", () => {
  it("items_added with a title, one and more", () => {
    expect(eventText(ev("items_added", { count: 1, title: "Dune" }, { libraryId: 2 }), ctx)).toEqual({ text: "Added: Dune" });
    expect(eventText(ev("items_added", { count: 2, title: "The Rings of Power" }, { libraryId: 2 }), ctx).text).toBe(
      "2 new files added to The Rings of Power",
    );
  });

  it("items_added without a title names the library", () => {
    expect(eventText(ev("items_added", { count: 1 }, { libraryId: 2 }), ctx).text).toBe("1 new file added to Series");
    expect(eventText(ev("items_added", { count: 14 }, { libraryId: 2 }), ctx).text).toBe("14 new files added to Series");
  });

  it("unrecognized by name and without a match, with Match manually", () => {
    const byName = eventText(ev("unrecognized", { path: "/media/films/x/film_2019_final.mkv", reason: "name" }, { itemId: 12, libraryId: 2 }), ctx);
    expect(byName.text).toBe("Couldn't make out the name of film_2019_final.mkv");
    expect(byName.action).toEqual({ label: "Match manually", href: "/titles/12" });
    const noMatch = eventText(ev("unrecognized", { path: "/media/films/film_2019_final.mkv", reason: "no_match" }, { itemId: 13 }), ctx);
    expect(noMatch.text).toBe("No match found for film_2019_final.mkv");
    expect(noMatch.action?.href).toBe("/titles/13");
  });

  it("unrecognized without an item (gone) has no action", () => {
    expect(eventText(ev("unrecognized", { path: "/media/a.mkv", reason: "no_match" }), ctx)).toEqual({ text: "No match found for a.mkv" });
  });

  it("unrecognized summary counts the titles and links to the unrecognized ones of its library", () => {
    expect(eventText(ev("unrecognized", { count: 8 }, { libraryId: 2 }), ctx)).toEqual({
      text: "8 new titles in Series weren't recognised",
      action: { label: "Match manually", href: "/series?filter=unrecognized&library=2" },
    });
    expect(eventText(ev("unrecognized", { count: 3 }, { libraryId: 1 }), ctx).action?.href).toBe("/movies?filter=unrecognized&library=1");
    // A library that is gone: all unrecognized movies.
    expect(eventText(ev("unrecognized", { count: 3 }, { libraryId: 9 }), ctx).action?.href).toBe("/movies?filter=unrecognized");
  });

  it("scan_failed with the translated code", () => {
    expect(eventText(ev("scan_failed", { code: "scan_failed" }, { libraryId: 2 }), ctx).text).toBe(
      "Scanning Series failed: the folder couldn't be read or was empty",
    );
    expect(eventText(ev("scan_failed", { code: "something_new" }, { libraryId: 2 }), ctx).text).toBe("Scanning Series failed");
  });

  it("devices, hardware and server admins", () => {
    expect(eventText(ev("device_paired", { name: "Philips Living room" }, { deviceId: 4 }), ctx).text).toBe("TV paired: Philips Living room");
    expect(eventText(ev("device_paired", { name: "Kitchen", byUser: "piet" }, { deviceId: 5 }), ctx).text).toBe("TV paired by piet: Kitchen");
    expect(eventText(ev("device_removed", { name: "Bedroom" }), ctx).text).toBe("TV removed: Bedroom");
    expect(eventText(ev("hardware_tested", { kind: "qsv" }), ctx).text).toBe("Hardware tested: Intel Quick Sync");
    expect(eventText(ev("admin_granted", { username: "anna", byUser: "jan" }), ctx).text).toBe(
      "anna became a server admin (by jan)",
    );
    expect(eventText(ev("admin_revoked", { username: "anna", byUser: "jan" }), ctx).text).toBe(
      "anna is no longer a server admin (by jan)",
    );
    expect(eventText(ev("pin_locked", { profile: "Kids", device: "Tv" }), ctx).text).toBe(
      "Too many wrong PINs for Kids on Tv: locked for a while",
    );
    expect(eventText(ev("versions_merged", { title: "Big Buck Bunny", versions: 2 }), ctx).text).toBe(
      "Big Buck Bunny: 2 versions merged",
    );
    expect(eventText(ev("user_added", { username: "anna", household: "Home" }), ctx).text).toBe("anna joined Home");
    expect(eventText(ev("user_removed", { username: "anna" }), ctx).text).toBe("User removed: anna");
    expect(eventText(ev("invitation_created", { label: "Grandma", household: "Home" }), ctx).text).toBe("Invitation “Grandma” made for Home");
  });

  it("certificates", () => {
    expect(eventText(ev("certificate_renewed", { expiresAt: "2027-02-21T10:00:00Z" }), ctx).text).toBe(
      "Certificate renewed, valid until February 21, 2027",
    );
    expect(eventText(ev("certificate_renewed", {}), ctx).text).toBe("Certificate renewed");
    expect(eventText(ev("certificate_failed", { code: "certificate_failed" }), ctx).text).toBe(
      "Renewing the certificate failed. The TVs keep using the current one until it expires.",
    );
  });

  it("subtitles_run sums up a run", () => {
    expect(eventText(ev("subtitles_run", { found: 14, notFound: 3, checked: 0, stopped: "quota" }), ctx).text).toBe(
      "Subtitles: 14 found, 3 not found, quota reached",
    );
    expect(eventText(ev("subtitles_run", { found: 1, notFound: 0, checked: 2, corrected: 1 }), ctx).text).toBe(
      "Subtitles: 1 found, 0 not found, 2 existing subtitles checked",
    );
    expect(eventText(ev("subtitles_run", { found: 0, notFound: 0, checked: 1 }), ctx).text).toBe(
      "Subtitles: 1 existing subtitle checked",
    );
    expect(eventText(ev("subtitles_run", { found: 0, notFound: 0, checked: 0, stopped: "unavailable" }), ctx).text).toBe(
      "Subtitles: no subtitle source could be reached",
    );
    expect(eventText(ev("subtitles_run", { stopped: "something_new" }), ctx).text).toBe("Subtitles: stopped early");
  });

  it("subtitles_run names the providers it skipped", () => {
    const text = eventText(
      ev("subtitles_run", { found: 2, notFound: 0, checked: 0, skipped: [{ provider: "opensubtitles", name: "OpenSubtitles.com", reason: "unauthorized" }] }),
      ctx,
    ).text;
    expect(text).toContain("OpenSubtitles.com: login refused");
    expect(text).toBe("Subtitles: 2 found, 0 not found, OpenSubtitles.com: login refused");
    expect(eventText(ev("subtitles_run", { skipped: [{ provider: "other", reason: "new" }] }), ctx).text).toBe("Subtitles: other: skipped");
    // No name (an older event): the id.
    expect(eventText(ev("subtitles_run", { skipped: [{ provider: "opensubtitles", reason: "quota" }] }), ctx).text).toContain(
      "opensubtitles: ",
    );
    expect(eventText(ev("subtitles_run", { stopped: "unauthorized" }), ctx).text).toBe("Subtitles: every subtitle source refused the login");
  });

  it("segments_run sums up the lookups", () => {
    expect(eventText(ev("segments_run", { found: 120, notFound: 30 }), ctx).text).toBe("Segments: 120 found, 30 not found");
    expect(eventText(ev("segments_run", { found: 5, notFound: 0, stopped: "daily_limit" }), ctx).text).toBe(
      "Segments: 5 found, 0 not found, TheIntroDB's daily limit reached",
    );
    expect(eventText(ev("segments_run", { found: 0, notFound: 0, stopped: "unauthorized" }), ctx).text).toBe(
      "Segments: TheIntroDB refused the API key",
    );
    expect(eventText(ev("segments_run", { stopped: "something_new" }), ctx).text).toBe("Segments: TheIntroDB stopped for now");
  });

  it("an unknown kind still says something", () => {
    expect(eventText(ev("new_kind", null), ctx).text).toBe("Event: new_kind");
  });

  it("speaks Dutch", () => {
    setLang("nl");
    expect(eventText(ev("items_added", { count: 2, title: "The Rings of Power" }, { libraryId: 2 }), ctx).text).toBe(
      "2 nieuwe bestanden toegevoegd aan The Rings of Power",
    );
    const r = eventText(ev("unrecognized", { path: "/media/film_2019_final.mkv", reason: "no_match" }, { itemId: 12 }), ctx);
    expect(r.text).toBe("Geen match gevonden voor film_2019_final.mkv");
    expect(r.action?.label).toBe("Zelf koppelen");
    expect(eventText(ev("device_paired", { name: "Living room" }), ctx).text).toBe("Tv gekoppeld: Living room");
    expect(eventText(ev("device_paired", { name: "Kitchen", byUser: "piet" }), ctx).text).toBe("Tv gekoppeld door piet: Kitchen");
    expect(eventText(ev("certificate_renewed", { expiresAt: "2027-02-21T10:00:00Z" }), ctx).text).toBe(
      "Certificaat vernieuwd, geldig tot 21 februari 2027",
    );
    expect(eventText(ev("subtitles_run", { found: 14, notFound: 3, checked: 1, stopped: "quota" }), ctx).text).toBe(
      "Ondertitels: 14 gevonden, 3 niet gevonden, 1 bestaande ondertitel gecontroleerd, quotum bereikt",
    );
    expect(eventText(ev("segments_run", { found: 3, notFound: 1, stopped: "daily_limit" }), ctx).text).toBe(
      "Segmenten: 3 gevonden, 1 niet gevonden, daglimiet van TheIntroDB bereikt",
    );
  });
});

describe("libraryNamer", () => {
  const lib = (id: number, kind: Library["kind"], path: string): Library => ({
    id,
    kind,
    path,
    itemCount: 0,
    scanning: false,
    progress: null,
    lastScanAt: null,
    lastScanResult: null,
  });

  it("uses the kind, plus the folder when a kind has more than one library", () => {
    const name = libraryNamer([lib(1, "movies", "/media/films"), lib(2, "series", "/media/series"), lib(3, "movies", "/media/kids/")]);
    expect(name(2)).toBe("Series");
    expect(name(1)).toBe("Movies (films)");
    expect(name(3)).toBe("Movies (kids)");
    expect(name(9)).toBe("a library");
    expect(name(null)).toBe("a library");
  });
});

describe("relativeTime", () => {
  const now = Date.parse("2026-11-24T12:00:00Z");

  it("counts back from the given (server) time", () => {
    expect(relativeTime("2026-11-24T11:58:00Z", now)).toBe("2 minutes ago");
    expect(relativeTime("2026-11-24T09:00:00Z", now)).toBe("3 hours ago");
  });

  it("says just now for a time in the future (clocks that differ a little)", () => {
    expect(relativeTime("2026-11-24T12:00:30Z", now)).toBe("now");
    expect(relativeTime("2026-11-24T13:05:00Z", now)).toBe("now");
  });
});

describe("eventsOf", () => {
  const e = ev("admin_granted", { username: "anna" });

  it("reads a plain list", () => {
    expect(eventsOf([e])).toEqual({ events: [e], now: undefined });
  });

  it("reads a list with the server's clock", () => {
    expect(eventsOf({ now: "2026-11-24T12:00:00Z", events: [e] })).toEqual({ events: [e], now: "2026-11-24T12:00:00Z" });
  });
});
