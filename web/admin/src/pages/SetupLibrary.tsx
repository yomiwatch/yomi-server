// First start, step 2 (canvas "BeheerInstellenBibliotheek"): add one or
// more libraries. Added libraries are listed with their scan progress
// (GET /status polling); "Later" and "Next" both go on to the address step.
import { A } from "@solidjs/router";
import { createEffect, createSignal, createUniqueId, For, on, onMount, Show } from "solid-js";
import { api } from "../api/client";
import type { Library } from "../api/types";
import AuthFrame from "../components/AuthFrame";
import LibraryForm from "../components/LibraryForm";
import { t } from "../i18n";
import { refreshStatus, useStatus } from "../status";

export default function SetupLibrary() {
  const status = useStatus();
  const [libraries, setLibraries] = createSignal<Library[]>([]);
  // A new LibraryForm (empty again) after each added library.
  const [formKey, setFormKey] = createSignal(1);
  const addedId = createUniqueId();
  let addedHeading: HTMLHeadingElement | undefined;
  // Bumped on every local change, so an older GET /libraries can't undo it.
  let version = 0;

  async function loadLibraries() {
    const v = version;
    try {
      const ls = await api<Library[]>("GET", "/libraries");
      if (v === version) setLibraries(ls);
    } catch {
      // The list is a convenience here; the next status poll tries again.
    }
  }

  function upsert(lib: Library) {
    version++;
    setLibraries((ls) => (ls.some((l) => l.id === lib.id) ? ls.map((l) => (l.id === lib.id ? lib : l)) : [...ls, lib]));
  }

  onMount(() => void loadLibraries());

  // While one of them scans, refresh the list with each status so a finished
  // scan shows its result.
  createEffect(
    on(
      status,
      () => {
        if (libraries().some((l) => l.scanning)) void loadLibraries();
      },
      { defer: true },
    ),
  );

  function added(lib: Library) {
    upsert({ ...lib, scanning: true });
    void refreshStatus();
    setFormKey((k) => k + 1);
    addedHeading?.focus();
  }

  // 0..1 while scanning (null: no progress known yet), undefined when not.
  function progressOf(lib: Library): number | null | undefined {
    const s = status()?.scans?.find((x) => x.libraryId === lib.id);
    if (s) return s.progress;
    return lib.scanning ? lib.progress : undefined;
  }

  function stateText(lib: Library): string {
    const p = progressOf(lib);
    if (p === null) return t("library.scanningNoProgress");
    if (p !== undefined) return t("library.scanning", { percent: Math.round(p * 100) });
    const r = lib.lastScanResult;
    if (!r) return t("library.notScanned");
    if ("error" in r) return r.error === "scan_stopped" ? t("library.scanStopped") : t("library.scanFailed");
    return t("library.titles", { count: lib.itemCount });
  }

  return (
    <AuthFrame
      step={2}
      xwide
      title={t("setupLibrary.title")}
      intro={t("setupLibrary.intro")}
      note={libraries().length > 0 ? t("setupLibrary.note") : undefined}
      footer={
        <>
          <A href="/setup/address" class="link-quiet">
            {t("setupLibrary.later")}
          </A>
          <A href="/setup/address" class="btn btn-secondary">
            {t("setupLibrary.next")}
          </A>
        </>
      }
    >
      <Show when={formKey()} keyed>
        {(_key: number) => <LibraryForm onDone={added} onSaved={upsert} />}
      </Show>
      <Show when={libraries().length > 0}>
        <section class="added" aria-labelledby={addedId}>
          <h2 id={addedId} ref={addedHeading} tabindex="-1">
            {t("setupLibrary.added")}
          </h2>
          <ul class="added-list">
            <For each={libraries()}>
              {(lib) => (
                <li class="added-row">
                  <span class="added-kind">{t(`library.kind.${lib.kind}`)}</span>
                  <code class="added-path">{lib.path}</code>
                  <span class="added-state">
                    <Show when={typeof progressOf(lib) === "number"}>
                      <span class="progress added-progress" aria-hidden="true">
                        <span class="progress-bar" style={{ width: `${Math.round((progressOf(lib) ?? 0) * 100)}%` }} />
                      </span>
                    </Show>
                    <span>{stateText(lib)}</span>
                  </span>
                </li>
              )}
            </For>
          </ul>
        </section>
      </Show>
    </AuthFrame>
  );
}
