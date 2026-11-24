// GET /settings, shared: the navigation (server name), Overview (the address
// in use) and Settings ask for it on the same page load; one request serves
// them all. A request on its way is always joined; an answer is reused for a
// short while (maxAgeMs), so a later page still sees fresh settings. A PUT
// /settings answer is newer than any GET asked for before it: such a GET's
// late answer neither replaces it nor is handed out.
import { api, onApiSuccess } from "./api/client";
import type { Settings } from "./api/types";

/** How long an answer is reused by default. */
export const settingsMaxAgeMs = 10_000;

let cached: { settings: Settings; at: number } | undefined;
let current: Promise<Settings> | undefined;
// Bumped by forgetSettings (sign-out): an answer to an older request is not kept.
let generation = 0;
// Bumped by every stored PUT answer: a GET asked for before it is older.
let stores = 0;

/**
 * The settings: an answer younger than `maxAgeMs` (0: only one asked for
 * from now on), the request on its way, or a new GET /settings. Rejects
 * with the ApiError when that fails.
 */
export function loadSettings(maxAgeMs = settingsMaxAgeMs): Promise<Settings> {
  if (current) return current;
  if (cached && Date.now() - cached.at < maxAgeMs) return Promise.resolve(cached.settings);
  const gen = generation;
  const asked = stores;
  const p = api<Settings>("GET", "/settings").then(
    (settings) => {
      done();
      if (gen !== generation) return settings;
      // A PUT answered meanwhile: its settings are newer.
      if (stores !== asked && cached) return cached.settings;
      cached = { settings, at: Date.now() };
      return settings;
    },
    (e: unknown) => {
      done();
      throw e;
    },
  );
  current = p;
  function done() {
    if (current === p) current = undefined;
  }
  return p;
}

/** The last settings known this session, however old (undefined if none). */
export function cachedSettings(): Settings | undefined {
  return cached?.settings;
}

/** Keeps what PUT /settings answered, for the next loadSettings. */
export function storeSettings(settings: Settings): void {
  stores++;
  cached = { settings, at: Date.now() };
}

// Every successful PUT /settings (Settings, the setup steps…) answers with
// the settings as saved: keep those.
onApiSuccess((method, path, data) => {
  if (method === "PUT" && path === "/settings" && data && typeof data === "object") storeSettings(data as Settings);
});

/** Forgets the settings (on sign-out; tests). */
export function forgetSettings(): void {
  generation++;
  cached = undefined;
  current = undefined;
}
