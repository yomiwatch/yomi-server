import { cleanup, screen, waitFor } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Detail } from "@yomiwatch/sdk/api/types";
import { TRAILER_DELAY_MS } from "@yomiwatch/sdk/player/trailer";
import { anna, item, json, mountApp, type Call } from "./test-server";

// The stream itself needs real media: record what is loaded and when it is torn down.
const loads = vi.hoisted(() => [] as { url: string; video: HTMLVideoElement; destroyed: boolean; fail: () => void }[]);
vi.mock("./trailerVideo", () => ({
  loadTrailerVideo: (video: HTMLVideoElement, url: string, fail: () => void) => {
    const l = { url, video, destroyed: false, fail };
    loads.push(l);
    return () => {
      l.destroyed = true;
    };
  },
}));

const movie = (over: Partial<Detail> = {}): Detail => ({ ...item(5, { title: "Dune" }), trailer: { source: "youtube" }, ...over });

function server(d: Detail, extra?: (c: Call) => unknown) {
  return (c: Call) => {
    if (c.path === "/api/v1/items/5") return d;
    if (c.path === "/api/v1/items/5/trailer") return { source: "youtube", playlistUrl: "/api/v1/trailers/5/index.m3u8" };
    return extra?.(c);
  };
}

const trailerCalls = (calls: Call[]) => calls.filter((c) => c.path === "/api/v1/items/5/trailer");
const video = () => document.querySelector<HTMLVideoElement>("video.banner-trailer");

function reducedMotion(on: boolean) {
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: on && q.includes("reduce"), media: q, addEventListener() {}, removeEventListener() {} }));
}

