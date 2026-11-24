// The folder picker: browses the folders inside the media folder
// (GET /folders) to choose a library folder. It starts at `value` when that
// is inside the media folder, else at the media folder itself.
// Clicking a folder only opens it; the breadcrumb leads back up. The head
// shows what the shown folder itself holds ("12 folders, 3 video files
// here") and "Use this folder", which chooses it (onChoose). That is
// disabled ("In use") when the shown folder is, contains or is inside
// another library (from GET /libraries; when that fails the server checks on
// save). A folder that is a library or inside one can't be opened ("In
// use"); one that only contains a library can, to reach the folders beside
// it. That is decided from GET /libraries; until it answers (or when it
// failed) the server's inUse (is, contains or is inside) counts instead.
// When editing a library, `ignorePath` (its own folder) and the folders
// inside it don't count as in use.
// The list has a fixed height and scrolls; the filter box asks the server
// for the folders whose name contains the text (GET /folders?q=), so a huge
// folder stays usable. The server sends at most 1000; beyond that a note
// says to filter.
// The filter applies to the folder last asked for (also while it is still
// loading); only the answer to the latest request is shown.
// After a navigation by the user, the focus moves to the first folder of the
// new listing (the list itself when none can be opened) and the folder is
// announced; the initial load and filtering leave the focus alone. With
// `focusFilter` the filter box takes the focus when the picker opens; with
// `onClose`, Escape inside the picker closes it (and not a dialog around it).
import { createSignal, createUniqueId, For, onCleanup, onMount, Show, untrack } from "solid-js";
import { api, toApiError, type ApiError } from "../api/client";
import type { Folder, FolderListing, Library } from "../api/types";
import { errorText, t } from "../i18n";
import { fetchQuery } from "../queries";
import Button from "./Button";
import ErrorText from "./ErrorText";
import Icon from "./Icon";
import Spinner from "./Spinner";

/** Typing pause before the filter asks the server. */
export const filterDebounceMs = 250;

export interface FolderBrowserProps {
  /** The chosen folder (absolute path): where to start, and marked in the list. */
  value: string;
  /** "Use this folder": the shown folder was chosen. */
  onChoose(path: string): void;
  /** The folder of the library being edited: it and its subfolders are not "in use". */
  ignorePath?: string;
  /** Id of the picker's root element (for aria-controls). */
  id?: string;
  /** Focus the filter box when the picker opens. */
  focusFilter?: boolean;
  /** Escape inside the picker: close it. */
  onClose?(): void;
}

/** `path` without trailing slashes ("/" stays "/"). */
export function trimSlash(path: string): string {
  const t = path.replace(/\/+$/, "");
  return t === "" && path !== "" ? "/" : t;
}

/** Whether `path` is `root` or a folder inside it. */
export function isInside(path: string, root: string): boolean {
  if (path === root) return true;
  return path.startsWith(root.endsWith("/") ? root : `${root}/`);
}

/**
 * The text for a live region that last said `prev`: `text`, or for a repeat
 * `text` with a zero-width space toggled, so the region changes and screen
 * readers read it again.
 */
export function nextAnnouncement(prev: string, text: string): string {
  return prev === text ? `${text}​` : text;
}

interface Crumb {
  label: string;
  path: string;
}

/** The breadcrumb from the media folder `root` down to `path`. */
function crumbsOf(path: string, root: string | undefined): Crumb[] {
  if (root === undefined || !isInside(path, root)) return [{ label: path, path }];
  const crumbs: Crumb[] = [{ label: root, path: root }];
  let at = root;
  for (const name of path.slice(root.length).split("/").filter(Boolean)) {
    at = at.endsWith("/") ? at + name : `${at}/${name}`;
    crumbs.push({ label: name, path: at });
  }
  return crumbs;
}

function fetchListing(path: string | undefined, q: string): Promise<FolderListing> {
  const params = new URLSearchParams();
  if (path !== undefined) params.set("path", path);
  if (q !== "") params.set("q", q);
  const qs = params.toString();
  return api<FolderListing>("GET", qs ? `/folders?${qs}` : "/folders");
}

/** "12 folders, 3 video files here". */
function contentsText(l: FolderListing): string {
  return t("folders.contents", {
    folders: t("folders.subfolders", { count: l.subfolders, n: l.subfolders }),
    videos: t("folders.videoFiles", { count: l.videoFiles, n: l.videoFiles }),
  });
}

