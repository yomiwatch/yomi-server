// Adds a library (or changes `existing`) and starts its scan: kind cards
// (movies / series), the folder as text with a Browse button that opens the
// folder picker (FolderBrowser) below it, and a disclosure on mapping
// folders into the container. Browse moves the focus into the picker (its
// filter box); Escape there closes it and returns to Browse. "Use this
// folder" in the picker fills the field, closes the picker, says
// "Chosen: <path>" and moves the focus to the submit button. Submit sends
// POST /libraries (PUT /libraries/{id} when editing), then
// POST /libraries/{id}/scan. When the library was saved but the scan could
// not start, the library stays (onSaved tells the caller) and the error is
// shown; submitting again retries only what is still needed.
// Used on the first-start library step and in the Libraries dialog.
import { createSignal, createUniqueId, For, Show } from "solid-js";
import { api, ApiError } from "../api/client";
import type { Household, Library, LibraryKind } from "../api/types";
import { createAction } from "../forms";
import { errorText, t, tParts } from "../i18n";
import Button from "./Button";
import ErrorText from "./ErrorText";
import FolderBrowser from "./FolderBrowser";
import Icon from "./Icon";

export interface LibraryFormProps {
  /** Called once the library is saved and its scan started. */
  onDone(library: Library): void;
  /** The library to change; without it a new one is added. */
  existing?: Library;
  /**
   * The households a new library can be shown to: with this, a checkbox per
   * household (all checked) and the choice is sent as `householdIds`.
   * Ignored when editing (a household chooses its libraries itself).
   */
  households?: Household[];
  /** Called whenever the library was saved (also when its scan then failed to start). */
  onSaved?(library: Library): void;
  /**
   * Gets, once, whether the form holds input that is not saved yet (for a
   * "Discard changes?" guard around it).
   */
  dirtyRef?(dirty: () => boolean): void;
}

// Server errors shown at the folder field; others go below the form.
const folderErrors = new Set([
  "path_not_absolute",
  "path_outside_media",
  "path_not_folder",
  "path_overlaps_library",
  "library_exists",
  "folder_not_found",
  "folder_not_readable",
]);

const kinds: { kind: LibraryKind; icon: "film" | "series" }[] = [
  { kind: "movies", icon: "film" },
  { kind: "series", icon: "series" },
];

