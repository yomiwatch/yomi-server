// How a running scan is shown (Overview, Libraries, first-start library
// step): its phase from GET /status (queued, walking, probing, matching)
// with the counts, and a bar that fills while the total is known and moves
// back and forth (indeterminate) while it isn't.
import { Show } from "solid-js";
import type { Library, ScanStatus, Status } from "../api/types";
import { lang, t } from "../i18n";

/** A scan as shown: the status entry, or a stand-in for one just started. */
export type ScanView = Pick<ScanStatus, "phase" | "done" | "total">;

/**
 * The scan of `lib` to show: its GET /status entry, else, while the library
 * says it scans (just started, the status not there yet), a queued one.
 * Undefined when it doesn't scan.
 */
export function scanOf(status: Status | undefined, lib: Pick<Library, "id" | "scanning">): ScanView | undefined {
  const s = status?.scans?.find((x) => x.libraryId === lib.id);
  if (s) return s;
  return lib.scanning ? { phase: "queued", done: 0, total: null } : undefined;
}

/** 0..1 when the total is known, else null (indeterminate). */
export function scanFraction(s: ScanView): number | null {
  if (s.total === null || s.total <= 0) return null;
  return Math.max(0, Math.min(1, s.done / s.total));
}

function num(n: number): string {
  return new Intl.NumberFormat(lang()).format(n);
}

/**
 * The phase and, when known, the count: ["Looking for files", "1,204 found"]
 * or ["Reading files", "120 of 400"]. Shown as separate elements (Meta).
 */
export function scanParts(s: ScanView): string[] {
  const phase = t(`scan.phase.${s.phase}`);
  if (s.phase === "queued") return [phase];
  if (s.phase === "walking") return [phase, t("scan.found", { count: s.done, n: num(s.done) })];
  if (s.total === null) return [phase];
  return [phase, t("scan.of", { done: num(s.done), total: num(s.total) })];
}

/** A progress bar: filled to `fraction`, or indeterminate for null. Decorative (the text says it). */
export function ProgressBar(props: { fraction: number | null; class?: string }) {
  return (
    <span
      class={props.class ? `progress ${props.class}` : "progress"}
      classList={{ "progress-indeterminate": props.fraction === null }}
      aria-hidden="true"
    >
      <Show when={props.fraction !== null} fallback={<span class="progress-bar" />}>
        <span class="progress-bar" style={{ width: `${Math.round((props.fraction ?? 0) * 100)}%` }} />
      </Show>
    </span>
  );
}