export default function FolderBrowser(props: FolderBrowserProps) {
  const [listing, setListing] = createSignal<FolderListing>();
  // The media folder, known from a listing without a parent.
  const [root, setRoot] = createSignal<string>();
  const [error, setError] = createSignal<ApiError>();
  const [loading, setLoading] = createSignal(true);
  // The filter text as typed, and the one the shown listing was asked with.
  const [filter, setFilter] = createSignal("");
  const [shownFilter, setShownFilter] = createSignal("");
  // Text of the polite live region, set after a navigation by the user.
  const [announcement, setAnnouncement] = createSignal("");
  // Folders of all libraries (undefined until loaded or when that failed).
  const [libraryPaths, setLibraryPaths] = createSignal<string[]>();
  const inUseId = createUniqueId();
  const filterId = createUniqueId();
  let listEl: HTMLDivElement | undefined;
  let filterEl: HTMLInputElement | undefined;
  let filterTimer: ReturnType<typeof setTimeout> | undefined;
  // Only the answer to the latest request is shown.
  let seq = 0;
  // The folder of the latest request (undefined: the media folder), for a retry.
  let requested: string | undefined;

  function cancelFilter() {
    if (filterTimer !== undefined) clearTimeout(filterTimer);
    filterTimer = undefined;
  }
  onCleanup(() => {
    cancelFilter();
    seq++;
  });

  function accept(l: FolderListing, q: string) {
    if (l.parent === null) setRoot(l.path);
    setListing(l);
    setShownFilter(q);
  }

  function announce(l: FolderListing) {
    setAnnouncement((prev) => nextAnnouncement(prev, t("folders.announce", { path: l.path, count: l.folders.length })));
  }

  /** Moves the focus into the shown listing and announces it. */
  function focusListing(l: FolderListing) {
    const first = listEl?.querySelector<HTMLButtonElement>("button:not(:disabled)");
    (first ?? listEl)?.focus();
    if (listEl) listEl.scrollTop = 0;
    announce(l);
  }

  /** Lists `path` (undefined: the media folder) with the filter `q`. */
  async function open(path: string | undefined, q: string): Promise<FolderListing | undefined> {
    const my = ++seq;
    requested = path;
    setLoading(true);
    setError(undefined);
    try {
      const l = await fetchListing(path, q);
      if (my !== seq) return undefined;
      requested = l.path;
      accept(l, q);
      return l;
    } catch (e) {
      if (my === seq) setError(toApiError(e));
      return undefined;
    } finally {
      if (my === seq) setLoading(false);
    }
  }

  /** Opens `path` (undefined: the media folder) on the user's request; the filter starts empty. */
  async function navigate(path?: string) {
    cancelFilter();
    setFilter("");
    const l = await open(path, "");
    if (l) focusListing(l);
  }

  /** Lists the folder last asked for (shown or still loading) with the typed filter. */
  async function applyFilter() {
    cancelFilter();
    const l = await open(requested, filter().trim());
    if (l) announce(l);
  }

  function onFilterInput(value: string) {
    setFilter(value);
    cancelFilter();
    filterTimer = setTimeout(() => void applyFilter(), filterDebounceMs);
  }

  onMount(() => {
    // Shared with the page (Libraries, the first-start step) when it asks too.
    fetchQuery<Library[]>("/libraries").then(
      (libs) => setLibraryPaths(libs.map((l) => l.path)),
      // The server rejects an overlapping folder on save anyway.
      () => {},
    );
  });

  onMount(async () => {
    if (untrack(() => props.focusFilter)) filterEl?.focus();
    const initial = untrack(() => props.value.trim());
    const media = await open(undefined, "");
    if (!media || initial === "" || initial === media.path || !isInside(initial, media.path)) return;
    const my = ++seq;
    requested = initial;
    setLoading(true);
    try {
      const l = await fetchListing(initial, "");
      if (my === seq) accept(l, "");
    } catch {
      // Gone or unreadable: stay at the media folder.
      if (my === seq) requested = media.path;
    } finally {
      if (my === seq) setLoading(false);
    }
  });

  function onKeyDown(e: KeyboardEvent) {
    if (e.key !== "Escape" || !props.onClose) return;
    e.preventDefault();
    e.stopPropagation();
    props.onClose();
  }

  /** The folders of the libraries other than the edited one (undefined: not known). */
  const otherLibraries = () => {
    const ignore = props.ignorePath === undefined ? undefined : trimSlash(props.ignorePath);
    return libraryPaths()
      ?.map(trimSlash)
      .filter((lib) => lib !== ignore);
  };

  /**
   * Whether the row `f` can't be opened: it is or is inside a library other
   * than the edited one. Without the libraries, the server's inUse counts.
   */
  const inUse = (f: Folder) => {
    const libs = otherLibraries();
    if (libs) return libs.some((lib) => isInside(f.path, lib));
    return f.inUse && !(props.ignorePath && isInside(f.path, trimSlash(props.ignorePath)));
  };

  /** Whether the folder `path` is, contains or is inside a library other than the edited one. */
  const overlaps = (path: string) => (otherLibraries() ?? []).some((lib) => isInside(path, lib) || isInside(lib, path));

  const crumbs = () => {
    const l = listing();
    return l ? crumbsOf(l.path, root()) : [];
  };

  return (
    <div class="folder-browser" id={props.id} data-own-escape={props.onClose ? "" : undefined} on:keydown={onKeyDown}>
      <div class="folder-head">
        <nav class="folder-crumbs" aria-label={t("folders.location")}>
          <ol>
            <For each={crumbs()}>
              {(c, i) => (
                <li>
                  <Show when={i() < crumbs().length - 1} fallback={<span aria-current="location">{c.label}</span>}>
                    <button type="button" class="folder-crumb" onClick={() => void navigate(c.path)}>
                      {c.label}
                    </button>
                  </Show>
                </li>
              )}
            </For>
          </ol>
        </nav>
        <Show when={loading()}>
          <Spinner size={16} label={t("common.loading")} />
        </Show>
      </div>
      <Show when={listing()}>
        {(l) => (
          <div class="folder-choose">
            <span class="folder-contents">{contentsText(l())}</span>
            <Show when={overlaps(l().path)}>
              <span id={inUseId} class="folder-meta">
                {t("folders.inUse")}
              </span>
            </Show>
            <Button
              size="sm"
              variant="primary"
              disabled={overlaps(l().path)}
              aria-describedby={overlaps(l().path) ? inUseId : undefined}
              onClick={() => props.onChoose(l().path)}
            >
              {t("folders.useThis")}
            </Button>
          </div>
        )}
      </Show>
      <div class="folder-filter">
        <label class="sr-only" for={filterId}>
          {t("folders.filter")}
        </label>
        <input
          ref={filterEl}
          id={filterId}
          class="input folder-filter-input"
          type="search"
          placeholder={t("folders.filter")}
          autocomplete="off"
          autocapitalize="none"
          spellcheck={false}
          value={filter()}
          onInput={(e) => onFilterInput(e.currentTarget.value)}
          onKeyDown={(e) => {
            // Inside the library form: filter now instead of submitting it.
            if (e.key === "Enter") {
              e.preventDefault();
              void applyFilter();
            }
          }}
        />
      </div>
      <Show when={error()}>
        {(e) => (
          <div class="folder-error">
            <ErrorText>{errorText(e())}</ErrorText>
            <Button size="sm" onClick={() => void (filter().trim() !== "" ? applyFilter() : navigate(requested))}>
              {t("common.retry")}
            </Button>
          </div>
        )}
      </Show>
      <div ref={listEl} role="group" class="folder-list" tabindex="-1" aria-label={t("folders.label", { path: listing()?.path ?? "" })}>
        <Show when={listing()}>
          {(l) => (
            <For
              each={l().folders}
              fallback={<p class="folder-none">{shownFilter() ? t("folders.noMatch", { q: shownFilter() }) : t("folders.none")}</p>}
            >
              {(f) => (
                <button
                  type="button"
                  class="folder-row"
                  classList={{ "folder-row-chosen": f.path === props.value }}
                  disabled={inUse(f)}
                  onClick={() => void navigate(f.path)}
                >
                  <Icon name="folder" size={18} />
                  <span class="folder-name">{f.name}</span>
                  <Show when={inUse(f)}>
                    <span class="folder-meta">{t("folders.inUse")}</span>
                  </Show>
                  <Show when={f.hasSubfolders && !inUse(f)}>
                    <Icon name="chevronRight" size={16} class="folder-more" />
                  </Show>
                </button>
              )}
            </For>
          )}
        </Show>
      </div>
      <p class="sr-only" aria-live="polite">
        {announcement()}
      </p>
      <Show when={listing()?.truncated}>
        <p class="folder-note">{t("folders.truncated")}</p>
      </Show>
    </div>
  );
}