export default function LibraryForm(props: LibraryFormProps) {
  // Props are read once: the form edits its own copy.
  const initial = props.existing;
  const [kind, setKind] = createSignal<LibraryKind>(initial?.kind ?? "movies");
  const [path, setPath] = createSignal(initial?.path ?? "");
  const [check, setCheck] = createSignal<string>();
  // The library as last saved on the server (the existing one, or the one
  // added by an earlier submit whose scan failed to start).
  const [saved, setSaved] = createSignal<Library | undefined>(initial);
  // Whether the folder picker is open, and the folder last chosen in it.
  const [browsing, setBrowsing] = createSignal(false);
  const [chosen, setChosen] = createSignal<string>();
  // The households that see a new library; all by default.
  const choosable = () => (initial ? undefined : props.households);
  const [householdIds, setHouseholdIds] = createSignal<number[] | undefined>();
  const seenBy = () => householdIds() ?? choosable()?.map((h) => h.id) ?? [];
  const radioName = createUniqueId();
  const folderId = createUniqueId();
  const pickerId = createUniqueId();
  const browseId = `${folderId}-browse`;
  const chosenId = `${folderId}-chosen`;
  const errorId = `${folderId}-error`;
  let formEl: HTMLFormElement | undefined;

  props.dirtyRef?.(() => {
    const base = saved() ?? { kind: "movies", path: "" };
    const all = choosable();
    const households = all !== undefined && seenBy().length !== all.length;
    return kind() !== base.kind || path().trim() !== base.path || households;
  });

  const action = createAction(async (k: LibraryKind, p: string): Promise<Library> => {
    let lib = saved();
    if (!lib) {
      const body = choosable() ? { kind: k, path: p, householdIds: seenBy() } : { kind: k, path: p };
      lib = await api<Library>("POST", "/libraries", body);
    } else if (lib.kind !== k || lib.path !== p) {
      lib = await api<Library>("PUT", `/libraries/${lib.id}`, { kind: k, path: p });
    }
    if (lib !== saved()) {
      setSaved(lib);
      props.onSaved?.(lib);
    }
    try {
      await api("POST", `/libraries/${lib.id}/scan`);
    } catch (e) {
      // A scan that is already running is as good as a started one.
      if (!(e instanceof ApiError && e.code === "library_scanning")) throw e;
    }
    return lib;
  });

  const folderError = () => {
    const e = action.error();
    return check() ?? (e && folderErrors.has(e.code) ? errorText(e) : undefined);
  };
  const otherError = () => {
    const e = action.error();
    return e && !folderErrors.has(e.code) ? errorText(e) : undefined;
  };

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const p = path().trim();
    if (p === "") {
      setCheck(t("library.folderRequired"));
      return;
    }
    setCheck(undefined);
    const lib = await action.run(kind(), p);
    if (lib) props.onDone(lib);
  }

  function choose(p: string) {
    setPath(p);
    setChosen(p);
    setCheck(undefined);
    setBrowsing(false);
    formEl?.querySelector<HTMLButtonElement>("button[type=submit]")?.focus();
  }

  /** "Chosen: <path>" while the field still holds the folder chosen in the picker. */
  const chosenText = () => {
    const c = chosen();
    return c !== undefined && c === path().trim() ? t("library.chosen", { path: c }) : "";
  };

  return (
    <form ref={formEl} class="form library-form" onSubmit={submit} novalidate>
      <fieldset class="kind-fieldset">
        <legend class="field-label">{t("library.kindLegend")}</legend>
        <div class="kind-cards">
          <For each={kinds}>
            {(k) => (
              <label class="kind-card" classList={{ "kind-card-checked": kind() === k.kind }}>
                <input type="radio" autocomplete="off" name={radioName} value={k.kind} checked={kind() === k.kind} onChange={() => setKind(k.kind)} />
                <Icon name={k.icon} size={24} />
                <span class="kind-text">
                  <span class="kind-title">{t(`library.kind.${k.kind}`)}</span>
                  <span class="kind-hint">{t(`library.kind.${k.kind}Hint`)}</span>
                </span>
              </label>
            )}
          </For>
        </div>
      </fieldset>

      <div class="folder-field">
        <div class="field field-mono">
          <label class="field-label" for={folderId}>
            {t("library.folder")}
          </label>
          <div class="folder-pick">
            <input
              id={folderId}
              class="input"
              autocomplete="off"
              autocapitalize="none"
              spellcheck={false}
              value={path()}
              onInput={(e) => setPath(e.currentTarget.value)}
              aria-describedby={[chosenText() ? chosenId : "", folderError() ? errorId : ""].filter(Boolean).join(" ") || undefined}
              aria-invalid={folderError() ? "true" : undefined}
            />
            <Button id={browseId} aria-expanded={browsing() ? "true" : "false"} aria-controls={pickerId} onClick={() => setBrowsing((b) => !b)}>
              {t("library.browse")}
            </Button>
          </div>
          <span class="folder-chosen" id={chosenId} role="status">
            {chosenText()}
          </span>
          <ErrorText id={errorId} reserve>
            {folderError()}
          </ErrorText>
        </div>
        <Show when={browsing()}>
          <FolderBrowser
            id={pickerId}
            value={path().trim()}
            ignorePath={initial?.path}
            onChoose={choose}
            focusFilter
            onClose={() => {
              setBrowsing(false);
              document.getElementById(browseId)?.focus();
            }}
          />
        </Show>
        <span class="field-hint">{t("library.inUseHint")}</span>
        <details class="disclosure">
          <summary>{t("library.folderMissing")}</summary>
          <p>
            {tParts("library.folderMissingBody", {
              host: <code>{t("library.folderMissingHost")}</code>,
              container: <code>{t("library.folderMissingContainer")}</code>,
            })}
          </p>
        </details>
      </div>

      <Show when={choosable()?.length}>
        <fieldset class="invite-fieldset">
          <legend class="field-label">{t("library.households")}</legend>
          <For each={choosable()}>
            {(h) => (
              <div class="checkbox-row">
                <input
                  type="checkbox"
                  id={`${folderId}-hh-${h.id}`}
                  autocomplete="off"
                  checked={seenBy().includes(h.id)}
                  onChange={(e) => setHouseholdIds(e.currentTarget.checked ? [...seenBy(), h.id] : seenBy().filter((x) => x !== h.id))}
                />
                <label for={`${folderId}-hh-${h.id}`}>{h.name}</label>
              </div>
            )}
          </For>
          <span class="field-hint">{t("library.householdsHint")}</span>
        </fieldset>
      </Show>

      <ErrorText reserve>{otherError()}</ErrorText>
      <div class="form-actions">
        <Button type="submit" variant="primary" busy={action.pending()}>
          {initial ? t("library.submitEdit") : t("library.submit")}
        </Button>
      </div>
    </form>
  );
}
