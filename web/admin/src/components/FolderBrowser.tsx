// Browses the folders inside the media folder (GET /folders) to choose a
// library folder. It starts at `value` when that is inside the media
// folder, else at the media folder itself. Clicking a folder opens it and
// makes it the value; the breadcrumb leads back up. Folders that are (in or
// around) a library already, or that the server can't read, can't be chosen;
// when editing a library, `ignorePath` (its own folder) and the folders inside
// it don't count as in use. "Use this folder" chooses the shown folder itself;
// it is disabled ("In use") when that folder is, contains or is inside another
// library (from GET /libraries; when that fails the server checks on save).
// After a navigation by the user, the focus moves to the first folder of the
// new listing (the list itself when none can be chosen) and the folder is
// announced; the initial load leaves the focus alone.
import { createSignal, createUniqueId, For, onMount, Show, untrack } from "solid-js";
import { api, toApiError, type ApiError } from "../api/client";
import type { Folder, FolderListing, Library } from "../api/types";
import { errorText, t } from "../i18n";
import Button from "./Button";
import ErrorText from "./ErrorText";
import Icon from "./Icon";
import Spinner from "./Spinner";

export interface FolderBrowserProps {
  /** The chosen folder (absolute path). */
  value: string;
  onChange(path: string): void;
  /** The folder of the library being edited: it and its subfolders are not "in use". */
  ignorePath?: string;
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
  return prev === text ? `${text}\u200b` : text;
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

function fetchListing(path?: string): Promise<FolderListing> {
  return api<FolderListing>("GET", path === undefined ? "/folders" : `/folders?path=${encodeURIComponent(path)}`);
}

function countText(f: Folder, inUse: boolean): string {
  if (f.unreadable) return t("folders.unreadable");
  if (inUse) return t("folders.inUse");
  if (f.videoFiles > 0) return t("folders.videoFiles", { count: f.videoFiles, n: f.videoFilesCapped ? `${f.videoFiles}+` : f.videoFiles });
  if (f.subfolders > 0) return t("folders.subfolders", { count: f.subfolders, n: f.subfolders });
  return t("folders.empty");
}

export default function FolderBrowser(props: FolderBrowserProps) {
  const [listing, setListing] = createSignal<FolderListing>();
  // The media folder, known from a listing without a parent.
  const [root, setRoot] = createSignal<string>();
  const [error, setError] = createSignal<ApiError>();
  const [loading, setLoading] = createSignal(true);
  // Text of the polite live region, set after a navigation by the user.
  const [announcement, setAnnouncement] = createSignal("");
  // Folders of the other libraries (empty until loaded or when that failed).
  const [libraryPaths, setLibraryPaths] = createSignal<string[]>([]);
  const inUseId = createUniqueId();
  let listEl: HTMLDivElement | undefined;
  // Only the answer to the latest request is shown.
  let seq = 0;
  // The folder of the latest request (undefined: the media folder), for a retry.
  let requested: string | undefined;

  function accept(l: FolderListing) {
    if (l.parent === null) setRoot(l.path);
    setListing(l);
  }

  /** Moves the focus into the shown listing and announces it. */
  function focusListing(l: FolderListing) {
    const first = listEl?.querySelector<HTMLButtonElement>("button:not(:disabled)");
    (first ?? listEl)?.focus();
    setAnnouncement((prev) => nextAnnouncement(prev, t("folders.announce", { path: l.path, count: l.folders.length })));
  }

  /** Opens `path` (undefined: the media folder) on the user's request. */
  async function navigate(path?: string) {
    const l = await open(path);
    if (l) focusListing(l);
  }

  /** Opens `path` (undefined: the media folder). */
  async function open(path?: string): Promise<FolderListing | undefined> {
    const my = ++seq;
    requested = path;
    setLoading(true);
    setError(undefined);
    try {
      const l = await fetchListing(path);
      if (my !== seq) return undefined;
      accept(l);
      return l;
    } catch (e) {
      if (my === seq) setError(toApiError(e));
      return undefined;
    } finally {
      if (my === seq) setLoading(false);
    }
  }

  onMount(() => {
    api<Library[]>("GET", "/libraries").then(
      (libs) => setLibraryPaths(libs.map((l) => l.path)),
      // The server rejects an overlapping folder on save anyway.
      () => {},
    );
  });

  onMount(async () => {
    const initial = untrack(() => props.value.trim());
    const media = await open();
    if (!media || initial === "" || initial === media.path || !isInside(initial, media.path)) return;
    const my = ++seq;
    setLoading(true);
    try {
      const l = await fetchListing(initial);
      if (my === seq) accept(l);
    } catch {
      // Gone or unreadable: stay at the media folder.
    } finally {
      if (my === seq) setLoading(false);
    }
  });

  /** Whether `f` is in use by a library other than the one being edited. */
  const inUse = (f: Folder) => f.inUse && !(props.ignorePath && isInside(f.path, props.ignorePath));

  /** Whether the folder `path` is, contains or is inside a library other than the edited one. */
  const overlaps = (path: string) =>
    libraryPaths()
      .map(trimSlash)
      .some((lib) => (props.ignorePath === undefined || lib !== trimSlash(props.ignorePath)) && (isInside(path, lib) || isInside(lib, path)));

  function choose(f: Folder) {
    props.onChange(f.path);
    void navigate(f.path);
  }

  const crumbs = () => {
    const l = listing();
    return l ? crumbsOf(l.path, root()) : [];
  };

  return (
    <div class="folder-browser">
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
        <Show when={listing()}>
          {(l) => (
            <>
              <Show when={overlaps(l().path)}>
                <span id={inUseId} class="folder-meta">
                  {t("folders.inUse")}
                </span>
              </Show>
              <Button
                size="sm"
                disabled={overlaps(l().path)}
                aria-describedby={overlaps(l().path) ? inUseId : undefined}
                onClick={() => props.onChange(l().path)}
              >
                {t("folders.useThis")}
              </Button>
            </>
          )}
        </Show>
      </div>
      <Show when={error()}>
        {(e) => (
          <div class="folder-error">
            <ErrorText>{errorText(e())}</ErrorText>
            <Button size="sm" onClick={() => void navigate(requested)}>
              {t("common.retry")}
            </Button>
          </div>
        )}
      </Show>
      <div ref={listEl} role="group" class="folder-list" tabindex="-1" aria-label={t("folders.label", { path: listing()?.path ?? "" })}>
        <Show when={listing()}>
          {(l) => (
            <For each={l().folders} fallback={<p class="folder-none">{t("folders.none")}</p>}>
              {(f) => (
                <button
                  type="button"
                  class="folder-row"
                  classList={{ "folder-row-chosen": f.path === props.value }}
                  disabled={inUse(f) || f.unreadable}
                  onClick={() => choose(f)}
                >
                  <Icon name="folder" size={18} />
                  <span class="folder-name">{f.name}</span>
                  <span class="folder-meta">{countText(f, inUse(f))}</span>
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
