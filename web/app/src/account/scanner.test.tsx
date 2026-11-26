import { cleanup, render, screen, waitFor } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Detect } from "../scan/detect";
import { Scanner } from "./Scanner";

afterEach(cleanup);
HTMLMediaElement.prototype.play = () => Promise.resolve();

function camera() {
  const tracks = [{ stop: vi.fn() }, { stop: vi.fn() }];
  const stream = { getTracks: () => tracks } as unknown as MediaStream;
  return { tracks, getUserMedia: vi.fn(async () => stream) };
}
const stopped = (c: ReturnType<typeof camera>) => c.tracks.every((t) => t.stop.mock.calls.length > 0);

describe("Scanner", () => {
  it("fills the code and stops the camera", async () => {
    const cam = camera();
    const onCode = vi.fn();
    const detector = async (): Promise<Detect> => async () => ["https://connect.yomi.watch/p/K7MQ2F"];
    render(() => <Scanner onCode={onCode} onClose={() => {}} getUserMedia={cam.getUserMedia} detector={detector} />);
    await waitFor(() => expect(onCode).toHaveBeenCalledExactlyOnceWith("K7MQ2F"));
    expect(cam.getUserMedia).toHaveBeenCalledWith({ video: { facingMode: { ideal: "environment" } }, audio: false });
    expect(stopped(cam)).toBe(true);
  });

  it("explains a denied camera and keeps manual entry", async () => {
    const onClose = vi.fn();
    const getUserMedia = vi.fn(async () => {
      throw new DOMException("no", "NotAllowedError");
    });
    render(() => <Scanner onCode={() => {}} onClose={onClose} getUserMedia={getUserMedia} />);
    expect(await screen.findByText(/Yomi may not use your camera/)).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "Enter the code yourself" }));
    expect(onClose).toHaveBeenCalled();
  });

  it("explains a missing camera", async () => {
    const getUserMedia = vi.fn(async () => {
      throw new DOMException("none", "NotFoundError");
    });
    render(() => <Scanner onCode={() => {}} onClose={() => {}} getUserMedia={getUserMedia} />);
    expect(await screen.findByText("No camera found. Enter the code yourself.")).toBeTruthy();
  });

  it("stops the camera when closed or the page hides", async () => {
    const never = async (): Promise<Detect> => async () => [];
    const a = camera();
    const onClose = vi.fn();
    render(() => <Scanner onCode={() => {}} onClose={onClose} getUserMedia={a.getUserMedia} detector={never} />);
    await waitFor(() => expect(a.getUserMedia).toHaveBeenCalled());
    await userEvent.click(await screen.findByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalled();
    expect(stopped(a)).toBe(true);
    cleanup();

    const b = camera();
    render(() => <Scanner onCode={() => {}} onClose={() => {}} getUserMedia={b.getUserMedia} detector={never} />);
    await waitFor(() => expect(b.getUserMedia).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByText("Looking for a code…")).toBeTruthy());
    window.dispatchEvent(new Event("pagehide"));
    expect(stopped(b)).toBe(true);
  });

  it("stops the camera when unmounted, also when it arrives late", async () => {
    const c = camera();
    let release!: () => void;
    const slow = () => new Promise<MediaStream>((r) => (release = () => void c.getUserMedia().then(r)));
    const { unmount } = render(() => <Scanner onCode={() => {}} onClose={() => {}} getUserMedia={slow} />);
    unmount();
    release();
    await waitFor(() => expect(stopped(c)).toBe(true));
  });

  it("says when a QR code is not from Yomi", async () => {
    const cam = camera();
    const detector = async (): Promise<Detect> => async () => ["WIFI:S:x;;"];
    render(() => <Scanner onCode={() => {}} onClose={() => {}} getUserMedia={cam.getUserMedia} detector={detector} />);
    expect(await screen.findByText("That is not a Yomi code.")).toBeTruthy();
    expect(stopped(cam)).toBe(false);
  });
});
