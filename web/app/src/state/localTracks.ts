// SDK v0.1.0 remembered the chosen tracks per profile in this browser (yomi.tracks.<profileId>).
// The server picks them now (profile defaults, per-title choice): the old keys are dropped once
// at start-up.

const PREFIX = "yomi.tracks.";

/** Removes every localStorage key starting with "yomi.tracks.". */
export function forgetLocalTracks(): void {
  try {
    const store = window.localStorage;
    const keys: string[] = [];
    for (let i = 0; i < store.length; i++) {
      const k = store.key(i);
      if (k?.startsWith(PREFIX)) keys.push(k);
    }
    for (const k of keys) store.removeItem(k);
  } catch {
    // Storage blocked: nothing to forget.
  }
}
