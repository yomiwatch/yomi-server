// The save logic every settings page shares: load GET /settings into the
// page's inputs, notice unsaved input (dirty), send only the changed fields
// with PUT /settings, show "Settings saved." for a while, discard, and ask
// before leaving with unsaved input. A page supplies how its inputs map to
// the settings (fill / changes) and renders <SaveBar form={…} />. Input
// saved elsewhere than PUT /settings can join the same Save (extra).
import { createSignal, onCleanup, onMount, type Accessor } from "solid-js";
import { api, ApiError, toApiError } from "./api/client";
import type { Settings } from "./api/types";
import { createDiscardGuard, type DiscardGuard } from "./components/DiscardGuard";
import { createAction, type Action } from "./forms";
import { cachedSettings, loadSettings } from "./settings";

export { settingsSections, type SettingsSection } from "./settingsSections";

/** How long "Settings saved." stays in the bar. */
export const savedNoticeMs = 4_000;

export interface SettingsFormOptions<C extends object> {
  /** Puts the server's values in the inputs (after loading, saving, discarding). */
  fill: (s: Settings) => void;
  /** The changed fields (the PUT body); undefined when an input is invalid. */
  changes: (s: Settings) => C | undefined;
  /** Runs before saving; false blocks the save (the page shows its own error). */
  check?: (s: Settings, c: C) => boolean;
  /** Input that is dirty without being a field to send (e.g. a choice not yet typed into). */
  alsoDirty?: (s: Settings) => boolean;
  /** Runs when `changes` returns undefined (invalid input): show the error, focus the field. */
  onInvalid?: () => void;
  /** Runs after a failed save (the error is also in `save.error()`). */
  onError?: (e: ApiError) => void;
  /** Runs after a successful save, with the saved settings. */
  onSaved?: (s: Settings, c: C) => void;
  /** Where the focus goes after Discard (the bar goes away); default: nowhere. */
  focusAfterDiscard?: () => HTMLElement | undefined;
  /**
   * Input the page saves with a request of its own, in the same Save:
   * after PUT /settings (sent only when a setting changed), and not when
   * that failed.
   */
  extra?: ExtraInput;
}

/** Input of a settings page that is not saved with PUT /settings. */
export interface ExtraInput {
  /** It changed: Save would send it. */
  dirty: () => boolean;
  /** Sends it; a failure shows like a failed PUT /settings. */
  save: () => Promise<void>;
  /** Puts the saved values back (Discard). */
  discard: () => void;
}

export interface SettingsForm<C extends object = object> {
  /** The settings as last loaded or saved. */
  settings: Accessor<Settings | undefined>;
  loadError: Accessor<ApiError | undefined>;
  /** Fetches the settings again (also runs once when the page mounts). */
  load: () => Promise<void>;
  /** Input that Save would still send (the save bar shows while true). */
  dirty: Accessor<boolean>;
  save: Action<[object], Settings>;
  /** "Settings saved." is showing. */
  saved: Accessor<boolean>;
  /**
   * Saves these changes (after the page's own confirmation, say): the tail of
   * submit, with the saved notice, focus handling and onError.
   */
  saveChanges: (c: C) => Promise<void>;
  /** The form's onSubmit. */
  submit: (e: SubmitEvent) => Promise<void>;
  /** Puts the saved settings back in the inputs. */
  discard: () => void;
  /** Puts settings the page saved by itself (not with Save) in the form and its inputs. */
  fill: (s: Settings) => void;
  guard: DiscardGuard;
  /** For SaveBar: the bar and the saved notice, to keep the focus when Save goes away. */
  bindBar: (el: HTMLElement) => void;
  bindNotice: (el: HTMLElement) => void;
}

/** Creates the shared form logic of one settings page (call in the component). */
export function createSettingsForm<C extends object>(opts: SettingsFormOptions<C>): SettingsForm<C> {
  const [settings, setSettings] = createSignal<Settings>();
  const [loadError, setLoadError] = createSignal<ApiError>();
  const [saved, setSaved] = createSignal(false);
  let savedTimer: ReturnType<typeof setTimeout> | undefined;
  let bar: HTMLElement | undefined;
  let notice: HTMLElement | undefined;
  onCleanup(() => clearTimeout(savedTimer));

  function fill(s: Settings) {
    setSettings(s);
    opts.fill(s);
  }

  const dirty = () => {
    const s = settings();
    if (!s) return false;
    const c = opts.changes(s);
    if (!c || Object.keys(c).length > 0) return true;
    return (opts.alsoDirty?.(s) ?? false) || (opts.extra?.dirty() ?? false);
  };
  const guard = createDiscardGuard(dirty);

  async function load() {
    setLoadError(undefined);
    try {
      const s = await loadSettings(0);
      // Shown from an earlier visit and changed meanwhile: keep the input.
      if (dirty()) return;
      fill(s);
    } catch (e) {
      setLoadError(toApiError(e));
    }
  }
  // Settings known from an earlier visit show at once; load() refreshes them.
  const kept = cachedSettings();
  if (kept) fill(kept);
  onMount(() => void load());

  function showSaved() {
    setSaved(true);
    clearTimeout(savedTimer);
    savedTimer = setTimeout(() => setSaved(false), savedNoticeMs);
  }

  const save = createAction(async (c: object) => {
    let s = settings()!;
    if (Object.keys(c).length > 0) {
      s = await api<Settings>("PUT", "/settings", c);
      fill(s);
      opts.onSaved?.(s, c as C);
    }
    if (opts.extra?.dirty()) await opts.extra.save();
    return s;
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const s = settings();
    if (!s) return;
    setSaved(false);
    const c = opts.changes(s);
    if (!c) {
      opts.onInvalid?.();
      return;
    }
    if (opts.check && !opts.check(s, c)) {
      save.reset();
      return;
    }
    if (Object.keys(c).length === 0 && !opts.extra?.dirty()) {
      showSaved();
      return;
    }
    await saveChanges(c);
  }

  async function saveChanges(c: C) {
    // Save disappears with the bar: the focus goes on to "Settings saved.".
    const focusInBar = !!bar && bar.contains(document.activeElement);
    await save.run(c);
    const err = save.error();
    if (err) {
      opts.onError?.(err);
      return;
    }
    showSaved();
    if (focusInBar) notice?.focus();
  }

  function discard() {
    const s = settings();
    if (!s) return;
    fill(s);
    opts.extra?.discard();
    save.reset();
    setSaved(false);
    opts.focusAfterDiscard?.()?.focus({ preventScroll: true });
  }

  return {
    settings,
    loadError,
    load,
    dirty,
    save,
    saved,
    saveChanges,
    submit,
    discard,
    fill,
    guard,
    bindBar: (el) => (bar = el),
    bindNotice: (el) => (notice = el),
  };
}