beforeEach(() => {
  loads.length = 0;
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ["setTimeout", "clearTimeout"] });
  vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue(undefined);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("trailer on the title page", () => {
  it("starts muted after the delay, fades in once it plays, and back at its end", async () => {
    reducedMotion(false);
    const calls = mountApp("/title/5", server(movie()), { stored: anna });
    await screen.findByRole("heading", { name: "Dune" });
    expect(trailerCalls(calls)).toHaveLength(0);
    await vi.advanceTimersByTimeAsync(TRAILER_DELAY_MS);
    await waitFor(() => expect(loads).toHaveLength(1));
    expect(loads[0].url).toBe("/api/v1/trailers/5/index.m3u8");
    const v = video()!;
    expect(v.muted).toBe(true);
    // The picture stays until the video really plays.
    expect(v.classList.contains("banner-trailer-on")).toBe(false);
    expect(screen.queryByRole("button", { name: "Sound on" })).toBeNull();
    v.dispatchEvent(new Event("playing"));
    await waitFor(() => expect(v.classList.contains("banner-trailer-on")).toBe(true));
    expect(screen.getByRole("button", { name: "Sound on" })).toBeTruthy();

    v.dispatchEvent(new Event("ended"));
    await waitFor(() => expect(v.classList.contains("banner-trailer-on")).toBe(false));
    expect(screen.queryByRole("button", { name: "Sound on" })).toBeNull();
    await vi.advanceTimersByTimeAsync(1000);
    expect(loads[0].destroyed).toBe(true);
  });

  it("the sound button turns the sound on and off", async () => {
    reducedMotion(false);
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    mountApp("/title/5", server(movie()), { stored: anna });
    await screen.findByRole("heading", { name: "Dune" });
    await vi.advanceTimersByTimeAsync(TRAILER_DELAY_MS);
    await waitFor(() => expect(loads).toHaveLength(1));
    video()!.dispatchEvent(new Event("playing"));
    await user.click(await screen.findByRole("button", { name: "Sound on" }));
    expect(video()!.muted).toBe(false);
    await user.click(screen.getByRole("button", { name: "Sound off" }));
    expect(video()!.muted).toBe(true);
  });

  it("does not start by itself with reduced motion", async () => {
    reducedMotion(true);
    const calls = mountApp("/title/5", server(movie()), { stored: anna });
    await screen.findByRole("heading", { name: "Dune" });
    await vi.advanceTimersByTimeAsync(TRAILER_DELAY_MS * 2);
    expect(trailerCalls(calls)).toHaveLength(0);
    expect(loads).toHaveLength(0);
  });

  it("does not start by itself when the server plays trailers only with the button", async () => {
    reducedMotion(false);
    const calls = mountApp("/title/5", server(movie({ trailer: { source: "youtube", autoplay: false } })), { stored: anna });
    await screen.findByRole("heading", { name: "Dune" });
    await vi.advanceTimersByTimeAsync(TRAILER_DELAY_MS * 2);
    expect(trailerCalls(calls)).toHaveLength(0);
    expect(loads).toHaveLength(0);
    expect(screen.getByRole("button", { name: "Trailer" })).toBeTruthy();
  });

  it("does not start by itself with the setting off, but the Trailer button plays it with sound", async () => {
    reducedMotion(false);
    localStorage.setItem("yomi.trailerAutoplay", "off");
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const calls = mountApp("/title/5", server(movie()), { stored: anna });
    await screen.findByRole("heading", { name: "Dune" });
    await vi.advanceTimersByTimeAsync(TRAILER_DELAY_MS * 2);
    expect(trailerCalls(calls)).toHaveLength(0);

    await user.click(screen.getByRole("button", { name: "Trailer" }));
    await waitFor(() => expect(loads).toHaveLength(1));
    expect(video()!.muted).toBe(false);
  });

  it("the Trailer button restarts a muted trailer with sound", async () => {
    reducedMotion(false);
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    mountApp("/title/5", server(movie()), { stored: anna });
    await screen.findByRole("heading", { name: "Dune" });
    await vi.advanceTimersByTimeAsync(TRAILER_DELAY_MS);
    await waitFor(() => expect(loads).toHaveLength(1));
    const v = video()!;
    v.dispatchEvent(new Event("playing"));
    await screen.findByRole("button", { name: "Sound on" });
    v.currentTime = 40;
    await user.click(screen.getByRole("button", { name: "Trailer" }));
    expect(v.muted).toBe(false);
    expect(v.currentTime).toBe(0);
    expect(loads).toHaveLength(1);
  });

  it("a local trailer is a play session, stopped when the page goes", async () => {
    reducedMotion(false);
    const calls = mountApp(
      "/title/5",
      (c) => {
        if (c.path === "/api/v1/items/5") return movie({ trailer: { source: "local" } });
        if (c.path === "/api/v1/items/5/trailer") return { source: "local" };
        if (c.path === "/api/v1/play" && c.method === "POST")
          return { sessionId: "s1", playlistUrl: "/api/v1/play/s1/index.m3u8", startSeconds: 0, durationS: 120, decision: {}, subtitles: [] };
        if (c.path === "/api/v1/play/s1" && c.method === "DELETE") return new Response(null, { status: 204 });
        return undefined;
      },
      { stored: anna },
    );
    await screen.findByRole("heading", { name: "Dune" });
    await vi.advanceTimersByTimeAsync(TRAILER_DELAY_MS);
    await waitFor(() => expect(loads).toHaveLength(1));
    const play = calls.find((c) => c.path === "/api/v1/play" && c.method === "POST");
    expect(play?.body).toMatchObject({ itemId: 5, startSeconds: 0, trailer: true, subtitleIndex: -1 });
    expect(loads[0].url).toBe("/api/v1/play/s1/index.m3u8");

    cleanup();
    expect(loads[0].destroyed).toBe(true);
    await waitFor(() => expect(calls.some((c) => c.path === "/api/v1/play/s1" && c.method === "DELETE")).toBe(true));
  });

  it("stops when the tab goes hidden", async () => {
    reducedMotion(false);
    mountApp("/title/5", server(movie()), { stored: anna });
    await screen.findByRole("heading", { name: "Dune" });
    await vi.advanceTimersByTimeAsync(TRAILER_DELAY_MS);
    await waitFor(() => expect(loads).toHaveLength(1));
    vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    document.dispatchEvent(new Event("visibilitychange"));
    expect(loads[0].destroyed).toBe(true);
  });

  it("without a trailer: no Trailer button and nothing starts", async () => {
    reducedMotion(false);
    const calls = mountApp("/title/5", server(movie({ trailer: undefined })), { stored: anna });
    await screen.findByRole("heading", { name: "Dune" });
    expect(screen.queryByRole("button", { name: "Trailer" })).toBeNull();
    expect(video()).toBeNull();
    await vi.advanceTimersByTimeAsync(TRAILER_DELAY_MS * 2);
    expect(trailerCalls(calls)).toHaveLength(0);
  });

  it("trailer_unavailable keeps the picture, without a message", async () => {
    reducedMotion(false);
    const calls = mountApp(
      "/title/5",
      (c) => {
        if (c.path === "/api/v1/items/5") return movie();
        if (c.path === "/api/v1/items/5/trailer") return json(404, { code: "trailer_unavailable" });
        return undefined;
      },
      { stored: anna },
    );
    await screen.findByRole("heading", { name: "Dune" });
    await vi.advanceTimersByTimeAsync(TRAILER_DELAY_MS);
    await waitFor(() => expect(trailerCalls(calls)).toHaveLength(1));
    await vi.advanceTimersByTimeAsync(100);
    expect(loads).toHaveLength(0);
    expect(screen.queryByRole("alert")).toBeNull();
  });
});
