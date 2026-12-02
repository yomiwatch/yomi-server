// When to offer "put Yomi on your home screen". The decision is a pure function
// (installHint); the rest reads the device and remembers the answer in
// localStorage (the "yomi." prefix), per device, never in the profile session.
import { createStorage, type KeyValueStore } from "@yomiwatch/sdk/storage";

const DAY = 24 * 60 * 60 * 1000;
const LATER_KEY = "installHintUntil";
const DONE_KEY = "installHint";

export interface InstallEnv {
  phone: boolean;
  standalone: boolean;
  ios: boolean;
  /** A beforeinstallprompt event is saved (Android Chrome). */
  canPrompt: boolean;
  now: number;
  /** After "Not now": the time before which the sheet stays hidden. */
  hiddenUntil: number | null;
  /** After "Got it". */
  done: boolean;
}

export function installHint(env: InstallEnv): "ios" | "android" | null {
  if (!env.phone || env.standalone || env.done) return null;
  if (env.hiddenUntil !== null && env.now < env.hiddenUntil) return null;
  if (env.ios) return "ios";
  return env.canPrompt ? "android" : null;
}

export function dismissInstallHint(kind: "later" | "done", store: KeyValueStore, now: number): void {
  if (kind === "later") store.set(LATER_KEY, String(now + 30 * DAY));
  else store.set(DONE_KEY, "done");
}

export function readInstallState(store: KeyValueStore): Pick<InstallEnv, "hiddenUntil" | "done"> {
  const until = Number(store.get(LATER_KEY));
  return { hiddenUntil: Number.isFinite(until) && until > 0 ? until : null, done: store.get(DONE_KEY) === "done" };
}

/** iPhone and iPad, and an iPad that reports itself as a Mac (a Mac with a touch screen). */
export function isIos(userAgent: string, maxTouchPoints: number): boolean {
  return /iPhone|iPad|iPod/.test(userAgent) || (/Macintosh/.test(userAgent) && maxTouchPoints > 1);
}

export const installStore: KeyValueStore = createStorage(() => localStorage);

// The event Chrome fires when the app is installable. Kept until the user taps "Install".
interface BeforeInstallPromptEvent extends Event {
  prompt(): Promise<void>;
}
let saved: BeforeInstallPromptEvent | null = null;

/** Starts listening; call once at startup, before the sign-in finishes. */
export function listenForInstallPrompt(): void {
  window.addEventListener("beforeinstallprompt", (e) => {
    e.preventDefault();
    saved = e as BeforeInstallPromptEvent;
  });
  window.addEventListener("appinstalled", () => {
    saved = null;
  });
}

/** Opens the browser's install dialog, or null when it is not available. */
export function savedPrompt(): (() => Promise<void>) | null {
  const e = saved;
  if (!e) return null;
  return async () => {
    saved = null;
    await e.prompt();
  };
}

export function readInstallEnv(store: KeyValueStore = installStore): InstallEnv {
  const standalone =
    window.matchMedia("(display-mode: standalone)").matches || (navigator as Navigator & { standalone?: boolean }).standalone === true;
  return {
    phone: window.matchMedia("(pointer: coarse) and (max-width: 767px)").matches,
    standalone,
    ios: isIos(navigator.userAgent, navigator.maxTouchPoints),
    canPrompt: saved !== null,
    now: Date.now(),
    ...readInstallState(store),
  };
}
