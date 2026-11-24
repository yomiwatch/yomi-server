// Age rating labels. Profiles and titles store ages (0..18); the labels come
// from GET /rating-systems, for the server's rating country (ratingCountry of
// the shared settings, settings.ts). useRatingSystem() loads both and shares
// the answer: the systems once per session, the country (again) on each use; a PUT /settings anywhere (the rating
// country select in Settings) switches the country at once. While they are
// unknown (or failed) the UI shows plain ages. Settings lists all systems
// (useRatingSystems), from the same load.
import { createSignal, type Accessor } from "solid-js";
import { api, onApiSuccess } from "./api/client";
import type { RatingSystem, Settings } from "./api/types";
import { lang } from "./i18n";
import { loadSettings } from "./settings";

const [systems, setSystems] = createSignal<RatingSystem[]>();
const [country, setCountry] = createSignal<string>();
// The last GET /rating-systems failed.
const [failed, setFailed] = createSignal(false);
let loading: Promise<void> | undefined;
// Bumped by resetRatings: an answer to an older load is dropped.
let generation = 0;

function load(): Promise<void> {
  if (loading) return loading;
  const gen = generation;
  // The rating systems are built into the server: asked for once per
  // session (again after a failure). The country is asked for each time.
  const known = systems();
  const sys = known ? Promise.resolve(known) : api<RatingSystem[]>("GET", "/rating-systems");
  loading = Promise.allSettled([sys, loadSettings()]).then(
    ([sys, settings]) => {
      loading = undefined;
      if (gen !== generation) return;
      if (sys.status === "fulfilled" && Array.isArray(sys.value)) {
        setSystems(sys.value);
        setFailed(false);
      } else {
        setFailed(true);
      }
      if (settings.status === "fulfilled" && typeof settings.value?.ratingCountry === "string") setCountry(settings.value.ratingCountry);
    },
  );
  return loading;
}

// The settings as saved (e.g. a new rating country): use their country.
onApiSuccess((method, path, data) => {
  if (method !== "PUT" || path !== "/settings" || !data || typeof data !== "object") return;
  const c = (data as Partial<Settings>).ratingCountry;
  if (typeof c === "string") setCountry(c);
});

/**
 * The rating system of the server's rating country (undefined while unknown).
 * Loads it (the country again each time); call it once per component.
 */
export function useRatingSystem(): Accessor<RatingSystem | undefined> {
  void load();
  return currentRatingSystem;
}

/**
 * All rating systems (undefined while unknown), whether loading them failed,
 * and a retry. Loads them (again, or joins the load on its way); call it
 * once per component.
 */
export function useRatingSystems(): {
  systems: Accessor<RatingSystem[] | undefined>;
  failed: Accessor<boolean>;
  reload(): Promise<void>;
} {
  void load();
  return {
    systems,
    failed,
    reload: () => {
      setFailed(false);
      return load();
    },
  };
}

/** The rating system of the rating country as last loaded, without loading. */
export const currentRatingSystem: Accessor<RatingSystem | undefined> = () => {
  const c = country();
  return c === undefined ? undefined : systems()?.find((s) => s.country.toUpperCase() === c.toUpperCase());
};

/** Forgets the loaded systems and country (sign-out, or the country changed). */
export function resetRatings(): void {
  generation++;
  loading = undefined;
  setSystems(undefined);
  setCountry(undefined);
  setFailed(false);
}

/** The distinct ages of a system's labels, from low to high. */
export function ratingAges(system: RatingSystem): number[] {
  return [...new Set(system.levels.map((l) => l.age))].sort((a, b) => a - b);
}

/**
 * The ages a profile can be limited to: those between the lowest (only
 * all-ages titles) and the highest (no limit at all) of the system.
 */
export function limitAges(system: RatingSystem): number[] {
  const ages = ratingAges(system);
  return ages.slice(1, -1);
}

/**
 * The label for `age`: the system's label(s) for that age, else those of the
 * nearest lower age that has one (a rating set under another country). Labels
 * of the same age are joined ("G / TV-G"). Undefined below every label.
 */
export function ratingLabel(system: RatingSystem | undefined, age: number): { label: string; age: number } | undefined {
  if (!system) return undefined;
  const lower = ratingAges(system).filter((a) => a <= age);
  if (lower.length === 0) return undefined;
  const at = lower[lower.length - 1];
  const labels = [...new Set(system.levels.filter((l) => l.age === at).map((l) => l.label))];
  return { label: labels.join(" / "), age: at };
}

/** The name of a country (ISO 3166-1 alpha-2) in the UI language, or the code. */
export function countryName(code: string): string {
  try {
    return new Intl.DisplayNames([lang()], { type: "region" }).of(code.toUpperCase()) ?? code;
  } catch {
    return code;
  }
}
