// First start, step 2 (canvas "BeheerInstellenBibliotheek"): add one or
// more libraries. Added libraries are listed with their scan phase and
// progress (GET /status polling, see ScanProgress); "Later" and "Next" both
// go on to the address step.
import { A } from "@solidjs/router";
import { createEffect, createSignal, createUniqueId, For, on, onMount, Show } from "solid-js";
import type { Library } from "../api/types";
import AuthFrame from "../components/AuthFrame";
import LibraryForm from "../components/LibraryForm";
import Meta from "../components/Meta";
import { ProgressBar, scanFraction, scanOf, scanParts } from "../components/ScanProgress";
import { t } from "../i18n";
import { fetchQuery } from "../queries";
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
      const ls = await fetchQuery<Library[]>("/libraries");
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

  function stateParts(lib: Library): string[] {
    const scan = scanOf(status(), lib);
    if (scan) return scanParts(scan);
    const r = lib.lastScanResult;
    if (!r) return [t("library.notScanned")];
    if ("error" in r) return [r.error === "scan_stopped" ? t("library.scanStopped") : t("library.scanFailed")];
    return [t("library.titles", { count: lib.itemCount })];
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
                    <Show when={scanOf(status(), lib)}>{(scan) => <ProgressBar class="added-progress" fraction={scanFraction(scan())} />}</Show>
                    <Meta parts={stateParts(lib)} />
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
