import { cleanup, render } from "@solidjs/testing-library";
import { afterEach, describe, expect, it } from "vitest";
import type { Status } from "../api/types";
import { setLang } from "../i18n";
import { ProgressBar, scanFraction, scanOf, scanParts } from "./ScanProgress";

afterEach(cleanup);

const status = (scans: Status["scans"]) => ({ scans }) as Status;

describe("scanOf", () => {
  it("takes the status entry of the library", () => {
    const s = scanOf(status([{ libraryId: 2, phase: "probing", done: 3, total: 9 }]), { id: 2, scanning: false });
    expect(s).toEqual({ libraryId: 2, phase: "probing", done: 3, total: 9 });
  });

  it("shows a library that says it scans, but isn't in the status yet, as queued", () => {
    expect(scanOf(status([]), { id: 2, scanning: true })).toEqual({ phase: "queued", done: 0, total: null });
    expect(scanOf(undefined, { id: 2, scanning: true })?.phase).toBe("queued");
  });

  it("is undefined when the library doesn't scan", () => {
    expect(scanOf(status([{ libraryId: 1, phase: "walking", done: 0, total: null }]), { id: 2, scanning: false })).toBeUndefined();
  });
});

describe("scanFraction and scanParts", () => {
  it("is indeterminate without a total", () => {
    expect(scanFraction({ phase: "queued", done: 0, total: null })).toBeNull();
    expect(scanFraction({ phase: "walking", done: 120, total: null })).toBeNull();
    expect(scanFraction({ phase: "probing", done: 0, total: 0 })).toBeNull();
  });

  it("is the share done with a total", () => {
    expect(scanFraction({ phase: "probing", done: 30, total: 120 })).toBe(0.25);
    expect(scanFraction({ phase: "matching", done: 130, total: 120 })).toBe(1);
  });

  it("names the phase with its counts", () => {
    expect(scanParts({ phase: "queued", done: 0, total: null })).toEqual(["Queued"]);
    expect(scanParts({ phase: "walking", done: 1204, total: null })).toEqual(["Looking for files", "1,204 found"]);
    expect(scanParts({ phase: "probing", done: 120, total: 1400 })).toEqual(["Reading files", "120 of 1,400"]);
    expect(scanParts({ phase: "matching", done: 3, total: 9 })).toEqual(["Matching with TMDB", "3 of 9"]);
  });

  it("formats the found count in the UI language", () => {
    setLang("nl");
    try {
      expect(scanParts({ phase: "walking", done: 1204, total: null })).toEqual(["Bestanden zoeken", "1.204 gevonden"]);
      expect(scanParts({ phase: "probing", done: 1204, total: 2000 })).toEqual(["Bestanden lezen", "1.204 van 2.000"]);
    } finally {
      setLang("en");
    }
  });
});

describe("ProgressBar", () => {
  it("fills to the fraction", () => {
    const { container } = render(() => <ProgressBar fraction={0.25} class="x" />);
    const bar = container.querySelector(".progress")!;
    expect(bar.classList.contains("x")).toBe(true);
    expect(bar.classList.contains("progress-indeterminate")).toBe(false);
    expect((bar.querySelector(".progress-bar") as HTMLElement).style.width).toBe("25%");
  });

  it("is indeterminate for null", () => {
    const { container } = render(() => <ProgressBar fraction={null} />);
    expect(container.querySelector(".progress")!.classList.contains("progress-indeterminate")).toBe(true);
  });
});
